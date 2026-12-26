package taskcenter

import (
	"context"
	"slices"
	"strings"
	"time"

	"heyblog.local/taskprotocol"
)

type PlatformReadiness struct {
	Platform      string     `json:"platform"`
	Workers       int        `json:"workers"`
	Configured    bool       `json:"configured"`
	SigningReady  bool       `json:"signing_ready"`
	RetryAt       *time.Time `json:"retry_at"`
	Reasons       []string   `json:"reasons"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastFailureAt *time.Time `json:"last_failure_at"`
}

type Readiness struct {
	Platforms   []PlatformReadiness `json:"platforms"`
	DualWorkers int                 `json:"dual_workers"`
}

func (r *Repository) Readiness(ctx context.Context) (Readiness, error) {
	result, err := r.readiness(ctx)
	if err != nil {
		return result, err
	}
	for i := range result.Platforms {
		p := &result.Platforms[i]
		err = r.db.QueryRow(ctx, `SELECT max(a.received_at) FILTER (WHERE s.succeeded),max(a.received_at) FILTER (WHERE s.failed)
		FROM operations.request_attempts a JOIN operations.request_statistics s ON s.attempt_id=a.id
		WHERE a.platform=$1 AND a.received_at IS NOT NULL`, p.Platform).Scan(&p.LastSuccessAt, &p.LastFailureAt)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func (r *Repository) readiness(ctx context.Context) (Readiness, error) {
	var result Readiness
	now := r.now()
	signing, err := NewSigning(r, r.master).Readiness(ctx)
	if err != nil {
		return result, err
	}
	rows, err := r.db.Query(ctx, `WITH live AS (
		SELECT p.platforms FROM operations.workers w JOIN runtime_cache.worker_platforms p ON p.worker_id=w.id
		WHERE NOT w.draining AND w.protocol=$1 AND w.heartbeat_at>$2 AND NOT $3)
		SELECT b.platform,b.retry_at,
		(SELECT count(*) FROM live),(SELECT count(*) FROM live WHERE b.platform=ANY(platforms)),
		(SELECT count(*) FROM live WHERE platforms @> ARRAY['CF','EO']::text[])
		FROM operations.platform_backoff b ORDER BY b.platform`, taskprotocol.ProtocolVersion, now.Add(-time.Minute), r.workerDisabled)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		p := PlatformReadiness{Reasons: []string{}}
		var workers int
		if err := rows.Scan(&p.Platform, &p.RetryAt, &workers, &p.Workers, &result.DualWorkers); err != nil {
			return result, err
		}
		code := strings.ToLower(p.Platform)
		p.Reasons = append(p.Reasons, signing...)
		p.SigningReady = len(signing) == 0
		var managed bool
		if err := r.db.QueryRow(ctx, `SELECT enabled AND url<>'' AND active_key_id IS NOT NULL FROM operations.edge_connections WHERE platform=$1`, p.Platform).Scan(&managed); err != nil {
			return result, err
		}
		p.Configured = p.Workers > 0 && managed
		switch {
		case r.workerDisabled:
			p.Reasons = append(p.Reasons, "worker_disabled")
		case workers == 0:
			p.Reasons = append(p.Reasons, "no_worker")
		case !p.Configured:
			p.Reasons = append(p.Reasons, "missing_"+code)
		}
		if p.RetryAt != nil && p.RetryAt.After(now) {
			p.Reasons = append(p.Reasons, code+"_backoff")
		}
		result.Platforms = append(result.Platforms, p)
	}
	return result, rows.Err()
}

func (r *Repository) checkTargets(ctx context.Context, run, id string) (bool, error) {
	ready, err := r.readiness(ctx)
	if err != nil {
		return false, err
	}
	if len(ready.Platforms) != 2 {
		return false, conflict()
	}
	cf, eo := ready.Platforms[0], ready.Platforms[1]
	dual := slices.Clone(cf.Reasons)
	for _, code := range eo.Reasons {
		if !slices.Contains(dual, code) {
			dual = append(dual, code)
		}
	}
	either := dual
	if len(cf.Reasons) == 0 || len(eo.Reasons) == 0 {
		either = nil
	}
	if ready.DualWorkers == 0 && cf.Configured && eo.Configured {
		dual = append(dual, "no_dual_worker")
	}
	reason := func(codes []string) string {
		if len(codes) == 0 {
			return ""
		}
		return "blocked:" + strings.Join(codes, ",")
	}
	if id == "" {
		// Route only unleased targets. Never change the route of a recovered request.
		_, err = r.db.Exec(ctx, `WITH routes AS (
 SELECT t.id,s.access_scope,CASE WHEN t.kind='monitor' AND (t.candidate_id IS NOT NULL OR (r.snapshot->>'force_dual')::boolean) THEN 'forced'
 WHEN t.kind='monitor' AND s.status='DOWN' THEN 'down' ELSE coalesce(s.access_scope,'unknown') END decision
 FROM operations.targets t JOIN operations.runs r ON t.run_id=r.id LEFT JOIN site_registry.sites s ON s.id=t.site_id
 WHERE t.run_id=$1 AND t.state IN ('pending','retry_wait') AND NOT t.progress ? 'route')
 UPDATE operations.targets t SET route_reason=d.decision,access_scope=d.access_scope FROM routes d
 WHERE d.id=t.id AND t.route_reason<>d.decision`, run)
		if err != nil {
			return false, err
		}
	}
	var missingConfig bool
	if id == "" {
		if err := r.db.QueryRow(ctx, `SELECT schedule_id IS NOT NULL AND source IN ('scheduled','event') AND started_at IS NULL AND NOT EXISTS(
 SELECT FROM operations.request_configs c WHERE c.id=r.request_config_id AND c.enabled AND NOT c.archived AND c.purpose=r.kind)
 FROM operations.runs r WHERE id=$1`, run).Scan(&missingConfig); err != nil {
			return false, err
		}
	}
	if len(dual) == 0 && !missingConfig {
		return false, nil
	}
	rows, err := r.db.Query(ctx, `WITH blocked AS (
 SELECT id, CASE WHEN $8 THEN 'blocked:request_config_unavailable'
 WHEN route_reason='CN' THEN $3 WHEN route_reason='GL' THEN $4
 WHEN kind='monitor' THEN $5 ELSE $6 END AS why
 FROM operations.targets WHERE run_id=$1 AND sample_started_at IS NULL
 AND (( $2='' AND state IN ('pending','retry_wait')) OR (id=NULLIF($2,'')::uuid AND state='running')))
 UPDATE operations.targets t SET state='failed',reason=b.why,finished_at=$7,lease_until=NULL
 FROM blocked b WHERE b.id=t.id AND b.why<>'' RETURNING b.why`, run, id, reason(eo.Reasons), reason(cf.Reasons), reason(dual), reason(either), r.now(), missingConfig)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	reasons := []string{}
	for rows.Next() {
		var why string
		if err := rows.Scan(&why); err != nil {
			return false, err
		}
		for _, code := range strings.Split(strings.TrimPrefix(why, "blocked:"), ",") {
			if !slices.Contains(reasons, code) {
				reasons = append(reasons, code)
			}
		}
	}
	if rows.Err() != nil || len(reasons) == 0 {
		return false, rows.Err()
	}
	slices.Sort(reasons)
	_, err = r.db.Exec(ctx, `UPDATE operations.runs SET reason=$2 WHERE id=$1`, run, reason(reasons))
	return true, err
}
