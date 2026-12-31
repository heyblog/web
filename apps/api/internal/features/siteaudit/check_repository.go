package siteaudit

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/apikey"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/apperror"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"heyblog.local/edgerequest"
)

type checkSite struct {
	ID             string `json:"id"`
	URL            string `json:"url"`
	Classification string `json:"classification"`
	Quick          bool   `json:"quickReviewed"`
	Basic          bool   `json:"basicReviewed"`
	Friends        bool   `json:"friendReviewed"`
	Version        string `json:"version"`
	Blocked        string `json:"blocked"`
}

type checkPage struct {
	Sites  []checkSite `json:"sites"`
	Cursor string      `json:"cursor"`
}

func (r *Repository) checkSites(ctx context.Context, in *checkQuery) (checkPage, error) {
	out := checkPage{Sites: []checkSite{}}
	rows, err := r.pool.Query(ctx, `SELECT id::text,scheme||'://'||normalized_host||base_path,blog_status,basic_annotated,friends_annotated,
 revision::text,directory.site_blocker(id,normalized_host)
 FROM site_registry.sites s WHERE s.id>coalesce(nullif($1,'')::uuid,'00000000-0000-0000-0000-000000000000')
 AND ($3 <> 'blog' OR blog_status='BLOG') AND ($2='' OR s.id=nullif($2,'')::uuid) AND visibility<>'REMOVED'
 AND NOT directory.is_redirected(s.id)
 AND NOT EXISTS(SELECT FROM site_review.site_audits WHERE site_id=s.id AND status='PENDING' AND action='DELETE')
 ORDER BY s.id LIMIT 101`, in.Cursor, in.ID, in.Scope)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Sites) == 100 {
			out.Cursor = out.Sites[99].ID
			break
		}
		var s checkSite
		if err := rows.Scan(&s.ID, &s.URL, &s.Classification, &s.Basic, &s.Friends, &s.Version, &s.Blocked); err != nil {
			return out, err
		}
		s.Quick = s.Classification != "UNREVIEWED"
		out.Sites = append(out.Sites, s)
	}
	return out, rows.Err()
}

const checkReceipts = `SELECT after_state->'check' FROM site_review.site_changes WHERE kind IN ('SITE_ADDRESS','SITE_REDIRECT','SITE_INVALID','CHECK_EDIT')`

func (r *Repository) checkHistory(ctx context.Context, in *historyQuery) (checkHistory, error) {
	out := checkHistory{Items: []checkReceipt{}}
	rows, err := r.pool.Query(ctx, checkReceipts+` AND batch_id=$1::uuid AND after_state->'check'->>'client'=$2`, in.Key, apikey.CurrentPrincipal(ctx).ClientID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec checkReceipt
		if err := rows.Scan(&rec); err != nil {
			return out, err
		}
		out.Items = append(out.Items, rec)
	}
	return out, rows.Err()
}

type checkRecord struct {
	categoryDefault bool
	row             dbgen.GetSiteByIDRow
	detail          AnnotationDetail
	state           json.RawMessage
}

func loadCheck(ctx context.Context, q *dbgen.Queries, id pgtype.UUID) (checkRecord, error) {
	var c checkRecord
	var err error
	if c.row, err = q.GetSiteByID(ctx, id); err != nil {
		return c, err
	}
	if c.detail, err = loadAnnotation(ctx, q, c.row); err != nil {
		return c, err
	}
	if c.row.TagCascadeID.Valid {
		cascade, e := q.GetReadableSiteTagCascade(ctx, c.row.TagCascadeID)
		if e != nil {
			return c, e
		}
		c.categoryDefault = cascade.TaxonomyKey == "other/topic-other-other"
	}
	c.state, err = q.CaptureSiteChange(ctx, id)
	return c, err
}

type checkPlan struct {
	preview        checkPreview
	source, target checkRecord
	address        site.Address
	kind           string
}

