package taskcenter

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"time"

	"heyblog.local/taskprotocol"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const runColumns = `r.id::text,r.schedule_id::text,r.kind,r.state,r.snapshot,r.scheduled_at,r.created_at,
	r.started_at,r.finished_at,r.paused_at,r.paused_ms,r.timeout_seconds,r.source,r.actor_id::text,
	r.root_run_id::text,r.parent_run_id::text,r.retry_number,r.archived,r.cleaned_at,r.reason`

const countColumns = `count(*),count(*) FILTER(WHERE state='succeeded'),
	count(*) FILTER(WHERE state IN ('failed','partial_failed','timed_out')),
	count(*) FILTER(WHERE state='skipped'),count(*) FILTER(WHERE state='cancelled'),
	count(*) FILTER(WHERE state IN ('pending','running','retry_wait')),count(*) FILTER(WHERE usable)`

func scanRun(row pgx.Row) (Run, error) {
	var r Run
	err := row.Scan(&r.ID, &r.ScheduleID, &r.Kind, &r.State, &r.Snapshot, &r.ScheduledAt, &r.CreatedAt,
		&r.StartedAt, &r.FinishedAt, &r.PausedAt, &r.PausedMS, &r.TimeoutSeconds, &r.Source, &r.ActorID,
		&r.RootRunID, &r.ParentRunID, &r.RetryNumber, &r.Archived, &r.CleanedAt, &r.Reason)
	return r, taskLookup(err)
}

func (r *Repository) run(ctx context.Context, id string) (Run, error) {
	item, err := scanRun(r.db.QueryRow(ctx, `SELECT `+runColumns+` FROM operations.runs r WHERE r.id=$1`, id))
	if err != nil {
		return item, err
	}
	if item.Source == "manual" || item.Source == "retry" || item.Source == "rerun" {
		item.Origin, err = r.runOrigin(ctx, id)
		if err != nil {
			return item, err
		}
	}
	if err := readRunCounts(ctx, r.db, &item); err != nil {
		return item, err
	}
	if item.State.Terminal() {
		err = r.db.QueryRow(ctx, `SELECT ARRAY(SELECT id::text FROM operations.runs
			WHERE parent_run_id=$1 ORDER BY created_at DESC,id DESC)`, id).Scan(&item.RetryRunIDs)
		if err != nil {
			return item, err
		}
	}
	r.describeRun(&item)
	return item, nil
}

func readRunCounts(ctx context.Context, db taskDatabase, item *Run) error {
	c := &item.Counts
	scheduleID := item.ScheduleID
	if item.Origin != nil && item.Origin.Type == "schedule" {
		scheduleID = &item.Origin.ID
	}
	return db.QueryRow(ctx, `SELECT `+countColumns+`,COALESCE((SELECT name FROM operations.schedules WHERE id=$2),'')
        FROM operations.targets WHERE run_id=$1`, item.ID, scheduleID).
		Scan(&c.Total, &c.Succeeded, &c.Failed, &c.Skipped, &c.Cancelled, &c.Pending, &c.Usable, &item.ScheduleName)
}

func (r *Repository) describeRun(item *Run) {
	end := r.now()
	if item.FinishedAt != nil {
		end = *item.FinishedAt
	}
	item.ElapsedMS = taskprotocol.Elapsed(end, item.StartedAt, item.PausedAt, time.Duration(item.PausedMS)*time.Millisecond).Milliseconds()
	start := end
	if item.StartedAt != nil {
		start = *item.StartedAt
	}
	item.QueueMS = max(0, start.Sub(item.CreatedAt).Milliseconds())
	item.AllowedActions = item.State.Actions(item.Archived)
	candidate := item.Source == "event" && item.Snapshot.ExcludeSample
	canRepeat := item.Kind != "verification" && !candidate && item.Counts.Total > 0
	item.AllowedActions = slices.DeleteFunc(item.AllowedActions, func(action string) bool {
		switch action {
		case "retry":
			return !canRepeat || item.Counts.Failed+item.Counts.Pending+item.Counts.Cancelled == 0
		case "rerun":
			return !canRepeat
		default:
			return false
		}
	})
	if item.CleanedAt != nil {
		item.AllowedActions = []string{"unarchive"}
	}
}

func normalizeQuery(q Query) (Query, error) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.PageSize == 0 {
		q.PageSize = 20
	}
	if q.Page < 1 || q.Page > 1000000 || q.PageSize < 1 || q.PageSize > 100 {
		return q, invalid(errors.New("invalid pagination"))
	}
	for _, value := range []string{q.From, q.To} {
		if value != "" {
			if _, err := time.Parse(time.RFC3339, value); err != nil {
				return q, invalid(errors.New("invalid time filter"))
			}
		}
	}
	if q.Schedule != "" {
		if _, err := uuid.Parse(q.Schedule); err != nil {
			return q, invalid(errors.New("invalid schedule filter"))
		}
	}
	return q, nil
}

