-- name: SiteControl :one
SELECT directory.site_blocker(s.id,s.normalized_host)::text AS blocker,
       (o.id IS NOT NULL)::boolean AS owned,
       COALESCE(o.address=s.scheme||'://'||s.normalized_host||s.base_path,false)::boolean AS address_matches,
       (directory.former_site_owner(s.id) IS NOT NULL)::boolean AS former
  FROM site_registry.sites s LEFT JOIN site_relations.site_ownerships o ON o.site_id=s.id WHERE s.id=$1;

-- name: GetFormerSite :one
SELECT s.* FROM site_registry.sites s WHERE s.short_id=$1 AND s.visibility='REMOVED'
 AND s.blog_status='BLOG' AND directory.former_site_owner(s.id)=sqlc.arg(applicant)::uuid;

-- name: CaptureSiteChange :one
SELECT directory.site_change_state(sqlc.arg(site_id)::uuid)::jsonb AS snapshot;

-- name: RecordSiteChange :exec
INSERT INTO site_review.site_changes(site_id,actor_id,kind,reason,site_revision,before_state,after_state,audit_id,reverts,owner_id,batch_id)
SELECT s.id,sqlc.arg(actor_id),sqlc.arg(kind),sqlc.arg(reason),s.revision,sqlc.narg(before_state)::jsonb,
       directory.site_change_state(s.id),sqlc.narg(audit_id),sqlc.narg(reverts),sqlc.narg(owner_id),sqlc.narg(batch_id)
 FROM site_registry.sites s WHERE s.id=sqlc.arg(site_id);

-- name: SiteChanges :many
SELECT c.id,c.actor_id,c.kind,c.reason,c.site_revision,c.created_at,c.batch_id,c.audit_id,c.reverts,c.owner_id,
       COALESCE(original.kind='REVOKE',false)::boolean AS restores_owner,
       COALESCE(original.site_revision,0)::bigint AS original_revision,
       COALESCE(actor.display_name,'')::text AS actor_name, COALESCE(actor.username,'')::text AS actor_username,
       COALESCE(c.before_state->'profile'->>'name','')::text AS prior_name,COALESCE(c.after_state->'profile'->>'name','')::text AS result_name,
       (c.reverts IS NULL AND c.after_state=(SELECT directory.site_change_state($1))
        AND NOT EXISTS(SELECT FROM site_review.site_changes r WHERE r.reverts=c.id)
        AND NOT EXISTS (SELECT FROM site_review.site_changes n WHERE n.site_id=c.site_id AND n.id>c.id AND n.reverts IS NULL
        AND NOT EXISTS(SELECT FROM site_review.site_changes u WHERE u.reverts=n.id)))::boolean AS latest
 FROM site_review.site_changes c
 LEFT JOIN site_review.site_changes original ON original.id=c.reverts AND original.site_id=c.site_id
 LEFT JOIN identity.users actor ON actor.id=c.actor_id AND actor.deleted_at IS NULL
 WHERE c.site_id=$1 ORDER BY c.id DESC LIMIT 100;

-- name: RestoreSiteChange :exec
SELECT directory.revert_site_state(sqlc.arg(change_id)::uuid,sqlc.arg(actor_id)::uuid);

-- name: ReversibleSiteChange :one
SELECT c.* FROM site_review.site_changes c WHERE c.site_id=$1 AND c.id=$2 AND c.reverts IS NULL
 AND NOT EXISTS (SELECT FROM site_review.site_changes r WHERE r.reverts=c.id)
 AND NOT EXISTS (SELECT FROM site_review.site_changes n WHERE n.site_id=c.site_id AND n.id>c.id AND n.reverts IS NULL
   AND NOT EXISTS(SELECT FROM site_review.site_changes u WHERE u.reverts=n.id))
 AND c.after_state=directory.site_change_state(c.site_id);

