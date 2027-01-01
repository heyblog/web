-- name: CreateSiteAudit :one
INSERT INTO site_review.site_audits (
    lookup_secret_hash,
    action,
    site_id,
    base_revision,
    base_snapshot,
    proposed_snapshot,
    request_reason,
    submitter_name,
    submitter_email,
    notify_by_email,
    submitter_user_id, source_channel, source_site_id, ownership_id
) VALUES (sqlc.arg(lookup_secret_hash), sqlc.arg(action), sqlc.narg(site_id), sqlc.narg(base_revision),
    sqlc.narg(base_snapshot), sqlc.arg(proposed_snapshot), sqlc.arg(request_reason), sqlc.narg(submitter_name),
    sqlc.narg(submitter_email), sqlc.arg(notify_by_email), sqlc.narg(submitter_user_id),
    COALESCE(NULLIF(sqlc.arg(source_channel)::text, ''), 'ANONYMOUS'), sqlc.narg(source_site_id), sqlc.narg(ownership_id))
RETURNING *;

-- name: GetSiteAuditByLookupHash :one
SELECT *
  FROM site_review.site_audits
 WHERE lookup_secret_hash = $1;

-- name: GetSiteAuditByID :one
SELECT *
  FROM site_review.site_audits
 WHERE id = $1;

-- name: GetSiteAuditForManagement :one
SELECT sqlc.embed(a),
       u.username AS submitter_username, u.display_name AS submitter_display_name,
       b.name AS source_site_name, s.normalized_host AS source_site_host
  FROM site_review.site_audits a
  LEFT JOIN identity.users u ON u.id = a.submitter_user_id AND u.deleted_at IS NULL
  LEFT JOIN site_registry.sites s ON s.id = a.source_site_id
  LEFT JOIN blog.blogs b ON b.id = s.id
 WHERE a.id = $1;

-- name: LockSiteAuditByID :one
SELECT *
  FROM site_review.site_audits
 WHERE id = $1
 FOR UPDATE;

-- name: ListSiteAuditsForManagement :many
SELECT a.id, action, status, site_id, intent, submitter_name, submitter_email,
       submitter_user_id, source_channel, source_site_id,
       u.username AS submitter_username, u.display_name AS submitter_display_name,
       proposed_snapshot,
       reviewed_by, reviewed_at, a.created_at, a.updated_at
  FROM site_review.site_audits a
  LEFT JOIN identity.users u ON u.id = a.submitter_user_id AND u.deleted_at IS NULL
 CROSS JOIN LATERAL (SELECT (CASE WHEN action = 'UPDATE' AND base_snapshot @> '{"resubmission":true}'::jsonb
            THEN CASE WHEN base_snapshot->>'visibility' = 'REMOVED' THEN 'RELIST' ELSE 'RECLASSIFY' END
            ELSE action END)::text AS intent) AS request
 WHERE (sqlc.arg(intent)::text = '' OR request.intent = sqlc.arg(intent))
   AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status))
   AND (sqlc.narg(action)::text IS NULL OR action = sqlc.narg(action))
 ORDER BY (status='PENDING' AND source_channel IN ('OWNER_UPDATE','OWNER_DELETE','FORMER_OWNER_RESTORE')) DESC, a.created_at DESC, a.id DESC
 LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountSiteAuditsForManagement :one
SELECT count(*)::bigint
  FROM site_review.site_audits
 CROSS JOIN LATERAL (SELECT (CASE WHEN action = 'UPDATE' AND base_snapshot @> '{"resubmission":true}'::jsonb
            THEN CASE WHEN base_snapshot->>'visibility' = 'REMOVED' THEN 'RELIST' ELSE 'RECLASSIFY' END
            ELSE action END)::text AS intent) AS request
 WHERE (sqlc.arg(intent)::text = '' OR request.intent = sqlc.arg(intent))
   AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status))
   AND (sqlc.narg(action)::text IS NULL OR action = sqlc.narg(action));