func (r *Repository) Runs(ctx context.Context, input Query) (Page[Run], error) {
	q, err := normalizeQuery(input)
	page := Page[Run]{Items: []Run{}, Page: q.Page, PageSize: q.PageSize}
	if err != nil {
		return page, err
	}
	where := ` FROM operations.runs r WHERE ($1='' OR kind=$1) AND ($2='' OR state=$2
		OR ($2='exceptional' AND state IN ('failed','partial_failed','timed_out')))
		AND ($3='' OR source=$3) AND ($4='' OR schedule_id=NULLIF($4,'')::uuid)
		AND ($5='' OR created_at>=NULLIF($5,'')::timestamptz) AND ($6='' OR created_at<=NULLIF($6,'')::timestamptz)
		AND ($7='' OR archived=NULLIF($7,'')::boolean)`
	args := []any{q.Kind, q.State, q.Source, q.Schedule, q.From, q.To, q.Archived}
	if err := r.db.QueryRow(ctx, `SELECT count(*)`+where, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := r.db.Query(ctx, `SELECT `+runColumns+where+` ORDER BY r.created_at DESC,r.id DESC LIMIT $8 OFFSET $9`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	ids := make([]string, 0, q.PageSize)
	positions := make(map[string]int, q.PageSize)
	for rows.Next() {
		item, err := scanRun(rows)
		if err != nil {
			return page, err
		}
		positions[item.ID] = len(page.Items)
		ids = append(ids, item.ID)
		page.Items = append(page.Items, item)
	}
	if rows.Err() != nil || len(ids) == 0 {
		return page, rows.Err()
	}

	// Group only this page. Runs without targets retain their zero counts.
	counts, err := r.db.Query(ctx, `SELECT run_id::text,`+countColumns+`
		FROM operations.targets WHERE run_id=ANY($1::uuid[]) GROUP BY run_id`, ids)
	if err != nil {
		return page, err
	}
	defer counts.Close()
	for counts.Next() {
		var id string
		var c taskprotocol.TaskCounts
		if err := counts.Scan(&id, &c.Total, &c.Succeeded, &c.Failed, &c.Skipped, &c.Cancelled, &c.Pending, &c.Usable); err != nil {
			return page, err
		}
		page.Items[positions[id]].Counts = c
	}
	for i := range page.Items {
		r.describeRun(&page.Items[i])
	}
	return page, counts.Err()
}

const targetColumns = `id::text,run_id::text,COALESCE(site_id::text,''),feed_id::text,claim_id::text,kind,address,generation,
	access_scope,state,round_id::text,sample_started_at,reason,usable,recoveries,result,route_reason,COALESCE((SELECT short_id FROM site_registry.sites WHERE id=t.site_id),'')`

func scanTarget(row pgx.Row) (Target, error) {
	var t Target
	err := row.Scan(&t.ID, &t.RunID, &t.SiteID, &t.FeedID, &t.ClaimID, &t.Kind, &t.Address, &t.Generation,
		&t.AccessScope, &t.State, &t.RoundID, &t.SampleStartedAt, &t.Reason, &t.Usable, &t.Recoveries, &t.Result, &t.RouteReason, &t.ShortID)
	t.Address = safeAddress(t.Address)
	return t, err
}

func (r *Repository) Targets(ctx context.Context, id string, input Query) (Page[Target], error) {
	q, err := normalizeQuery(input)
	page := Page[Target]{Items: []Target{}, Page: q.Page, PageSize: q.PageSize}
	if err != nil {
		return page, err
	}
	where := ` FROM operations.targets t WHERE run_id=$1 AND ($2='' OR state=$2)
		AND ($3='' OR site_id=(SELECT id FROM site_registry.sites WHERE short_id=$3))
		AND (($4='' AND $5='' AND ($6='' OR t.reason=$6)) OR EXISTS(
		SELECT FROM jsonb_array_elements(t.result->'paths') p WHERE ($4='' OR p->>'platform'=$4)
		AND ($5='' OR p->>'outcome'=$5) AND ($6='' OR p->>'error_kind'=$6 OR t.reason=$6)))`
	args := []any{id, q.State, q.Site, q.Platform, q.Outcome, q.Reason}
	if err := r.db.QueryRow(ctx, `SELECT count(*)`+where, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := r.db.Query(ctx, `SELECT `+targetColumns+where+` ORDER BY t.id LIMIT $7 OFFSET $8`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanTarget(rows)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, t)
	}
	return page, rows.Err()
}

func safeAddress(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	return u.String()
}
