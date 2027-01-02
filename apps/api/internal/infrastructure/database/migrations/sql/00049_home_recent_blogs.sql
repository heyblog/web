-- +goose Up
CREATE INDEX site_audits_new_blogs_recent_idx
    ON site_review.site_audits (reviewed_at DESC, id DESC)
    WHERE status = 'APPROVED' AND action = 'CREATE';
COMMENT ON INDEX site_review.site_audits_new_blogs_recent_idx IS 'Recent approved additions independent of update and removal volume.';

-- +goose Down
DROP INDEX site_review.site_audits_new_blogs_recent_idx;
