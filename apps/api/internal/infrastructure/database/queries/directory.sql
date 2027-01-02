-- name: CreateSite :one
INSERT INTO site_registry.sites (short_id, custom_id, scheme, normalized_host, base_path, blog_status, basic_annotated)
VALUES ($1, $2, $3, $4, $5, 'BLOG', true)
RETURNING *;

-- name: SaveSiteProfile :exec
-- The caller has just inserted or revision-checked the parent in the same transaction.
WITH profile AS (
    SELECT s.id, s.blog_status, sqlc.arg(name)::text AS name, sqlc.arg(summary)::text AS summary,
           COALESCE(sqlc.arg(tag_cascade_id)::uuid, (
               SELECT id FROM taxonomy.tag_cascades WHERE scope = 'SITE' AND taxonomy_key = 'other/topic-other-other'
           )) AS tag_cascade_id,
           sqlc.arg(is_ai_operated)::boolean AS is_ai_operated
      FROM site_registry.sites s WHERE s.id = sqlc.arg(site_id)
), saved AS (
    UPDATE blog.blogs b
       SET name = p.name, summary = p.summary, tag_cascade_id = p.tag_cascade_id, is_ai_operated = p.is_ai_operated
      FROM profile p WHERE p.blog_status = 'BLOG' AND b.id = p.id
    RETURNING b.id
), created AS (
    INSERT INTO blog.blogs (id, name, summary, tag_cascade_id, is_ai_operated)
    SELECT id, name, summary, tag_cascade_id, is_ai_operated FROM profile p
     WHERE p.blog_status = 'BLOG' AND NOT EXISTS (SELECT 1 FROM saved s WHERE s.id = p.id)
)
INSERT INTO site_review.profile_snapshots (site_id, profile)
SELECT s.id, to_jsonb(s) || to_jsonb(p)
  FROM profile p JOIN site_registry.sites s ON s.id = p.id
 WHERE p.blog_status <> 'BLOG'
   AND NOT COALESCE(site_review.last_profile(s.id) @> (to_jsonb(p) - 'id' - 'blog_status'), false);

-- name: LockSiteByID :one
SELECT * FROM site_registry.sites WHERE id = $1 FOR UPDATE;

-- name: GetRegistrySiteByID :one
SELECT * FROM site_registry.sites WHERE id = $1;

-- name: GetRegistrySiteByHost :one
SELECT * FROM site_registry.sites WHERE normalized_host = $1;

-- name: GetRegistrySiteByShortID :one
SELECT * FROM site_registry.sites WHERE short_id = $1;

-- name: GetSiteByID :one
SELECT site.*, COALESCE(p.data->>'name', site.normalized_host)::text AS name,
       COALESCE(p.data->>'summary', '')::text AS summary,
       (p.data->>'tag_cascade_id')::uuid AS tag_cascade_id,
       COALESCE((p.data->>'is_ai_operated')::boolean, false)::boolean AS is_ai_operated, directory.is_redirected(site.id)::boolean AS redirected
  FROM site_registry.sites AS site
 CROSS JOIN LATERAL site_review.last_profile(site.id) AS p(data)
 WHERE site.id = $1;

-- name: GetSiteByShortID :one
SELECT site.*, COALESCE(p.data->>'name', site.normalized_host)::text AS name,
       COALESCE(p.data->>'summary', '')::text AS summary,
       (p.data->>'tag_cascade_id')::uuid AS tag_cascade_id,
       COALESCE((p.data->>'is_ai_operated')::boolean, false)::boolean AS is_ai_operated, directory.is_redirected(site.id)::boolean AS redirected
  FROM site_registry.sites AS site
 CROSS JOIN LATERAL site_review.last_profile(site.id) AS p(data)
 WHERE site.short_id = $1;

-- name: GetSiteByHost :one
SELECT site.*, COALESCE(p.data->>'name', site.normalized_host)::text AS name,
       COALESCE(p.data->>'summary', '')::text AS summary,
       (p.data->>'tag_cascade_id')::uuid AS tag_cascade_id,
       COALESCE((p.data->>'is_ai_operated')::boolean, false)::boolean AS is_ai_operated, directory.is_redirected(site.id)::boolean AS redirected
  FROM site_registry.sites AS site
 CROSS JOIN LATERAL site_review.last_profile(site.id) AS p(data)
 WHERE site.normalized_host = $1;

-- name: GetSiteByCustomID :one
SELECT site.*, b.name, b.summary, b.tag_cascade_id, b.is_ai_operated, directory.is_redirected(site.id)::boolean AS redirected
  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id
 WHERE site.custom_id = $1;

