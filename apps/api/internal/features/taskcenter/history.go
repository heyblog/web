package taskcenter

import (
	"context"
	"time"

	"heyblog.local/taskprotocol"
)

type AttemptDetails struct {
	Diagnostics    *taskprotocol.Diagnostics `json:"diagnostics,omitempty"`
	Consumed       bool                      `json:"consumed,omitempty"`
	CooldownUntil  *time.Time                `json:"cooldown_until,omitempty"`
	RetryAt        *time.Time                `json:"retry_at,omitempty"`
	Status         int                       `json:"status"`
	PlatformStatus int                       `json:"platform_status"`
	ErrorKind      string                    `json:"error_kind"`
	Reason         string                    `json:"reason"`
	DurationMS     int64                     `json:"duration_ms"`
	Node           map[string]string         `json:"node"`
}
type Attempt struct {
	RetryWaitMS    *int64          `json:"retry_wait_ms"`
	UserAgent      string          `json:"user_agent"`
	ID             string          `json:"id"`
	TargetID       *string         `json:"target_id"`
	Platform       string          `json:"platform"`
	Signed         bool            `json:"signed"`
	State          string          `json:"state"`
	URL            string          `json:"url"`
	Method         string          `json:"method"`
	Retry          int             `json:"retry"`
	Hop            int             `json:"hop"`
	ParentID       *string         `json:"parent_id"`
	KeyID          *string         `json:"key_id"`
	PolicyRevision int             `json:"policy_revision"`
	CreatedAt      time.Time       `json:"created_at"`
	SentAt         *time.Time      `json:"sent_at"`
	ReceivedAt     *time.Time      `json:"received_at"`
	Accepted       bool            `json:"accepted"`
	Meta           *AttemptDetails `json:"meta"`
}
type EventActor struct {
	DisplayName string `json:"display_name"`
	Username    string `json:"username"`
}

const eventActorColumns = `CASE WHEN u.id IS NOT NULL THEN jsonb_build_object('display_name',u.display_name,'username',u.username) END`
const eventActorJoin = ` LEFT JOIN identity.users u ON u.id=e.actor_id AND u.deleted_at IS NULL `

type TaskEvent struct {
	Actor     *EventActor `json:"actor,omitempty"`
	ID        string      `json:"id"`
	ActorID   *string     `json:"actor_id"`
	EntityID  *string     `json:"entity_id"`
	Action    string      `json:"action"`
	Outcome   string      `json:"outcome"`
	CreatedAt time.Time   `json:"created_at"`
}

