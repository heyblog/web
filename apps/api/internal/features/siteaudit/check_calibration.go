package siteaudit

import (
	"context"
	"errors"
	"time"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/apikey"
	dbgen "heyblog-api/internal/infrastructure/database/gen"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type checkAnnotation struct {
	Status    string
	Revision  int64
	CreatedAt time.Time
}

// Profile-only deltas must not erase the last explicit classification.
func latestCheckAnnotation(ctx context.Context, tx pgx.Tx, id pgtype.UUID) (checkAnnotation, error) {
	var out checkAnnotation
	err := tx.QueryRow(ctx, `SELECT status, revision, created_at FROM (
 SELECT h.after_snapshot->>'blog_status' status,h.site_revision revision,h.created_at
 FROM site_review.site_annotation_history h
 WHERE h.site_id=$1 AND h.source='ANNOTATION' AND h.after_snapshot ? 'blog_status'
 AND NOT EXISTS(SELECT FROM site_review.site_changes c JOIN site_review.site_changes u ON u.reverts=c.id
 WHERE c.site_id=h.site_id AND c.kind='ANNOTATION' AND c.site_revision=h.site_revision)
 UNION ALL
 SELECT c.after_state->'profile'->>'blog_status',c.site_revision,c.created_at
 FROM site_review.site_changes c WHERE c.site_id=$1 AND c.kind IN ('ANNOTATION','CHECK_EDIT')
 AND c.after_state->'profile'->>'blog_status' IS DISTINCT FROM c.before_state->'profile'->>'blog_status'
 AND NOT EXISTS(SELECT FROM site_review.site_changes u WHERE u.reverts=c.id)
 ) evidence ORDER BY revision DESC,created_at DESC LIMIT 1`, id).Scan(&out.Status, &out.Revision, &out.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return out, err
}

type CalibrationRequest struct {
	Key string `json:"key" format:"uuid"`
}
type CalibrationDecision struct {
	Key      string `json:"key" format:"uuid"`
	Revision string `json:"revision" minLength:"1"`
}
type calibrationPreview struct {
	Key      string `json:"key"`
	TargetID string `json:"targetId"`
	URL      string `json:"url"`
	Status   string `json:"status"`
	Revision string `json:"revision"`
}
type calibrationPlan struct {
	preview calibrationPreview
	target  checkRecord
}

func prepareCalibration(ctx context.Context, tx pgx.Tx, key string, write bool) (calibrationPlan, error) {
	p := calibrationPlan{preview: calibrationPreview{Key: key, Status: "no_blog_annotation"}}
	var source, target pgtype.UUID
	var mergedAt time.Time
	err := tx.QueryRow(ctx, `SELECT c.site_id,(c.after_state->'check'->>'targetId')::uuid,c.created_at
 FROM site_review.site_changes c WHERE c.batch_id=$1 AND c.kind='SITE_REDIRECT'
 AND c.after_state->'check'->>'client'=$2 AND NOT EXISTS(SELECT FROM site_review.site_changes u WHERE u.reverts=c.id)`, key, apikey.CurrentPrincipal(ctx).ClientID).Scan(&source, &target, &mergedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, checkConflict()
	}
	if err != nil {
		return p, err
	}
	q := dbgen.New(tx)
	if write {
		if err = q.LockTaxonomy(ctx); err != nil {
			return p, err
		}
		if _, err = tx.Exec(ctx, `SELECT id FROM site_registry.sites WHERE id=$1 OR id=$2 ORDER BY id FOR UPDATE`, source, target); err != nil {
			return p, err
		}
		if err = q.LockFriendGraphWrite(ctx); err != nil {
			return p, err
		}
	}
	p.target, err = loadCheck(ctx, q, target)
	if err != nil {
		return p, err
	}
	p.preview.TargetID, p.preview.URL = target.String(), p.target.detail.URL
	if p.target.detail.Blocker != "" || p.target.row.Redirected {
		p.preview.Status = "blocked"
		return p, nil
	}
	if p.target.row.BlogStatus == "BLOG" {
		p.preview.Status = "already_blog"
		return p, nil
	}
	a, err := latestCheckAnnotation(ctx, tx, source)
	if err != nil {
		return p, err
	}
	b, err := latestCheckAnnotation(ctx, tx, target)
	if err != nil {
		return p, err
	}
	if b.CreatedAt.After(mergedAt) {
		p.preview.Status = "later_annotation"
		return p, nil
	}
	if a.Status != "BLOG" && b.Status != "BLOG" {
		return p, nil
	}
	p.preview.Status = "ready"
	p.preview.Revision = checkDigest("calibration-v1", key, p.target.state, p.target.row.Revision, a, b)
	return p, nil
}

func (r *Repository) previewCalibration(ctx context.Context, in *checkInput[CalibrationRequest]) (calibrationPreview, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return calibrationPreview{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	p, err := prepareCalibration(ctx, tx, in.Body.Key, false)
	return p.preview, err
}

func (r *Repository) applyCalibration(ctx context.Context, in *checkInput[CalibrationDecision]) (checkReceipt, error) {
	var rec checkReceipt
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		principal := apikey.CurrentPrincipal(ctx)
		if err := lockCheckClient(ctx, tx, principal); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('site-check-calibration:'||$1,0))`, in.Body.Key); err != nil {
			return err
		}
		// The original merge key identifies its single correction across retries.
		err := tx.QueryRow(ctx, `SELECT after_state->'check' FROM site_review.site_changes
 WHERE kind='CHECK_CLASSIFICATION' AND batch_id=$1 AND after_state->'check'->>'client'=$2`, in.Body.Key, principal.ClientID).Scan(&rec)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		p, err := prepareCalibration(ctx, tx, in.Body.Key, true)
		if err != nil {
			return err
		}
		if p.preview.Status != "ready" || p.preview.Revision != in.Body.Revision {
			return checkConflict()
		}
		q := dbgen.New(tx)
		status := site.BlogConfirmed
		w := annotationWrite{q: q, row: p.target.row, patch: AnnotationPatch{BlogStatus: &status}}
		updated, err := w.apply(ctx, p.target.detail)
		if err != nil {
			return err
		}
		rec = checkReceipt{Key: in.Body.Key, CreatedAt: time.Now().UTC(), TargetID: updated.ID.String()}
		stored := storedCheck{checkReceipt: rec, Client: principal.ClientID, Digest: checkDigest(in.Body)}
		_, err = tx.Exec(ctx, `INSERT INTO site_review.site_changes(site_id,kind,reason,site_revision,before_state,after_state,batch_id)
 VALUES($1,'CHECK_CLASSIFICATION','check classification correction',$2,$3,directory.site_change_state($1)||jsonb_build_object('check',$4::jsonb),$5)`, updated.ID, updated.Revision, p.target.state, stored, in.Body.Key)
		return err
	})
	return rec, err
}