-- name: ReinstateSiteOwnership :execrows
INSERT INTO site_relations.site_ownerships(site_id,user_id,address,verified_claim_id)
SELECT c.site_id,c.owner_id,c.before_state->'ownership'->>'address',(c.before_state->'ownership'->>'claim')::uuid
 FROM site_review.site_changes c JOIN site_registry.sites s ON s.id=c.site_id JOIN identity.users u ON u.id=c.owner_id
 WHERE c.id=$1 AND c.kind='REVOKE' AND u.access_status='ACTIVE' AND u.deleted_at IS NULL AND u.deletion_requested_at IS NULL
 AND NOT directory.is_redirected(s.id) AND s.visibility<>'REMOVED' AND s.blog_status='BLOG' AND s.scheme||'://'||s.normalized_host||s.base_path=c.before_state->'ownership'->>'address'
 AND NOT EXISTS(SELECT FROM site_relations.site_ownership_events e WHERE e.site_id=c.site_id AND e.created_at>c.created_at)
 AND NOT EXISTS(SELECT FROM site_review.site_changes m WHERE m.site_id=c.site_id AND m.id>c.id AND m.after_state->'profile'->>'visibility'='REMOVED')
 ON CONFLICT DO NOTHING;

-- name: BumpSiteRevision :exec
UPDATE site_registry.sites SET revision=revision+1 WHERE id=$1;

-- name: IsReviewParticipant :one
SELECT EXISTS(SELECT FROM site_review.site_audits a WHERE a.id=$1 AND (a.submitter_user_id=sqlc.arg(actor_id)::uuid OR
 EXISTS(SELECT FROM site_relations.owner_friend_link_requests r WHERE r.audit_id=a.id AND r.user_id=sqlc.arg(actor_id)::uuid)))::boolean;

-- name: TakeClosureNotice :one
WITH job AS (UPDATE runtime_cache.closed_audit_notices SET attempts=attempts+1,next_attempt=now()+interval '5 minutes'
 WHERE audit_id=(SELECT audit_id FROM runtime_cache.closed_audit_notices WHERE next_attempt<=now() AND attempts<4
 ORDER BY next_attempt LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING audit_id,attempts)
SELECT a.id,a.action,(CASE WHEN a.action = 'UPDATE' AND a.base_snapshot @> '{"resubmission":true}'::jsonb
            THEN CASE WHEN a.base_snapshot->>'visibility' = 'REMOVED' THEN 'RELIST' ELSE 'RECLASSIFY' END
            ELSE a.action END)::text AS intent,a.source_channel,a.submitter_email,a.reviewer_comment,job.attempts
 FROM job JOIN site_review.site_audits a ON a.id=job.audit_id AND a.status='CLOSED';

-- name: FinishClosureNotice :exec
DELETE FROM runtime_cache.closed_audit_notices WHERE audit_id=$1;

-- name: HasActiveOwnerAudit :one
SELECT EXISTS(SELECT FROM site_relations.site_ownerships o JOIN site_registry.sites s ON s.id=o.site_id
 WHERE o.site_id=$1 AND o.id=$2 AND o.user_id=$3 AND o.address=s.scheme||'://'||s.normalized_host||s.base_path AND s.visibility<>'REMOVED')::boolean;

-- name: ResumeFriendRequest :one
SELECT directory.resume_friend_request()::boolean;

-- name: TakeFriendNotice :one
WITH job AS (UPDATE runtime_cache.friend_link_notices SET attempts=attempts+1,next_attempt=now()+interval '5 minutes'
 WHERE request_id=(SELECT request_id FROM runtime_cache.friend_link_notices WHERE next_attempt<=now() AND attempts<4
 ORDER BY next_attempt LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING request_id,attempts)
SELECT job.request_id,job.attempts,u.email FROM job
 JOIN site_relations.owner_friend_link_requests r ON r.id=job.request_id
 LEFT JOIN identity.users u ON u.id=r.user_id AND u.access_status='ACTIVE' AND u.deleted_at IS NULL AND u.deletion_requested_at IS NULL;

-- name: FinishFriendNotice :exec
DELETE FROM runtime_cache.friend_link_notices WHERE request_id=$1;

-- name: LockRecommendationSources :exec
SELECT s.id FROM site_registry.sites s JOIN site_relations.owner_friend_link_requests r ON r.source_site_id=s.id
 WHERE r.audit_id=$1 AND r.status='PENDING' ORDER BY s.id FOR UPDATE OF s;

-- name: HasTaxonomyDrift :one
SELECT EXISTS(SELECT FROM site_review.site_changes WHERE site_id=$1 AND site_revision>$2 AND kind='TAXONOMY')::boolean;
