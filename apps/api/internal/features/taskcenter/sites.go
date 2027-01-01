package taskcenter

import (
	"context"
	"slices"
	"strings"
	"time"

	"heyblog-api/internal/features/auth"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/apperror"
	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"
)

type BlogQuery struct {
	Search        string `query:"q" maxLength:"256"`
	IncludeHidden bool   `query:"include_hidden"`
	Page          int    `query:"page" minimum:"1" default:"1"`
	PageSize      int    `query:"page_size" minimum:"1" maximum:"100" default:"20"`
}
type Blog struct {
	ID         string `json:"id"`
	ShortID    string `json:"short_id"`
	Name       string `json:"name"`
	Address    string `json:"address"`
	Visibility string `json:"visibility"`
}
type SiteMonitoring struct {
	Site          Blog              `json:"site"`
	Status        *string           `json:"status"`
	AccessScope   *string           `json:"access_scope"`
	LastCheckedAt *time.Time        `json:"last_checked_at"`
	HealthSamples int               `json:"health_samples"`
	ScopeSamples  int               `json:"scope_samples"`
	Rounds        []MonitoringRound `json:"rounds"`
	Latest        *Target           `json:"latest"`
}
type MonitoringRound struct {
	SinglePlatform string    `json:"single_platform,omitempty"`
	RoundID        string    `json:"round_id"`
	RoundAt        time.Time `json:"round_at"`
	CN             string    `json:"cn_outcome"`
	GL             string    `json:"gl_outcome"`
	RunID          *string   `json:"run_id"`
}
type monitoringInput struct {
	ShortID string `path:"short_id" maxLength:"64"`
}

type candidateResult struct {
	RunID  string       `json:"run_id,omitempty"`
	Reason string       `json:"reason"`
	State  string       `json:"state"`
	Paths  []PathResult `json:"paths"`
}

func registerSiteRoutes(api huma.API, r Routes) {
	httpapi.RegisterWeb(api, r.operation("task-candidate", "GET", "tasks/candidates/{id}"), func(ctx context.Context, in *IDInput) (*output[candidateResult], error) {
		user, err := r.authorizePermission(ctx, auth.PermissionSiteAuditReview)
		if err != nil {
			return nil, err
		}
		item := candidateResult{State: "none", Paths: []PathResult{}}
		err = r.Repository.db.QueryRow(ctx, `SELECT run_id::text,state,reason,COALESCE(result->'paths','[]') FROM operations.targets WHERE candidate_id=$1 ORDER BY id DESC LIMIT 1`, in.ID).Scan(&item.RunID, &item.State, &item.Reason, &item.Paths)
		if user.Role != auth.RoleSysAdmin && !slices.Contains(user.Permissions, auth.PermissionTaskManage) {
			item.RunID = ""
		}
		if noRows(err) {
			err = r.Repository.db.QueryRow(ctx, `SELECT CASE WHEN EXISTS(SELECT FROM runtime_cache.address_checks WHERE audit_id=$1 AND candidate) THEN 'queued' ELSE 'none' END`, in.ID).Scan(&item.State)
		}
		return response(item, err)
	})

	httpapi.RegisterWeb(api, r.operation("task-readiness", "GET", "tasks/readiness"), func(ctx context.Context, _ *emptyInput) (*output[Readiness], error) {
		if _, err := r.authorize(ctx, false); err != nil {
			return nil, err
		}
		ready, err := r.Repository.Readiness(ctx)
		ready.EdgeJWKSURL = r.PublicOrigin + edgePath
		ready.ProofJWKSURL = r.PublicOrigin + proofPath
		return response(ready, err)
	})
	httpapi.RegisterWeb(api, r.operation("task-sites", "GET", "tasks/sites"), func(ctx context.Context, in *BlogQuery) (*output[Page[Blog]], error) {
		if _, err := r.authorize(ctx, false); err != nil {
			return nil, err
		}
		return response(r.Repository.Blogs(ctx, *in))
	})
	httpapi.RegisterWeb(api, r.operation("task-site-monitoring", "GET", "tasks/sites/{short_id}/monitoring"), func(ctx context.Context, in *monitoringInput) (*output[SiteMonitoring], error) {
		if _, err := r.authorize(ctx, false); err != nil {
			return nil, err
		}
		return response(r.Repository.Monitoring(ctx, in.ShortID))
	})
}

const blogFields = `id::text,short_id,name,scheme||'://'||normalized_host||base_path,visibility`

