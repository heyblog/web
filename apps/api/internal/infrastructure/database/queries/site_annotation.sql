-- name: ListAnnotationSites :many
SELECT site.short_id, site.scheme, site.normalized_host, site.base_path, site.blog_status,
       site.revision, site.updated_at, site.friends_annotated, site.basic_annotated, site.visibility,
       COALESCE(p.data->>'name', site.normalized_host)::text AS name,
       COALESCE((p.data->>'is_ai_operated')::boolean, false)::boolean AS is_ai_operated,
       directory.site_blocker(site.id,site.normalized_host)::text AS blocker, COALESCE(pending.id::text, '')::text AS pending_audit_id
  FROM site_registry.sites AS site
 CROSS JOIN LATERAL site_review.last_profile(site.id) AS p(data)
  LEFT JOIN LATERAL (
      SELECT audit.id
        FROM site_review.site_audits AS audit
       WHERE audit.status = 'PENDING'
         AND (audit.site_id = site.id OR (
             audit.action = 'CREATE' AND audit.proposed_snapshot->>'normalized_host' = site.normalized_host
         ))
       ORDER BY audit.created_at, audit.id LIMIT 1
  ) AS pending ON true
  CROSS JOIN LATERAL directory.annotation_stage_complete(
      sqlc.arg(mode)::text, site.blog_status, site.basic_annotated, site.friends_annotated
  ) AS stage(completed)
 WHERE (sqlc.arg(blog_status)::text = 'ALL' OR site.blog_status = sqlc.arg(blog_status))
   AND NOT directory.is_redirected(site.id)
   AND stage.completed IS NOT NULL
   AND (sqlc.arg(progress)::text <> 'pending' OR (site.visibility<>'REMOVED' AND directory.site_blocker(site.id,site.normalized_host)=''))
   AND (sqlc.arg(progress)::text = 'all' OR stage.completed = (sqlc.arg(progress) = 'done'))
   AND (sqlc.arg(query_text)::text = ''
        OR strpos(lower(COALESCE(p.data->>'name', site.normalized_host)), lower(sqlc.arg(query_text))) > 0
        OR strpos(lower(site.scheme || '://' || site.normalized_host || site.base_path), lower(sqlc.arg(query_text))) > 0
        OR site.short_id = sqlc.arg(query_text) OR site.custom_id = sqlc.arg(query_text))
 ORDER BY site.updated_at DESC, site.id DESC
 LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountAnnotationSites :one
SELECT count(*)::bigint
  FROM site_registry.sites AS site
 CROSS JOIN LATERAL site_review.last_profile(site.id) AS p(data)
  CROSS JOIN LATERAL directory.annotation_stage_complete(
      sqlc.arg(mode)::text, site.blog_status, site.basic_annotated, site.friends_annotated
  ) AS stage(completed)
 WHERE (sqlc.arg(blog_status)::text = 'ALL' OR site.blog_status = sqlc.arg(blog_status))
   AND NOT directory.is_redirected(site.id)
   AND stage.completed IS NOT NULL
   AND (sqlc.arg(progress)::text <> 'pending' OR (site.visibility<>'REMOVED' AND directory.site_blocker(site.id,site.normalized_host)=''))
   AND (sqlc.arg(progress)::text = 'all' OR stage.completed = (sqlc.arg(progress) = 'done'))
   AND (sqlc.arg(query_text)::text = ''
        OR strpos(lower(COALESCE(p.data->>'name', site.normalized_host)), lower(sqlc.arg(query_text))) > 0
        OR strpos(lower(site.scheme || '://' || site.normalized_host || site.base_path), lower(sqlc.arg(query_text))) > 0
        OR site.short_id = sqlc.arg(query_text) OR site.custom_id = sqlc.arg(query_text));

-- name: AnnotationPendingAudit :one
SELECT COALESCE((
    SELECT audit.id::text
      FROM site_review.site_audits AS audit
     WHERE audit.status = 'PENDING'
       AND (audit.site_id = sqlc.arg(site_id)::uuid OR (
           audit.action = 'CREATE' AND audit.proposed_snapshot->>'normalized_host' = sqlc.arg(host)::text
       ))
     ORDER BY audit.created_at, audit.id LIMIT 1
), '')::text;

-- name: UpdateSiteAnnotation :one
UPDATE site_registry.sites
   SET scheme = sqlc.arg(scheme),
       normalized_host = sqlc.arg(normalized_host),
       base_path = sqlc.arg(base_path),
       blog_status = sqlc.arg(blog_status),
       basic_annotated = sqlc.arg(basic_annotated),
       friends_annotated = sqlc.arg(friends_annotated),
       revision = revision + 1
 WHERE id = sqlc.arg(site_id) AND revision = sqlc.arg(revision)
RETURNING *;

-- name: ListRecordedOutgoingLinks :many
SELECT link.target_host::text AS target_host, link.target_url::text AS target_url,
       link.link_status::text AS link_status, link.updated_at_ms::bigint AS updated_at_ms,
       link.target_site::jsonb AS target_site
  FROM directory.annotation_outgoing_links(sqlc.arg(site_id)::uuid) AS link
 ORDER BY link.target_host;

-- name: ListRecordedIncomingLinks :many
SELECT link.source_short_id::text AS source_short_id, link.source_name::text AS source_name,
       link.source_summary::text AS source_summary, link.source_blog_status::text AS source_blog_status,
       link.source_url::text AS source_url, link.link_status::text AS link_status
  FROM directory.annotation_incoming_links(sqlc.arg(host)::text) AS link
 ORDER BY source_url, source_short_id;