-- name: ListVisibleSites :many
SELECT site.*, b.name, b.summary, b.tag_cascade_id, b.is_ai_operated, directory.is_redirected(site.id)::boolean AS redirected
  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id
 WHERE blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND visibility = 'VISIBLE'
 ORDER BY joined_at DESC, site.id DESC
 LIMIT $1 OFFSET $2;

-- name: ListRandomVisibleSites :many
SELECT site.*, b.name, b.summary, b.tag_cascade_id, b.is_ai_operated, directory.is_redirected(site.id)::boolean AS redirected
  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id
 WHERE blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND visibility = 'VISIBLE'
 ORDER BY random()
LIMIT $1;

-- name: PickRandomVisibleSite :one
SELECT site.*, b.name, b.summary, b.tag_cascade_id, b.is_ai_operated, directory.is_redirected(site.id)::boolean AS redirected
  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id
 WHERE site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.visibility = 'VISIBLE'
   AND (sqlc.arg(level1_tag_name)::text = '' OR EXISTS (
       SELECT 1 FROM taxonomy.tag_cascades AS cascade
       JOIN taxonomy.tags AS tag ON tag.id = cascade.level1_tag_id
       WHERE cascade.id = b.tag_cascade_id AND cascade.scope = 'SITE'
         AND tag.normalized_name=lower(btrim(sqlc.arg(level1_tag_name)::text))
   ))
   AND (sqlc.arg(level2_tag_name)::text = '' OR EXISTS (
       SELECT 1 FROM taxonomy.tag_cascades AS cascade
       JOIN taxonomy.tags AS tag ON tag.id = cascade.level2_tag_id
       WHERE cascade.id = b.tag_cascade_id AND cascade.scope = 'SITE'
         AND tag.normalized_name=lower(btrim(sqlc.arg(level2_tag_name)::text))
   ))
 ORDER BY random()
 LIMIT 1;

-- name: ListEnabledSiteTagCascades :many
SELECT cascade.id, cascade.taxonomy_key, cascade.sort_order,
       level1.id AS level1_id, level1.name AS level1_name,
       level2.id AS level2_id, level2.name AS level2_name
  FROM taxonomy.tag_cascades AS cascade
  JOIN taxonomy.tags AS level1 ON level1.id = cascade.level1_tag_id
  JOIN taxonomy.tags AS level2 ON level2.id = cascade.level2_tag_id
 WHERE cascade.scope = 'SITE' AND cascade.is_enabled
   AND level1.is_enabled AND level2.is_enabled
 ORDER BY cascade.sort_order, cascade.id;

-- name: ListPublicSiteTagCascades :many
SELECT cascade.id,cascade.taxonomy_key,cascade.sort_order,
 level1.id AS level1_id,level1.name AS level1_name,
 level2.id AS level2_id,level2.name AS level2_name
 FROM taxonomy.tag_cascades cascade
 JOIN taxonomy.tags level1 ON level1.id=cascade.level1_tag_id
 JOIN taxonomy.tags level2 ON level2.id=cascade.level2_tag_id
 WHERE cascade.scope='SITE' AND cascade.merged_into_id IS NULL
 ORDER BY cascade.sort_order,cascade.id;

-- name: GetReadableSiteTagCascade :one
SELECT cascade.id, cascade.taxonomy_key, cascade.sort_order,
       level1.id AS level1_id, level1.name AS level1_name, level1.description AS level1_description,
       level2.id AS level2_id, level2.name AS level2_name, level2.description AS level2_description
  FROM taxonomy.tag_cascades AS cascade
  JOIN taxonomy.tags AS level1 ON level1.id = cascade.level1_tag_id
  JOIN taxonomy.tags AS level2 ON level2.id = cascade.level2_tag_id
 WHERE cascade.id = $1 AND cascade.scope = 'SITE' AND cascade.merged_into_id IS NULL;

-- name: CountVisibleSites :one
SELECT count(*)::bigint AS site_count, count(o.site_id)::bigint AS verified_site_count
  FROM site_registry.sites s
  LEFT JOIN site_relations.site_ownerships o ON o.site_id = s.id
    AND o.address = s.scheme || '://' || s.normalized_host || s.base_path
 WHERE s.blog_status = 'BLOG' AND NOT directory.is_redirected(s.id) AND s.visibility = 'VISIBLE';