func prepareCheck(ctx context.Context, tx pgx.Tx, in CheckRequest, write bool) (checkPlan, error) {
	choices := in.Choices
	plan := checkPlan{preview: checkPreview{RuleVersion: 4, Unresolved: []string{}, Issues: []string{}, Conflicts: []string{}, Links: []checkLink{}}}
	p := &plan.preview
	q := dbgen.New(tx)
	id, err := parseUUID(in.ID)
	if err != nil {
		return plan, checkInvalid()
	}
	if in.Action == "invalid" && in.TargetURL != "" {
		return plan, checkInvalid()
	}
	if in.Action == "redirect" {
		plan.address, err = site.NormalizeAddress(in.TargetURL)
		if err != nil || len(in.TargetURL) > 2048 {
			return plan, checkInvalid()
		}
	}
	host := plan.address.NormalizedHost
	if write {
		if err = q.LockTaxonomy(ctx); err != nil {
			return plan, err
		}
		if _, err = tx.Exec(ctx, `SELECT id FROM site_registry.sites WHERE id=$1 OR normalized_host=$2 ORDER BY id FOR UPDATE`, id, host); err != nil {
			return plan, err
		}
		if err = q.LockFriendGraphWrite(ctx); err != nil {
			return plan, err
		}
	}
	plan.source, err = loadCheck(ctx, q, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return plan, checkConflict()
	}
	if err != nil {
		return plan, err
	}
	s := plan.source
	if in.Version != strconv.FormatInt(s.row.Revision, 10) {
		return plan, checkConflict()
	}
	p.Source = profileForCheck(s.detail)
	p.Source.categoryDefault = s.categoryDefault
	manual, err := latestCheckAnnotation(ctx, tx, id)
	if err != nil {
		return plan, err
	}
	p.Source.ManualBlog = manual.Status == "BLOG"
	if !s.row.TagCascadeID.Valid {
		p.Source.AI = nil
	}
	p.Blocked = s.detail.Blocker
	p.Merged = p.Source
	switch {
	case in.Action == "invalid":
		plan.kind = "SITE_INVALID"
		p.Skip = p.Source.Classification == "URL_INVALID"
		p.Merged.Classification = "URL_INVALID"
	case host == s.row.NormalizedHost:
		plan.kind = "SITE_ADDRESS"
		p.Merged.URL = plan.address.CanonicalURL()
		p.Skip = p.Source.URL == p.Merged.URL || edgerequest.TrailingSlashOnly(p.Source.URL, p.Merged.URL)
		p.TargetExists = true
		p.Target = p.Source
		if p.Skip {
			p.Merged.URL = p.Source.URL
		} else {
			p.moveLocations(plan.address, choices)
		}
	default:
		plan.kind = "SITE_REDIRECT"
		target, e := q.GetRegistrySiteByHost(ctx, host)
		if errors.Is(e, pgx.ErrNoRows) {
			p.Target = checkProfile{URL: plan.address.CanonicalURL(), Classification: "UNREVIEWED"}
			if p.Blocked == "" {
				if err = tx.QueryRow(ctx, `SELECT directory.site_blocker(NULL,$1)`, host).Scan(&p.Blocked); err != nil {
					return plan, err
				}
			}
		} else if e != nil {
			return plan, e
		} else {
			plan.target, err = loadCheck(ctx, q, target.ID)
			if err != nil {
				return plan, err
			}
			if p.Blocked == "" {
				p.Blocked = plan.target.detail.Blocker
			}
			p.TargetExists = true
			p.Target = profileForCheck(plan.target.detail)
			p.Target.categoryDefault = plan.target.categoryDefault
			manual, err := latestCheckAnnotation(ctx, tx, target.ID)
			if err != nil {
				return plan, err
			}
			p.Target.ManualBlog = manual.Status == "BLOG"
			if !plan.target.row.TagCascadeID.Valid {
				p.Target.AI = nil
			}
		}
		p.merge(plan.address, choices)
		if p.Merged.Classification == "BLOG" {
			current, targetID := plan.target.state, plan.target.row.ID.String()
			if !p.TargetExists {
				current, targetID = json.RawMessage(`{}`), ""
			}
			if err = p.migrateLinks(s.state, current, targetID, host, choices); err != nil {
				return plan, err
			}
		}
		if p.Merged.Name == "" {
			p.Merged.Name = host
		}
	}
	resolved := map[string]string{}
	for _, field := range p.Conflicts {
		if choices[field] != "target" && (choices[field] != "source" || field == "classification") {
			p.Unresolved = append(p.Unresolved, field)
		} else {
			resolved[field] = choices[field]
		}
	}
	if in.Action == "redirect" {
		address, _ := site.NormalizeAddress(p.Merged.URL)
		if _, err := (annotationWrite{}).prepareLocations(p.Merged.Feeds, p.Merged.Resources, address); err != nil {
			p.Issues = append(p.Issues, "address_conflict")
		}
	}
	p.Revision = checkDigest("merge-v4", in.ID, in.Version, in.Action, in.TargetURL, resolved, s.state, plan.target.state, plan.target.row.ID, plan.target.row.Revision, p.Blocked, p.Source.ManualBlog, p.Target.ManualBlog)
	return plan, nil
}