// Only expand the selection being edited. Lists and polling reads keep their
// original payload, even when a schedule contains thousands of sites.
func (r *Repository) selectedSiteNames(ctx context.Context, c Configuration) (map[string]string, error) {
	if c.Scope != "selected" || len(c.SiteIDs) == 0 {
		return nil, nil
	}
	rows, err := r.db.Query(ctx, `SELECT id::text,name FROM site_registry.sites JOIN blog.blogs USING(id)
        WHERE id=ANY($1::uuid[]) AND blog_status='BLOG' AND NOT directory.is_redirected(id)
        AND visibility IN ('VISIBLE','HIDDEN')`, c.SiteIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[string]string, len(c.SiteIDs))
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}

func (r *Repository) Blogs(ctx context.Context, in BlogQuery) (Page[Blog], error) {
	q, err := normalizeQuery(Query{Page: in.Page, PageSize: in.PageSize})
	page := Page[Blog]{Items: []Blog{}, Page: q.Page, PageSize: q.PageSize}
	if err != nil {
		return page, err
	}
	const where = ` FROM site_registry.sites JOIN blog.blogs USING (id) WHERE blog_status='BLOG' AND NOT directory.is_redirected(id) AND (visibility='VISIBLE' OR $1 AND visibility='HIDDEN')
		AND ($2='' OR id::text=$2 OR strpos(lower(short_id),lower($2))>0 OR strpos(lower(name),lower($2))>0 OR strpos(normalized_host,lower($2))>0)`
	search := strings.TrimSpace(in.Search)
	if err := r.db.QueryRow(ctx, `SELECT count(*)`+where, in.IncludeHidden, search).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := r.db.Query(ctx, `SELECT `+blogFields+where+` ORDER BY short_id LIMIT $3 OFFSET $4`, in.IncludeHidden, search, q.PageSize, (q.Page-1)*q.PageSize)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var b Blog
		if err := rows.Scan(&b.ID, &b.ShortID, &b.Name, &b.Address, &b.Visibility); err != nil {
			return page, err
		}
		page.Items = append(page.Items, b)
	}
	return page, rows.Err()
}

func (r *Repository) Monitoring(ctx context.Context, shortID string) (SiteMonitoring, error) {
	result := SiteMonitoring{Rounds: []MonitoringRound{}}
	b := &result.Site
	var generation int64
	err := r.db.QueryRow(ctx, `SELECT `+blogFields+`,status,access_scope,last_checked_at,monitoring_generation
		FROM site_registry.sites JOIN blog.blogs USING (id) WHERE short_id=$1 AND blog_status='BLOG' AND NOT directory.is_redirected(id) AND visibility IN ('VISIBLE','HIDDEN')`, shortID).
		Scan(&b.ID, &b.ShortID, &b.Name, &b.Address, &b.Visibility, &result.Status, &result.AccessScope, &result.LastCheckedAt, &generation)
	if err != nil {
		if noRows(err) {
			return result, apperror.New(apperror.KindNotFound, apperror.CodeNotFound, "blog unavailable for monitoring")
		}
		return result, err
	}
	var id pgtype.UUID
	if err := id.Scan(b.ID); err != nil {
		return result, err
	}
	queries := dbgen.New(r.db)
	health, err := queries.ListMonitoringHealthWindow(ctx, dbgen.ListMonitoringHealthWindowParams{SiteID: id, Generation: generation})
	if err != nil {
		return result, err
	}
	scope, err := queries.ListMonitoringScopeWindow(ctx, dbgen.ListMonitoringScopeWindowParams{SiteID: id, Generation: generation})
	if err != nil {
		return result, err
	}
	result.HealthSamples, result.ScopeSamples = len(health), len(scope)
	latest, err := scanTarget(r.db.QueryRow(ctx, `SELECT `+targetColumns+` FROM operations.targets t WHERE site_id=$1 AND generation=$2 AND kind='monitor' ORDER BY id DESC LIMIT 1`, id, generation))
	if err == nil {
		result.Latest = &latest
	} else if !noRows(err) {
		return result, err
	}
	rows, err := r.db.Query(ctx, `SELECT m.round_id,m.round_at,m.cn_outcome,m.gl_outcome,m.single_platform,t.run_id::text
		FROM monitoring.site_monitoring_rounds m LEFT JOIN operations.targets t ON t.site_id=m.site_id AND t.generation=m.generation AND t.kind='monitor' AND t.round_id::text=m.round_id
		WHERE m.site_id=$1 AND m.generation=$2 ORDER BY m.round_at DESC,m.round_id DESC LIMIT 10`, id, generation)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var v MonitoringRound
		if err := rows.Scan(&v.RoundID, &v.RoundAt, &v.CN, &v.GL, &v.SinglePlatform, &v.RunID); err != nil {
			return result, err
		}
		result.Rounds = append(result.Rounds, v)
	}
	return result, rows.Err()
}