-- name: CountDirectorySitesByStatus :one
SELECT count(*) FILTER (WHERE site.visibility = 'VISIBLE')::bigint AS normal_count,
       count(*) FILTER (WHERE site.visibility = 'HIDDEN')::bigint AS abnormal_count
  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id
 WHERE site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.visibility IN ('VISIBLE', 'HIDDEN')
   AND (
       sqlc.arg(query_text)::text = ''
       OR strpos(
           lower(b.name || ' ' || site.normalized_host || ' ' || b.summary),
           lower(sqlc.arg(query_text)::text)
       ) > 0
       OR site.id IN (
           SELECT assignment.site_id FROM blog.site_tags AS assignment
           JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
           WHERE strpos(tag.normalized_name, lower(sqlc.arg(query_text)::text)) > 0
       )
       OR b.tag_cascade_id IN (
           SELECT cascade.id FROM taxonomy.tag_cascades AS cascade
           JOIN taxonomy.tags AS tag ON tag.id IN (cascade.level1_tag_id, cascade.level2_tag_id)
           WHERE strpos(tag.normalized_name, lower(sqlc.arg(query_text)::text)) > 0
       )
   )
   AND (sqlc.arg(level1_tag_name)::text = '' OR EXISTS (
       SELECT 1 FROM taxonomy.tag_cascades AS cascade
       JOIN taxonomy.tags AS tag ON tag.id = cascade.level1_tag_id
       WHERE cascade.id = b.tag_cascade_id
         AND tag.normalized_name = lower(btrim(sqlc.arg(level1_tag_name)::text))
   ))
   AND (sqlc.arg(level2_tag_name)::text = '' OR EXISTS (
       SELECT 1 FROM taxonomy.tag_cascades AS cascade
       JOIN taxonomy.tags AS tag ON tag.id = cascade.level2_tag_id
       WHERE cascade.id = b.tag_cascade_id
         AND tag.normalized_name = lower(btrim(sqlc.arg(level2_tag_name)::text))
   ))
   AND (coalesce(cardinality(sqlc.arg(tertiary_tag_names)::text[]), 0) = 0 OR (
       SELECT count(DISTINCT tag.normalized_name)
       FROM blog.site_tags AS assignment
       JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
       WHERE assignment.site_id = site.id AND assignment.role = 'TERTIARY'
         AND tag.normalized_name = ANY(ARRAY(SELECT DISTINCT lower(btrim(value)) FROM unnest(sqlc.arg(tertiary_tag_names)::text[]) value))
   ) = cardinality(ARRAY(SELECT DISTINCT lower(btrim(value)) FROM unnest(sqlc.arg(tertiary_tag_names)::text[]) value)))
   AND (
       coalesce(cardinality(sqlc.arg(warning_names)::text[]), 0) = 0
       OR EXISTS (
           SELECT 1
             FROM blog.site_tags AS assignment
             JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
            WHERE assignment.site_id = site.id
              AND assignment.role = 'WARNING'
              AND tag.normalized_name = ANY(ARRAY(SELECT DISTINCT lower(btrim(value)) FROM unnest(sqlc.arg(warning_names)::text[]) value))
       )
   )
   AND (
       cardinality(sqlc.arg(technology_names)::text[]) = 0
       OR EXISTS (
           SELECT 1
             FROM blog.site_software_components AS assignment
             JOIN taxonomy.software_components AS component ON component.id = assignment.component_id
            WHERE assignment.site_id = site.id
              AND component.is_enabled
              AND component.normalized_name = ANY(sqlc.arg(technology_names)::text[])
       )
   )
   AND (
       cardinality(sqlc.arg(access_scopes)::text[]) = 0
       OR site.access_scope = ANY(sqlc.arg(access_scopes)::text[])
   )
   AND (
       sqlc.arg(feed_mode)::text = 'any'
       OR (
           sqlc.arg(feed_mode)::text = 'with'
           AND EXISTS (
               SELECT 1
                 FROM blog.site_feeds AS feed
                WHERE feed.site_id = site.id AND feed.is_enabled
           )
       )
       OR (
           sqlc.arg(feed_mode)::text = 'without'
           AND NOT EXISTS (
               SELECT 1
                 FROM blog.site_feeds AS feed
                WHERE feed.site_id = site.id AND feed.is_enabled
           )
       )
   );