-- name: LockFriendGraphWrite :exec
SELECT directory.lock_friend_graph_write();

-- name: InsertSiteAnnotationHistory :exec
INSERT INTO site_review.site_annotation_history (
    site_id, actor_id, site_revision, source, site_audit_id, reason, before_snapshot, after_snapshot
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ListSiteAnnotationHistory :many
SELECT history.*, actor.display_name AS actor_name
  FROM site_review.site_annotation_history AS history
  JOIN identity.users AS actor ON actor.id = history.actor_id
 WHERE site_id = sqlc.arg(site_id)
 ORDER BY site_revision DESC
 LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountSiteAnnotationHistory :one
SELECT count(*)::bigint FROM site_review.site_annotation_history WHERE site_id = $1;

-- name: LatestNonBlogClassificationRevision :one
SELECT COALESCE(MAX(site_revision), 0)::bigint
  FROM site_review.site_annotation_history
 WHERE site_id = $1 AND source = 'ANNOTATION'
   AND after_snapshot->>'blog_status' = 'NON_BLOG'
   AND before_snapshot->>'blog_status' IS DISTINCT FROM 'NON_BLOG';

-- name: GetAnnotationStatusCounts :one
SELECT count(*)::bigint AS total,
       count(*) FILTER (WHERE blog_status = 'UNREVIEWED')::bigint AS unreviewed,
       count(*) FILTER (WHERE blog_status = 'BLOG')::bigint AS blog,
       count(*) FILTER (WHERE blog_status = 'HYBRID')::bigint AS hybrid,
       count(*) FILTER (WHERE blog_status = 'NON_BLOG')::bigint AS non_blog,
       count(*) FILTER (WHERE blog_status = 'URL_INVALID')::bigint AS invalid_url_count,
       count(*) FILTER (WHERE blog_status <> 'UNREVIEWED')::bigint AS quick_completed,
       count(*) FILTER (WHERE basic_annotated)::bigint AS basic_completed,
       count(*) FILTER (WHERE friends_annotated)::bigint AS friends_completed,
       count(*) FILTER (WHERE blog_status='UNREVIEWED' AND (visibility='REMOVED' OR directory.site_blocker(id,normalized_host)<>''))::bigint AS quick_blocked,
       count(*) FILTER (WHERE blog_status='BLOG' AND NOT basic_annotated AND (visibility='REMOVED' OR directory.site_blocker(id,normalized_host)<>''))::bigint AS basic_blocked,
       count(*) FILTER (WHERE blog_status='BLOG' AND NOT friends_annotated AND (visibility='REMOVED' OR directory.site_blocker(id,normalized_host)<>''))::bigint AS friends_blocked
  FROM site_registry.sites WHERE NOT directory.is_redirected(id);

-- name: GetActorAnnotationCounts :one
SELECT count(DISTINCT site_id)::bigint AS annotated_sites,
       count(DISTINCT site_id) FILTER (
           WHERE created_at >= (date_trunc('day', now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai')
       )::bigint AS today_annotated_sites
  FROM site_review.site_annotation_history
 WHERE actor_id = sqlc.arg(actor_id)::uuid AND source = 'ANNOTATION';

-- name: PickNextAnnotationSite :one
SELECT short_id
  FROM site_registry.sites
 WHERE directory.annotation_stage_complete(
           sqlc.arg(mode)::text, blog_status, basic_annotated, friends_annotated
       ) = false
   AND directory.site_blocker(id,normalized_host)='' AND visibility<>'REMOVED'
   AND (sqlc.arg(exclude_short_id)::text = '' OR short_id <> sqlc.arg(exclude_short_id))
 ORDER BY random()
 LIMIT 1;

-- name: LockAnnotationEndpoints :many
SELECT id FROM site_registry.sites
 WHERE id=sqlc.arg(source_id) OR normalized_host=ANY(sqlc.arg(hosts)::text[])
 ORDER BY id FOR UPDATE;

-- name: SearchAnnotationFriendHosts :many
SELECT s.normalized_host FROM site_registry.sites s
 LEFT JOIN blog.blogs b ON b.id=s.id
 WHERE s.normalized_host=sqlc.arg(host)::text OR s.short_id=sqlc.arg(term)::text
    OR strpos(s.normalized_host, lower(sqlc.arg(term)))>0
    OR strpos(lower(coalesce(b.name,site_review.last_profile(s.id)->>'name')),lower(sqlc.arg(term)))>0
 ORDER BY (s.normalized_host=sqlc.arg(host)) DESC, (s.short_id=sqlc.arg(term)) DESC,
          (s.blog_status='BLOG') DESC, s.normalized_host
 LIMIT 12;

-- name: AnnotationFriendTargets :many
SELECT s.short_id, s.normalized_host, s.blog_status, s.visibility,
       (s.scheme||'://'||s.normalized_host||s.base_path)::text AS url,
       COALESCE(p.data->>'name',s.normalized_host)::text AS name,
       COALESCE(p.data->>'summary','')::text AS summary,
       directory.is_redirected(s.id)::boolean AS redirected,
       EXISTS(SELECT FROM site_review.site_audits a
               WHERE a.site_id=s.id AND a.action='DELETE' AND a.status='PENDING') AS pending_delete
  FROM site_registry.sites s
 CROSS JOIN LATERAL site_review.last_profile(s.id) AS p(data)
 WHERE s.normalized_host=ANY(sqlc.arg(hosts)::text[]) OR s.short_id=ANY(sqlc.arg(short_ids)::text[]);