func (r *Repository) previewCheck(ctx context.Context, input *checkInput[CheckRequest]) (checkPreview, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return checkPreview{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	plan, err := prepareCheck(ctx, tx, input.Body, false)
	return plan.preview, err
}

func lockCheckClient(ctx context.Context, tx pgx.Tx, p apikey.Principal) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT c.id::text FROM identity.api_clients c JOIN identity.api_keys k ON k.client_id=c.id
 WHERE c.id=$1 AND k.id=$2 AND c.audience='INTERNAL' AND c.disabled_at IS NULL AND k.revoked_at IS NULL AND k.expires_at>clock_timestamp()
 AND EXISTS(SELECT FROM identity.api_client_scopes WHERE client_id=c.id AND scope='site_check.write') FOR SHARE OF c,k`, p.ClientID, p.KeyID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperror.New(apperror.KindForbidden, "insufficient_scope", "site check write access is required")
	}
	return err
}

func (r *Repository) commitCheck(ctx context.Context, key, digest string, edit bool, save func(pgx.Tx, *storedCheck) error) (checkReceipt, error) {
	principal := apikey.CurrentPrincipal(ctx)
	var rec storedCheck
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockCheckClient(ctx, tx, principal); err != nil {
			return err
		}
		if edit {
			var allowed bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM identity.api_client_scopes WHERE client_id=$1 AND scope='site_check.edit')`, principal.ClientID).Scan(&allowed); err != nil {
				return err
			}
			if !allowed {
				return editForbidden()
			}
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('site-check:'||$1,0))`, key); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, checkReceipts+" AND batch_id=$1", key).Scan(&rec)
		if err == nil {
			if rec.Client != principal.ClientID || rec.Digest != digest {
				return checkConflict()
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		rec = storedCheck{checkReceipt: checkReceipt{Key: key, CreatedAt: time.Now().UTC()}, Client: principal.ClientID, Digest: digest}
		return save(tx, &rec)
	})
	if isSiteAddressConflict(err) {
		return checkReceipt{}, checkConflict()
	}
	return rec.checkReceipt, err
}

func (r *Repository) applyCheck(ctx context.Context, input *checkInput[checkDecision]) (checkReceipt, error) {
	d := input.Body
	rec, err := r.commitCheck(ctx, d.Key, checkDigest(d), false, func(tx pgx.Tx, rec *storedCheck) error {
		plan, err := prepareCheck(ctx, tx, d.CheckRequest, true)
		if err != nil {
			return err
		}
		p := plan.preview
		if p.Revision != d.Revision || p.Blocked != "" || p.Skip {
			return checkConflict()
		}
		if len(p.Issues) > 0 || d.Mode == "auto" && (d.Action != "redirect" || (plan.address.Scheme != "https" && !strings.HasPrefix(p.Source.URL, "http://")) || len(p.Conflicts) != 0) {
			return checkInvalid()
		}
		if len(p.Unresolved) > 0 || len(d.Choices) != len(p.Conflicts) {
			return checkInvalid()
		}
		targetID, err := plan.save(ctx, tx, d.Choices)
		if err != nil {
			return err
		}
		rec.TargetID, rec.OriginalURL = targetID.String(), p.Source.URL
		_, err = tx.Exec(ctx, `INSERT INTO site_review.site_changes(site_id,kind,reason,site_revision,before_state,after_state,batch_id)
 SELECT id,$2,$3,revision,$4::jsonb||jsonb_build_object('destination',$5::jsonb),
 directory.site_change_state(id)||jsonb_build_object('destination',directory.site_change_state($6),'check',$7::jsonb),$8
 FROM site_registry.sites WHERE id=$1`, plan.source.row.ID, plan.kind, d.Mode, plan.source.state, plan.target.state, targetID, rec, d.Key)
		return err
	})
	var problem *ServiceError
	if errors.As(err, &problem) {
		switch problem.Code {
		case "annotation_invalid_tags", "annotation_invalid_classification", "annotation_invalid_components", "annotation_invalid_program":
			return checkReceipt{}, apperror.New(apperror.KindValidation, problem.Code, "the selected site information cannot be applied")
		}
		return checkReceipt{}, checkInvalid()
	}
	if errors.Is(err, ErrInvalidSubmission) {
		return checkReceipt{}, checkInvalid()
	}
	return rec, err
}