-- name: ListDirectorySites :many
SELECT site.*, b.name, b.summary, b.tag_cascade_id, b.is_ai_operated, directory.is_redirected(site.id)::boolean AS redirected
  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id
 WHERE site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.visibility = sqlc.arg(site_visibility)::text
   AND (
       sqlc.arg(query_text)::text = ''
       OR strpos(
           lower(b.name || ' ' || site.normalized_host || ' ' || b.summary),
           lower(sqlc.arg(query_text)::text)
       ) > 0
       OR site.id IN (
           SELECT assignment.site_id FROM blog.site_tags AS assignment
           JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
           WHERE strpos(tag.normalized_name, lower(sqlc.arg(query_text)::text)) > 0
       )
       OR b.tag_cascade_id IN (
           SELECT cascade.id FROM taxonomy.tag_cascades AS cascade
           JOIN taxonomy.tags AS tag ON tag.id IN (cascade.level1_tag_id, cascade.level2_tag_id)
           WHERE strpos(tag.normalized_name, lower(sqlc.arg(query_text)::text)) > 0
       )
   )
   AND (sqlc.arg(level1_tag_name)::text = '' OR EXISTS (
       SELECT 1 FROM taxonomy.tag_cascades AS cascade
       JOIN taxonomy.tags AS tag ON tag.id = cascade.level1_tag_id
       WHERE cascade.id = b.tag_cascade_id
         AND tag.normalized_name = lower(btrim(sqlc.arg(level1_tag_name)::text))
   ))
   AND (sqlc.arg(level2_tag_name)::text = '' OR EXISTS (
       SELECT 1 FROM taxonomy.tag_cascades AS cascade
       JOIN taxonomy.tags AS tag ON tag.id = cascade.level2_tag_id
       WHERE cascade.id = b.tag_cascade_id
         AND tag.normalized_name = lower(btrim(sqlc.arg(level2_tag_name)::text))
   ))
   AND (coalesce(cardinality(sqlc.arg(tertiary_tag_names)::text[]), 0) = 0 OR (
       SELECT count(DISTINCT tag.normalized_name)
       FROM blog.site_tags AS assignment
       JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
       WHERE assignment.site_id = site.id AND assignment.role = 'TERTIARY'
         AND tag.normalized_name = ANY(ARRAY(SELECT DISTINCT lower(btrim(value)) FROM unnest(sqlc.arg(tertiary_tag_names)::text[]) value))
   ) = cardinality(ARRAY(SELECT DISTINCT lower(btrim(value)) FROM unnest(sqlc.arg(tertiary_tag_names)::text[]) value)))
   AND (
       coalesce(cardinality(sqlc.arg(warning_names)::text[]), 0) = 0
       OR EXISTS (
           SELECT 1
             FROM blog.site_tags AS assignment
             JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
            WHERE assignment.site_id = site.id
              AND assignment.role = 'WARNING'
              AND tag.normalized_name = ANY(ARRAY(SELECT DISTINCT lower(btrim(value)) FROM unnest(sqlc.arg(warning_names)::text[]) value))
		   )
   )
   AND (
       cardinality(sqlc.arg(technology_names)::text[]) = 0
       OR EXISTS (
           SELECT 1
             FROM blog.site_software_components AS assignment
             JOIN taxonomy.software_components AS component ON component.id = assignment.component_id
            WHERE assignment.site_id = site.id
              AND component.is_enabled
			  AND component.normalized_name = ANY(sqlc.arg(technology_names)::text[])
			   )
   )
   AND (
       cardinality(sqlc.arg(access_scopes)::text[]) = 0
       OR site.access_scope = ANY(sqlc.arg(access_scopes)::text[])
   )
   AND (
       sqlc.arg(feed_mode)::text = 'any'
       OR (
           sqlc.arg(feed_mode)::text = 'with'
           AND EXISTS (
               SELECT 1
                 FROM blog.site_feeds AS feed
                WHERE feed.site_id = site.id AND feed.is_enabled
           )
       )
       OR (
           sqlc.arg(feed_mode)::text = 'without'
           AND NOT EXISTS (
               SELECT 1
                 FROM blog.site_feeds AS feed
                WHERE feed.site_id = site.id AND feed.is_enabled
           )
       )
   )
 ORDER BY
       CASE WHEN sqlc.arg(sort_mode)::text = 'random'
           THEN md5(sqlc.arg(seed)::text || ':' || site.short_id)
       END,
       CASE WHEN sqlc.arg(sort_mode)::text = 'joined' AND sqlc.arg(sort_order)::text = 'desc'
           THEN site.joined_at
       END DESC,
       CASE WHEN sqlc.arg(sort_mode)::text = 'joined' AND sqlc.arg(sort_order)::text = 'asc'
           THEN site.joined_at
       END ASC,
       CASE WHEN sqlc.arg(sort_mode)::text = 'updated' AND sqlc.arg(sort_order)::text = 'desc'
           THEN site.updated_at
       END DESC,
       CASE WHEN sqlc.arg(sort_mode)::text = 'updated' AND sqlc.arg(sort_order)::text = 'asc'
           THEN site.updated_at
       END ASC,
       site.short_id
 LIMIT sqlc.arg(page_limit)::integer