func (r *Repository) Attempts(ctx context.Context, runID string, input Query) (Page[Attempt], error) {
	q, err := normalizeQuery(input)
	page := Page[Attempt]{Items: []Attempt{}, Page: q.Page, PageSize: q.PageSize}
	if err != nil {
		return page, err
	}
	where := ` FROM operations.request_attempts a JOIN operations.targets t ON t.id=a.target_id
		WHERE t.run_id=$1 AND ($2='' OR a.state=$2)
		AND ($3='' OR t.site_id=(SELECT id FROM site_registry.sites WHERE short_id=$3))
		AND ($4='' OR a.platform=$4)
		AND ($5='' OR COALESCE(a.response_meta->>'outcome',CASE
		WHEN a.response_meta->>'error_kind'='target' OR a.response_meta->'evaluation'->>'reason' IN ('target_http','incomplete_redirect') THEN 'FAIL'
		WHEN a.response_meta->'evaluation'->>'valid'='true' OR a.response_meta->'evaluation'->>'reason'='proof_mismatch' THEN 'OK'
		ELSE 'UNKNOWN' END)=$5)
		AND ($6='' OR a.response_meta->'evaluation'->>'reason'=$6 OR a.response_meta->>'error_kind'=$6 OR (a.state='unknown' AND $6='unknown_delivery'))`
	args := []any{runID, q.State, q.Site, q.Platform, q.Outcome, q.Reason}
	if err := r.db.QueryRow(ctx, `SELECT count(*)`+where, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := r.db.Query(ctx, `SELECT a.id::text,a.target_id::text,a.platform,a.signed,a.user_agent,a.state,a.url,a.method,
		a.logical_retry,a.hop,a.parent_id::text,a.key_id::text,a.policy_revision,a.created_at,a.sent_at,a.received_at,a.accepted,
 CASE WHEN a.hop=0 AND a.logical_retry>0 AND a.sent_at IS NOT NULL THEN (
   SELECT (EXTRACT(EPOCH FROM (a.sent_at-max(prev.received_at)))*1000)::bigint
   FROM operations.request_attempts prev WHERE prev.target_id=a.target_id AND prev.platform=a.platform
   AND prev.logical_retry=a.logical_retry-1 AND prev.accepted
 ) END,
		CASE WHEN a.response_meta IS NOT NULL THEN jsonb_build_object(
		'diagnostics',a.response_meta->'diagnostics','consumed',coalesce(a.response_meta->'consumed','false'::jsonb),
        'cooldown_until',a.response_meta->'cooldown_until','retry_at',a.response_meta->'evaluation'->'progress'->'retry_at',
        'status',a.response_meta->'status','platform_status',a.response_meta->'platform_status',
		'error_kind',a.response_meta->'error_kind','reason',a.response_meta->'evaluation'->'reason',
		'duration_ms',a.response_meta->'duration_ms','node',a.response_meta->'node') END`+where+
		` ORDER BY a.created_at,a.id LIMIT $7 OFFSET $8`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Attempt
		if err := rows.Scan(&a.ID, &a.TargetID, &a.Platform, &a.Signed, &a.UserAgent, &a.State, &a.URL, &a.Method, &a.Retry, &a.Hop,
			&a.ParentID, &a.KeyID, &a.PolicyRevision, &a.CreatedAt, &a.SentAt, &a.ReceivedAt, &a.Accepted, &a.RetryWaitMS, &a.Meta); err != nil {
			return page, err
		}
		a.URL = safeAddress(a.URL)
		page.Items = append(page.Items, a)
	}
	if rows.Err() == nil && r.delivery != nil {
		// A receipt may arrive after an ambiguous transport failure. Read all
		// pending receipts together so history never needs one lookup per row.
		var keys []string
		var indices []int
		for i, a := range page.Items {
			if a.Meta == nil || !a.Meta.Consumed {
				keys = append(keys, replayPrefix+"received:"+a.ID)
				indices = append(indices, i)
			}
		}
		if len(keys) > 0 {
			receipts, _ := r.delivery.MGet(ctx, keys...).Result()
			for i, v := range receipts {
				if v == nil {
					continue
				}
				a := &page.Items[indices[i]]
				if a.Meta == nil {
					a.Meta = &AttemptDetails{Node: map[string]string{}}
				}
				a.Meta.Consumed = true
			}
		}
	}
	return page, rows.Err()
}

func (r *Repository) Events(ctx context.Context, id string, input Query) (Page[TaskEvent], error) {
	q, err := normalizeQuery(input)
	page := Page[TaskEvent]{Items: []TaskEvent{}, Page: q.Page, PageSize: q.PageSize}
	if err != nil {
		return page, err
	}
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM operations.task_events WHERE run_id=$1`, id).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := r.db.Query(ctx, `SELECT e.id::text,e.actor_id::text,`+eventActorColumns+`,e.entity_id::text,e.action,e.outcome,e.created_at
		FROM operations.task_events e`+eventActorJoin+`WHERE e.run_id=$1 ORDER BY e.created_at,e.id LIMIT $2 OFFSET $3`, id, q.PageSize, (q.Page-1)*q.PageSize)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var e TaskEvent
		if err := rows.Scan(&e.ID, &e.ActorID, &e.Actor, &e.EntityID, &e.Action, &e.Outcome, &e.CreatedAt); err != nil {
			return page, err
		}
		page.Items = append(page.Items, e)
	}
	return page, rows.Err()
}
