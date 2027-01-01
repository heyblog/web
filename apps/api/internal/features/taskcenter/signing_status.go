package taskcenter

import (
	"context"
	"time"

	"heyblog-api/internal/domain/proof"

	"github.com/jackc/pgx/v5"
)

type SigningDetails struct {
	Before    *Policy `json:"before,omitempty"`
	After     *Policy `json:"after,omitempty"`
	RetiredID string  `json:"retired_id,omitempty"`
	Reason    string  `json:"reason,omitempty"`
}

type SigningEvent struct {
	Actor     *EventActor     `json:"actor,omitempty"`
	ID        string          `json:"id"`
	KeyID     *string         `json:"key_id"`
	ActorID   *string         `json:"actor_id"`
	Action    string          `json:"action"`
	CreatedAt time.Time       `json:"created_at"`
	Details   *SigningDetails `json:"details"`
}

func signingEvent(ctx context.Context, tx pgx.Tx, actor, id, action string, details *SigningDetails) error {
	_, err := tx.Exec(ctx, `INSERT INTO operations.signing_events(key_id,actor_id,action,details)
 VALUES(NULLIF($1,'')::uuid,NULLIF($2,'')::uuid,$3,$4)`, id, actor, action, details)
	return err
}

func (s *Signing) Events(ctx context.Context) ([]SigningEvent, error) {
	rows, err := s.repository.db.Query(ctx, `SELECT e.id::text,e.key_id::text,e.actor_id::text,`+eventActorColumns+`,e.action,e.created_at,e.details
 FROM operations.signing_events e`+eventActorJoin+`ORDER BY e.created_at DESC,e.id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SigningEvent{}
	for rows.Next() {
		var e SigningEvent
		if err := rows.Scan(&e.ID, &e.KeyID, &e.ActorID, &e.Actor, &e.Action, &e.CreatedAt, &e.Details); err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	return result, rows.Err()
}

type SigningPreview struct {
	Purpose   string         `json:"purpose"`
	Platform  proof.Platform `json:"platform"`
	UserAgent string         `json:"user_agent"`
}

type SigningStats struct {
	Purpose      string         `json:"purpose"`
	Platform     proof.Platform `json:"platform"`
	Issued       int64          `json:"issued"`
	Failed       int64          `json:"failed"`
	LastIssuedAt *time.Time     `json:"last_issued_at"`
}

type SigningStatus struct {
	Reasons           []string         `json:"reasons"`
	NextRotationAt    *time.Time       `json:"next_rotation_at"`
	LastAttemptAt     *time.Time       `json:"last_attempt_at"`
	RotationError     string           `json:"rotation_error"`
	AffectedSchedules int              `json:"affected_schedules"`
	ActiveRuns        int              `json:"active_runs"`
	Previews          []SigningPreview `json:"previews"`
	Stats             []SigningStats   `json:"stats"`
}

func (s *Signing) Status(ctx context.Context) (SigningStatus, error) {
	var status SigningStatus
	db := s.repository.db
	p, err := readSigningState(ctx, db, "")
	if err != nil {
		return status, err
	}
	active, reasons, err := s.check(ctx, db, p)
	if err != nil {
		return status, err
	}
	status.Reasons = reasons
	status.NextRotationAt = nextRotation(active.activatedAt, p.RotationDays)
	status.RotationError, status.LastAttemptAt = p.RotationError, p.LastAttemptAt
	if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations.schedules WHERE enabled AND NOT archived),
 (SELECT count(*) FROM operations.runs WHERE state IN ('queued','running','pausing','paused'))`).Scan(&status.AffectedSchedules, &status.ActiveRuns); err != nil {
		return status, err
	}
	rows, err := db.Query(ctx, `SELECT p.purpose,e.platform,COALESCE(sum(c.issued),0)::bigint,COALESCE(sum(c.failed),0)::bigint,max(c.last_issued_at)
 FROM (VALUES ('monitor'),('rss'),('verification'),('probe')) AS p(purpose)
 CROSS JOIN (VALUES ('CF'),('EO')) AS e(platform)
 LEFT JOIN runtime_cache.signing_counters c ON c.purpose=p.purpose AND c.platform=e.platform AND c.bucket >= $1
 GROUP BY p.purpose,e.platform ORDER BY p.purpose,e.platform`, s.repository.now().Add(-24*time.Hour).Truncate(time.Minute))
	if err != nil {
		return status, err
	}
	defer rows.Close()
	for rows.Next() {
		var row SigningStats
		if err := rows.Scan(&row.Purpose, &row.Platform, &row.Issued, &row.Failed, &row.LastIssuedAt); err != nil {
			return status, err
		}
		status.Stats = append(status.Stats, row)
		status.Previews = append(status.Previews, SigningPreview{Purpose: row.Purpose, Platform: row.Platform, UserAgent: s.userAgent(row.Purpose, row.Platform, "<signature>")})
	}
	return status, rows.Err()
}

func recordSigning(ctx context.Context, db taskDatabase, now time.Time, purpose, platform string, success bool) error {
	_, err := db.Exec(ctx, `INSERT INTO runtime_cache.signing_counters AS c(bucket,purpose,platform,issued,failed,last_issued_at)
 VALUES($1,$2,$3,$4::boolean::integer,(NOT $4::boolean)::integer,CASE WHEN $4 THEN $5::timestamptz END)
 ON CONFLICT(bucket,platform,purpose) DO UPDATE SET issued=c.issued+excluded.issued,failed=c.failed+excluded.failed,
 last_issued_at=greatest(c.last_issued_at,excluded.last_issued_at)`, now.Truncate(time.Minute), purpose, platform, success, now)
	return err
}

// Failures are recorded after rollback so a denied authorization leaves no attempt.
func (s *Signing) RecordSigningFailure(ctx context.Context, purpose, platform string) error {
	return recordSigning(ctx, s.repository.db, s.repository.now(), purpose, platform, false)
}