OFFSET sqlc.arg(page_offset)::integer;

-- name: ListDirectoryTagOptions :many
WITH assignments AS (
    SELECT cascade.level1_tag_id AS tag_id, 'PRIMARY'::text AS role, site.visibility
      FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id
      JOIN taxonomy.tag_cascades AS cascade ON cascade.id = b.tag_cascade_id
     WHERE site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.visibility IN ('VISIBLE', 'HIDDEN')
    UNION ALL
    SELECT cascade.level2_tag_id, 'SECONDARY'::text, site.visibility
      FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id
      JOIN taxonomy.tag_cascades AS cascade ON cascade.id = b.tag_cascade_id
     WHERE site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.visibility IN ('VISIBLE', 'HIDDEN')
    UNION ALL
    SELECT assignment.tag_id, assignment.role, site.visibility
      FROM blog.site_tags AS assignment
      JOIN site_registry.sites AS site ON site.id = assignment.site_id
     WHERE assignment.role IN ('TERTIARY', 'WARNING')
       AND site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.visibility IN ('VISIBLE', 'HIDDEN')
), counts AS (
    -- Each branch contains at most one assignment per (site, tag, role).
    SELECT tag_id, role,
           count(*) FILTER (WHERE visibility = 'VISIBLE')::bigint AS normal_count,
           count(*) FILTER (WHERE visibility = 'HIDDEN')::bigint AS abnormal_count
      FROM assignments GROUP BY tag_id, role
)
SELECT tag.id, tag.name, tag.name AS value, counts.role, counts.normal_count, counts.abnormal_count
  FROM counts JOIN taxonomy.tags AS tag ON tag.id = counts.tag_id
 ORDER BY counts.role, normal_count DESC, abnormal_count DESC, tag.name, tag.id;

-- name: GetDirectoryTaxonomyRevision :one
SELECT revision FROM runtime_cache.taxonomy_revision WHERE singleton;

-- name: ListDirectoryTechnologyOptions :many
SELECT component.name, component.normalized_name,
       count(DISTINCT assignment.site_id) FILTER (
           WHERE site.visibility = 'VISIBLE'
       )::bigint AS normal_count,
       count(DISTINCT assignment.site_id) FILTER (
           WHERE site.visibility = 'HIDDEN'
       )::bigint AS abnormal_count
  FROM blog.site_software_components AS assignment
  JOIN taxonomy.software_components AS component ON component.id = assignment.component_id
  JOIN site_registry.sites AS site ON site.id = assignment.site_id
 WHERE site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.visibility IN ('VISIBLE', 'HIDDEN') AND component.is_enabled
 GROUP BY component.id, component.name, component.normalized_name
 ORDER BY normal_count DESC, abnormal_count DESC, component.name, component.normalized_name;

-- name: UpdateSiteAddress :one
UPDATE site_registry.sites
   SET scheme = $2,
       normalized_host = $3,
       base_path = $4
 WHERE id = $1 AND revision = $5
RETURNING *;

-- name: ApplySiteSnapshot :one
UPDATE site_registry.sites
   SET scheme = $2,
       normalized_host = $3,
       base_path = $4,
       visibility = $5,
       visibility_reason = $6,
       revision = revision + 1,
       blog_status = CASE WHEN sqlc.arg(approve_blog)::boolean THEN 'BLOG' ELSE blog_status END,
       basic_annotated = basic_annotated OR sqlc.arg(approve_blog)::boolean
 WHERE id = $1 AND revision = $7
RETURNING *;

-- name: SetSiteVisibility :one
UPDATE site_registry.sites
   SET visibility = $2,
       visibility_reason = $3
 WHERE id = $1 AND revision = $4
RETURNING *;

