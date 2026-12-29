package taskcenter

import (
	"context"
	"errors"
	"time"

	"heyblog-api/internal/platform/apperror"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type newRun struct {
	Schedule             *string
	Kind                 string
	Configuration        Configuration
	At                   time.Time
	Source               string
	Actor                Actor
	OriginID             string
	Selection            string
	CandidateID, Address string
}

func (r *Repository) createRun(ctx context.Context, tx pgx.Tx, input newRun) (string, error) {
	if err := taskLock(ctx, tx); err != nil {
		return "", err
	}
	if input.Configuration.RunTimeoutSeconds == 0 {
		input.Configuration.RunTimeoutSeconds = 86400
	}
	id := uuid.NewString()
	_, err := tx.Exec(ctx, `INSERT INTO operations.runs(id,schedule_id,kind,snapshot,scheduled_at,created_at,
		source,actor_id,request_config_id,root_run_id,timeout_seconds)
		VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,NULLIF($9,'')::uuid,$1,$10)`,
		id, input.Schedule, input.Kind, input.Configuration, input.At, r.now(), input.Source, input.Actor.ID,
		input.Configuration.RequestConfigID, input.Configuration.RunTimeoutSeconds)
	if err != nil {
		return "", err
	}
	event := taskEvent{Run: id, Actor: input.Actor.ID, Action: "run_created"}
	if input.OriginID != "" {
		event.Entity = input.OriginID
		event.Action = originActions[input.Selection]
	}
	if err := recordEvent(ctx, tx, event); err != nil {
		return "", err
	}
	if input.Kind != "verification" {
		targets, err := insertTargets(ctx, tx, id, input)
		if err != nil {
			return "", err
		}
		if targets.RowsAffected() == 0 && input.Schedule == nil {
			return "", apperror.New(apperror.KindConflict, "no_eligible_targets", "no eligible targets for this run")
		}
		if err := r.scoped(tx).prepareRun(ctx, id); err != nil {
			return "", err
		}
		if err := r.aggregate(ctx, tx, id); err != nil {
			return "", err
		}
	}
	return id, nil
}

func insertTargets(ctx context.Context, tx pgx.Tx, id string, input newRun) (pgconn.CommandTag, error) {
	if input.CandidateID != "" {
		return tx.Exec(ctx, `INSERT INTO operations.targets(run_id,candidate_id,kind,address,generation) VALUES($1,$2,'monitor',$3,0)`, id, input.CandidateID, input.Address)
	}
	if input.OriginID != "" && input.Selection != "configured" {
		// Keep the original site and feed identities, with their current eligible addresses.
		return tx.Exec(ctx, `INSERT INTO operations.targets(run_id,site_id,feed_id,kind,address,generation,access_scope)
			SELECT $1,t.site_id,t.feed_id,t.kind,
			CASE WHEN t.kind='monitor' THEN s.scheme||'://'||s.normalized_host||s.base_path
			     WHEN f.location_type='EXTERNAL' THEN f.external_url
			     ELSE s.scheme||'://'||s.normalized_host||f.url_ref END,s.monitoring_generation,s.access_scope
			FROM operations.targets t JOIN site_registry.sites s ON s.id=t.site_id
			LEFT JOIN blog.site_feeds f ON f.id=t.feed_id AND f.site_id=s.id AND f.is_enabled
			WHERE t.run_id=$2 AND s.blog_status='BLOG' AND NOT directory.is_redirected(s.id) AND (s.visibility='VISIBLE' OR $4 AND s.visibility='HIDDEN')
			AND (t.kind<>'rss' OR f.id IS NOT NULL)
			AND ($3='all' OR $3='failed' AND t.state IN ('failed','partial_failed','timed_out')
			 OR $3='unfinished' AND t.state IN ('pending','retry_wait','running','cancelled','timed_out','failed','partial_failed'))`,
			id, input.OriginID, input.Selection, input.Configuration.IncludeHidden)
	}
	c := input.Configuration
	if input.Kind == "monitor" {
		return tx.Exec(ctx, `INSERT INTO operations.targets(run_id,site_id,kind,address,generation,access_scope)
			SELECT $1,id,'monitor',scheme||'://'||normalized_host||base_path,monitoring_generation,access_scope
			FROM site_registry.sites WHERE blog_status='BLOG' AND NOT directory.is_redirected(id) AND (visibility='VISIBLE' OR $3 AND visibility='HIDDEN') AND ($4='all' OR id=ANY($2::uuid[]))`, id, c.SiteIDs, c.IncludeHidden, c.Scope)
	}
	return tx.Exec(ctx, `INSERT INTO operations.targets(run_id,site_id,feed_id,kind,address,generation,access_scope)
		SELECT $1,s.id,f.id,'rss',CASE WHEN f.location_type='EXTERNAL' THEN f.external_url
		ELSE s.scheme||'://'||s.normalized_host||f.url_ref END,s.monitoring_generation,s.access_scope
		FROM site_registry.sites s JOIN blog.site_feeds f ON f.site_id=s.id WHERE s.blog_status='BLOG' AND NOT directory.is_redirected(s.id) AND (s.visibility='VISIBLE' OR $4 AND s.visibility='HIDDEN')
		AND f.is_enabled AND ($5='all' OR s.id=ANY($2::uuid[])) AND ($3='all' OR f.is_default)`,
		id, c.SiteIDs, c.FeedMode, c.IncludeHidden, c.Scope)
}

func (r *Repository) Manual(ctx context.Context, actor Actor, scheduleID string) (string, error) {
	return r.ManualWithScope(ctx, actor, scheduleID, nil)
}

func (r *Repository) ManualWithScope(ctx context.Context, actor Actor, scheduleID string, includeHidden *bool) (string, error) {
	return r.manual(ctx, actor, scheduleID, manualOverride{IncludeHidden: includeHidden})
}
func (r *Repository) manual(ctx context.Context, actor Actor, scheduleID string, override manualOverride) (string, error) {
	var id string
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		if err := taskLock(ctx, tx); err != nil {
			return err
		}
		s, err := scanSchedule(tx.QueryRow(ctx, `SELECT `+scheduleColumns+` FROM operations.schedules
			WHERE id=$1 AND NOT archived AND NOT builtin AND ($2::int IS NULL OR revision=$2) FOR UPDATE`, scheduleID, override.Revision))
		if override.Revision != nil && noRows(err) {
			return sourceChanged()
		}
		if err != nil {
			return taskLookup(err)
		}
		p, err := loadConfigurationRevision(ctx, tx, s.Configuration.RequestConfigID, s.Kind, override.RequestConfigRevision)
		if err != nil {
			return err
		}
		if err := override.apply(s.Kind, &s.Configuration); err != nil {
			return err
		}
		s.Configuration = bindParameters(s.Configuration, p)
		id, err = r.createRun(ctx, tx, newRun{OriginID: s.ID, Selection: "configured", Kind: s.Kind, Configuration: s.Configuration, At: r.now(), Source: "manual", Actor: actor})
		return err
	})
	return id, err
}