-- name: ListSitesForManagement :many
SELECT site.short_id,
       site.custom_id,
       b.name,
       site.scheme,
       site.normalized_host,
       site.base_path,
       site.access_scope,
       site.visibility,
       site.visibility_reason,
       site.revision,
       site.joined_at,
       site.updated_at,
       EXISTS(SELECT FROM site_relations.site_ownerships own WHERE own.site_id=site.id) AS owned,
       pending.id AS pending_audit_id,
       COALESCE(pending.action,'')::text AS pending_audit_action,
       COALESCE((CASE WHEN pending.action = 'UPDATE' AND pending.base_snapshot @> '{"resubmission":true}'::jsonb
            THEN CASE WHEN pending.base_snapshot->>'visibility' = 'REMOVED' THEN 'RELIST' ELSE 'RECLASSIFY' END
            ELSE pending.action END),'')::text AS pending_audit_intent
  FROM site_registry.sites AS site JOIN blog.blogs b ON b.id = site.id
  LEFT JOIN LATERAL (SELECT a.id,a.action,a.base_snapshot FROM site_review.site_audits a WHERE a.status='PENDING' AND (a.site_id=site.id OR (a.action='CREATE' AND a.proposed_snapshot->>'normalized_host'=site.normalized_host)) ORDER BY a.id LIMIT 1) pending ON true
 WHERE site.blog_status = 'BLOG'
   AND (sqlc.arg(visibility)::text = '' OR site.visibility = sqlc.arg(visibility))
   AND (
       sqlc.arg(query_text)::text = ''
       OR b.name ILIKE '%' || sqlc.arg(query_text)::text || '%'
       OR site.normalized_host ILIKE '%' || sqlc.arg(query_text)::text || '%'
       OR site.short_id = sqlc.arg(query_text)::text
       OR site.custom_id = sqlc.arg(query_text)::text
   )
 ORDER BY site.updated_at DESC, site.id DESC
 LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountSitesForManagement :one
SELECT count(*)::bigint
  FROM site_registry.sites AS site JOIN blog.blogs b ON b.id = site.id
 WHERE site.blog_status = 'BLOG'
   AND (sqlc.arg(visibility)::text = '' OR site.visibility = sqlc.arg(visibility))
   AND (
       sqlc.arg(query_text)::text = ''
       OR b.name ILIKE '%' || sqlc.arg(query_text)::text || '%'
       OR site.normalized_host ILIKE '%' || sqlc.arg(query_text)::text || '%'
       OR site.short_id = sqlc.arg(query_text)::text
       OR site.custom_id = sqlc.arg(query_text)::text
   );

-- name: SaveSiteAuditReviewDraft :one
UPDATE site_review.site_audits
   SET review_draft_snapshot = sqlc.arg(review_draft_snapshot),
       review_draft_revision = review_draft_revision + 1,
       review_draft_updated_by = sqlc.arg(review_draft_updated_by),
       review_draft_updated_at = clock_timestamp()
 WHERE id = sqlc.arg(id)
   AND status = 'PENDING'
   AND action IN ('CREATE', 'UPDATE')
   AND review_draft_revision = sqlc.arg(expected_review_draft_revision)
RETURNING *;

-- name: DiscardSiteAuditReviewDraft :one
UPDATE site_review.site_audits
   SET review_draft_snapshot = NULL,
       review_draft_revision = review_draft_revision + 1,
       review_draft_updated_by = sqlc.arg(review_draft_updated_by),
       review_draft_updated_at = clock_timestamp()
 WHERE id = sqlc.arg(id)
   AND status = 'PENDING'
   AND action IN ('CREATE', 'UPDATE')
   AND review_draft_revision = sqlc.arg(expected_review_draft_revision)
RETURNING *;

-- name: ApproveSiteAudit :one
UPDATE site_review.site_audits
   SET status = 'APPROVED',
       site_id = COALESCE(sqlc.narg(site_id), site_id),
       final_snapshot = sqlc.arg(final_snapshot),
       reviewer_comment = sqlc.narg(reviewer_comment),
       reviewed_by = sqlc.arg(reviewed_by),
       reviewed_at = clock_timestamp()
 WHERE id = sqlc.arg(id) AND status = 'PENDING'
RETURNING *;

-- name: RejectSiteAudit :one
UPDATE site_review.site_audits
   SET status = 'REJECTED',
       reviewer_comment = sqlc.arg(reviewer_comment),
       reviewed_by = sqlc.arg(reviewed_by),
       reviewed_at = clock_timestamp()
 WHERE id = sqlc.arg(id) AND status = 'PENDING'
RETURNING *;