-- name: UpsertSiteFeed :one
INSERT INTO blog.site_feeds (
    site_id,
    name,
    location_type,
    url_ref,
    external_url,
    url_key,
    format,
    is_enabled,
    is_default
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (site_id, url_key) DO UPDATE
   SET name = EXCLUDED.name,
       location_type = EXCLUDED.location_type,
       url_ref = EXCLUDED.url_ref,
       external_url = EXCLUDED.external_url,
       format = EXCLUDED.format,
       is_enabled = EXCLUDED.is_enabled,
       is_default = EXCLUDED.is_default
RETURNING *;

-- name: ListSiteFeeds :many
SELECT * FROM blog.site_feeds WHERE site_id = $1 ORDER BY is_default DESC, created_at, id;

-- name: ListPublicSiteFeeds :many
SELECT *
  FROM blog.site_feeds
 WHERE site_id = $1 AND is_enabled
 ORDER BY is_default DESC, created_at, id;

-- name: ListDefaultPublicSiteFeedsBySiteIDs :many
SELECT *
  FROM blog.site_feeds
 WHERE site_id = ANY(sqlc.arg(site_ids)::uuid[])
   AND is_enabled
   AND is_default
 ORDER BY site_id;

-- name: DeleteSiteFeed :exec
DELETE FROM blog.site_feeds WHERE id = $1 AND site_id = $2;

-- name: DeleteEnabledSiteFeeds :exec
DELETE FROM blog.site_feeds WHERE site_id = $1 AND is_enabled;

-- name: ClearSiteFeedDefaults :exec
UPDATE blog.site_feeds SET is_default = false WHERE site_id = $1 AND is_default;

-- name: UpsertSiteResource :one
INSERT INTO blog.site_resources (
    site_id,
    kind,
    location_type,
    url_ref,
    external_url,
    url_key
) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (site_id, kind) DO UPDATE
   SET location_type = EXCLUDED.location_type,
       url_ref = EXCLUDED.url_ref,
       external_url = EXCLUDED.external_url,
       url_key = EXCLUDED.url_key
RETURNING *;

-- name: ListSiteResources :many
SELECT * FROM blog.site_resources WHERE site_id = $1 ORDER BY kind;

-- name: ListPublicSitemapsBySiteIDs :many
SELECT *
  FROM blog.site_resources
 WHERE site_id = ANY(sqlc.arg(site_ids)::uuid[])
   AND kind = 'SITEMAP'
 ORDER BY site_id;

-- name: DeleteSiteResource :exec
DELETE FROM blog.site_resources WHERE site_id = $1 AND kind = $2;

-- name: DeleteSiteResources :exec
DELETE FROM blog.site_resources WHERE site_id = $1;

-- name: UpsertSiteIcon :one
INSERT INTO blog.site_icons (
    site_id,
    content,
    media_type,
    sha256,
    source_location_type,
    source_url_ref,
    source_external_url,
    fetched_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (site_id) DO UPDATE
   SET content = EXCLUDED.content,
       media_type = EXCLUDED.media_type,
       sha256 = EXCLUDED.sha256,
       source_location_type = EXCLUDED.source_location_type,
       source_url_ref = EXCLUDED.source_url_ref,
       source_external_url = EXCLUDED.source_external_url,
       fetched_at = EXCLUDED.fetched_at
RETURNING *;

-- name: GetSiteIcon :one
SELECT * FROM blog.site_icons WHERE site_id = $1;

-- name: GetSiteIconHash :one
SELECT sha256 FROM blog.site_icons WHERE site_id = $1;

-- name: CreateTag :one
INSERT INTO taxonomy.tags (name, description)
VALUES ($1, $2)
RETURNING *;

-- name: ListEnabledTags :many
SELECT * FROM taxonomy.tags
 WHERE is_enabled
 ORDER BY name, id;

-- name: GetTagByNormalizedName :one
SELECT * FROM taxonomy.tags WHERE normalized_name=lower(btrim($1));

-- name: AssignSiteTag :one
INSERT INTO blog.site_tags (
    site_id,
    tag_id,
    role,
    assignment_source,
    position,
    note
) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (site_id, tag_id) DO UPDATE
   SET role = EXCLUDED.role,
       assignment_source = EXCLUDED.assignment_source,
       position = EXCLUDED.position,
       note = EXCLUDED.note
RETURNING *;

-- name: ListSiteTags :many
SELECT assignment.*, tag.name, tag.description
  FROM blog.site_tags AS assignment
  JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
 WHERE assignment.site_id = $1
 ORDER BY assignment.role, assignment.position NULLS LAST, tag.name;

-- name: ListPublicSiteTags :many
WITH assignments AS (
	SELECT site.id AS site_id, cascade.level1_tag_id AS tag_id, 'PRIMARY'::text AS role, 'SYSTEM'::text AS assignment_source, NULL::smallint AS position, NULL::text AS note, site.joined_at AS created_at
	  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id JOIN taxonomy.tag_cascades AS cascade ON cascade.id = b.tag_cascade_id WHERE site.id = $1
	UNION ALL
	SELECT site.id, cascade.level2_tag_id, 'SECONDARY'::text, 'SYSTEM'::text, NULL::smallint, NULL::text, site.joined_at
	  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id JOIN taxonomy.tag_cascades AS cascade ON cascade.id = b.tag_cascade_id WHERE site.id = $1
	UNION ALL
	SELECT assignment.site_id, assignment.tag_id, assignment.role, assignment.assignment_source, assignment.position, assignment.note, assignment.created_at
	  FROM blog.site_tags AS assignment WHERE assignment.site_id = $1 AND assignment.role IN ('TERTIARY', 'WARNING')
)
SELECT assignment.*, tag.name, tag.description
	FROM assignments AS assignment
	JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
 ORDER BY assignment.role, assignment.position NULLS LAST, tag.name;

-- name: ListPublicSiteTagsBySiteIDs :many
WITH assignments AS (
	SELECT site.id AS site_id, cascade.level1_tag_id AS tag_id, 'PRIMARY'::text AS role, 'SYSTEM'::text AS assignment_source, NULL::smallint AS position, NULL::text AS note, site.joined_at AS created_at
	  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id JOIN taxonomy.tag_cascades AS cascade ON cascade.id = b.tag_cascade_id WHERE site.id = ANY(sqlc.arg(site_ids)::uuid[])
	UNION ALL
	SELECT site.id, cascade.level2_tag_id, 'SECONDARY'::text, 'SYSTEM'::text, NULL::smallint, NULL::text, site.joined_at
	  FROM site_registry.sites AS site JOIN blog.blogs AS b ON b.id = site.id JOIN taxonomy.tag_cascades AS cascade ON cascade.id = b.tag_cascade_id WHERE site.id = ANY(sqlc.arg(site_ids)::uuid[])
	UNION ALL
	SELECT assignment.site_id, assignment.tag_id, assignment.role, assignment.assignment_source, assignment.position, assignment.note, assignment.created_at
	  FROM blog.site_tags AS assignment WHERE assignment.site_id = ANY(sqlc.arg(site_ids)::uuid[]) AND assignment.role IN ('TERTIARY', 'WARNING')
)
SELECT assignment.*, tag.name, tag.description
	FROM assignments AS assignment
	JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
 ORDER BY assignment.site_id, assignment.role, assignment.position NULLS LAST, tag.name;

-- name: UnassignSiteTag :exec
DELETE FROM blog.site_tags WHERE site_id = $1 AND tag_id = $2;

-- name: UnassignAllSiteTags :exec
DELETE FROM blog.site_tags WHERE site_id = $1;

-- name: UnassignSiteTertiaryTags :exec
DELETE FROM blog.site_tags WHERE site_id = $1 AND role = 'TERTIARY';

-- name: CreateSoftwareComponent :one
INSERT INTO taxonomy.software_components (
    name,
    normalized_name,
    description,
    homepage_url,
    repository_url,
    is_open_source
) VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: ListEnabledSoftwareComponents :many
SELECT * FROM taxonomy.software_components WHERE is_enabled ORDER BY name, id;

-- name: GetSoftwareComponentByID :one
SELECT * FROM taxonomy.software_components WHERE id = $1;

-- name: GetSoftwareComponentByNormalizedName :one
SELECT * FROM taxonomy.software_components WHERE normalized_name = $1;

-- name: AddSoftwareComponentDependency :one
INSERT INTO taxonomy.software_component_dependencies (
    component_id,
    dependency_component_id,
    role
) VALUES ($1, $2, $3)
RETURNING *;

-- name: ListSoftwareComponentDependencies :many
SELECT dependency_relation.*, dependency.name, dependency.normalized_name,
       dependency.description, dependency.homepage_url, dependency.repository_url,
       dependency.is_open_source, dependency.is_enabled
  FROM taxonomy.software_component_dependencies AS dependency_relation
  JOIN taxonomy.software_components AS dependency
    ON dependency.id = dependency_relation.dependency_component_id
 WHERE dependency_relation.component_id = $1
 ORDER BY dependency_relation.role, dependency.name, dependency.id;

-- name: ListEnabledSoftwareComponentDependencies :many
SELECT dependency_relation.component_id,
       dependency_relation.dependency_component_id,
       dependency_relation.role
  FROM taxonomy.software_component_dependencies AS dependency_relation
  JOIN taxonomy.software_components AS component
    ON component.id = dependency_relation.component_id
  JOIN taxonomy.software_components AS dependency
    ON dependency.id = dependency_relation.dependency_component_id
 WHERE component.is_enabled AND dependency.is_enabled
 ORDER BY dependency_relation.component_id, dependency_relation.role,
          dependency.name, dependency_relation.dependency_component_id;

-- name: RemoveSoftwareComponentDependency :exec
DELETE FROM taxonomy.software_component_dependencies
 WHERE component_id = $1 AND dependency_component_id = $2 AND role = $3;

-- name: AssignSiteSoftwareComponent :one
INSERT INTO blog.site_software_components (
    site_id,
    component_id,
    role,
    evidence_source,
    confidence,
    identified_by
) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (site_id, component_id, role) DO UPDATE
   SET evidence_source = EXCLUDED.evidence_source,
       confidence = EXCLUDED.confidence,
       identified_by = EXCLUDED.identified_by,
       last_confirmed_at = clock_timestamp()
RETURNING *;

-- name: ListSiteSoftwareComponents :many
SELECT assignment.*, component.name, component.normalized_name,
       component.homepage_url, component.repository_url, component.is_open_source
  FROM blog.site_software_components AS assignment
  JOIN taxonomy.software_components AS component ON component.id = assignment.component_id
 WHERE assignment.site_id = $1
 ORDER BY assignment.role, component.name;

-- name: ListPublicSiteSoftwareComponents :many
SELECT assignment.*, component.name, component.normalized_name,
       component.homepage_url, component.repository_url, component.is_open_source
  FROM blog.site_software_components AS assignment
  JOIN taxonomy.software_components AS component ON component.id = assignment.component_id
 WHERE assignment.site_id = $1 AND component.is_enabled
 ORDER BY assignment.role, component.name;

-- name: UnassignSiteSoftwareComponent :exec
DELETE FROM blog.site_software_components
 WHERE site_id = $1 AND component_id = $2 AND role = $3;

-- name: UnassignAllSiteSoftwareComponents :exec
DELETE FROM blog.site_software_components WHERE site_id = $1;

-- name: UpsertSiteSource :one
INSERT INTO site_registry.site_sources (source_key, name, base_url, is_enabled)
VALUES ($1, $2, $3, $4)
ON CONFLICT (source_key) DO UPDATE
   SET name = EXCLUDED.name,
       base_url = EXCLUDED.base_url,
       is_enabled = EXCLUDED.is_enabled
RETURNING *;

-- name: AddSiteOrigin :one
INSERT INTO site_registry.site_origins (
    site_id,
    source_id,
    external_reference,
    first_discovered_at,
    metadata
) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (site_id, source_id) DO UPDATE
   SET external_reference = COALESCE(EXCLUDED.external_reference, site_registry.site_origins.external_reference),
       first_discovered_at = LEAST(EXCLUDED.first_discovered_at, site_registry.site_origins.first_discovered_at),
       metadata = site_registry.site_origins.metadata || EXCLUDED.metadata
RETURNING *;

-- name: ListSiteOrigins :many
SELECT origin.*, source.source_key, source.name, source.base_url
  FROM site_registry.site_origins AS origin
  JOIN site_registry.site_sources AS source ON source.id = origin.source_id
 WHERE origin.site_id = $1
 ORDER BY origin.first_discovered_at, source.source_key;

-- name: GetSiteSourceByKey :one
SELECT * FROM site_registry.site_sources WHERE source_key = $1;

-- name: SearchSitesForSubmission :many
SELECT s.scheme, s.normalized_host, s.base_path, s.blog_status, s.short_id, s.visibility, b.name,
       EXISTS(SELECT FROM site_relations.site_ownerships WHERE site_id=s.id)::boolean AS owned,
       (s.visibility='REMOVED' AND directory.former_site_owner(s.id) IS NOT NULL)::boolean AS former
  FROM site_registry.sites AS s JOIN blog.blogs AS b ON b.id = s.id
 WHERE blog_status = 'BLOG' AND NOT directory.is_redirected(s.id)
   AND (name ILIKE '%' || sqlc.arg(query)::text || '%'
     OR normalized_host ILIKE '%' || sqlc.arg(query)::text || '%'
     OR short_id = sqlc.arg(query)::text)
 ORDER BY visibility, b.name, s.id
 LIMIT 12;