type ManualInput struct {
	Kind                  string        `json:"kind" enum:"monitor,rss"`
	Configuration         Configuration `json:"configuration"`
	RequestConfigRevision *int          `json:"request_config_revision,omitempty" minimum:"1" doc:"Request configuration revision confirmed at launch."`
}

func (r *Repository) Create(ctx context.Context, actor Actor, input ManualInput) (string, error) {
	var id string
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		p, err := loadConfigurationRevision(ctx, tx, input.Configuration.RequestConfigID, input.Kind, input.RequestConfigRevision)
		if err != nil {
			return err
		}
		c := bindParameters(input.Configuration, p)
		check := c
		check.Mode, check.IntervalSeconds, check.Timezone = "interval", 3600, "UTC"
		if _, err := (ScheduleInput{Name: "manual", Kind: input.Kind, Configuration: check}).Validate(r.now()); err != nil {
			return invalid(err)
		}
		if c.RunTimeoutSeconds < 60 || c.RunTimeoutSeconds > 604800 || (c.FeedMode != "all" && c.FeedMode != "default") {
			return invalid(errors.New("invalid run timeout or feed selection"))
		}
		id, err = r.createRun(ctx, tx, newRun{Kind: input.Kind, Configuration: c, At: r.now(), Source: "manual", Actor: actor})
		return err
	})
	return id, err
}
