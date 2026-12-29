-- name: RecordSiteMetricEvents :exec
WITH accepted AS (
    INSERT INTO site_registry.site_metric_events (event_id, site_id, kind)
    SELECT event.event_id, site.id, sqlc.arg(kind)::text
      FROM (SELECT unnest(sqlc.arg(event_ids)::uuid[]) AS event_id,
                   unnest(sqlc.arg(short_ids)::text[]) AS short_id) AS event
      JOIN site_registry.sites AS site ON site.short_id = event.short_id AND site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id)
     WHERE site.visibility IN ('VISIBLE', 'HIDDEN')
     ORDER BY site.id, event.event_id
    ON CONFLICT DO NOTHING
    RETURNING site_id, kind
)
INSERT INTO site_registry.site_metrics (site_id, click_count, impression_count)
SELECT site_id, count(*) FILTER (WHERE kind = 'CLICK'), count(*) FILTER (WHERE kind = 'IMPRESSION')
  FROM accepted GROUP BY site_id ORDER BY site_id
ON CONFLICT (site_id) DO UPDATE SET
    click_count = site_registry.site_metrics.click_count + EXCLUDED.click_count,
    impression_count = site_registry.site_metrics.impression_count + EXCLUDED.impression_count;

-- name: IncrementSiteDisplayMetrics :exec
INSERT INTO site_registry.site_metrics (site_id, query_count, response_count)
SELECT site.id, sqlc.arg(query_increment)::bigint, sqlc.arg(response_increment)::bigint
  FROM site_registry.sites AS site
 WHERE site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.short_id = ANY(sqlc.arg(short_ids)::text[])
 ORDER BY site.id
ON CONFLICT (site_id) DO UPDATE SET
    query_count = site_registry.site_metrics.query_count + EXCLUDED.query_count,
    response_count = site_registry.site_metrics.response_count + EXCLUDED.response_count;

-- name: GetSiteMetrics :many
SELECT site.short_id,
       coalesce(metric.click_count, 0)::bigint AS click_count,
       coalesce(metric.impression_count, 0)::bigint AS impression_count,
       coalesce(metric.response_count, 0)::bigint AS response_count,
       coalesce(metric.query_count, 0)::bigint AS query_count
  FROM site_registry.sites AS site
  LEFT JOIN site_registry.site_metrics AS metric ON metric.site_id = site.id
 WHERE site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.short_id = ANY(sqlc.arg(short_ids)::text[]);

-- name: GetSiteOutboundTarget :one
SELECT scheme, normalized_host, base_path FROM site_registry.sites
 WHERE short_id = $1 AND blog_status = 'BLOG' AND NOT directory.is_redirected(id) AND visibility IN ('VISIBLE', 'HIDDEN');

-- name: RecordSiteResponseMetrics :many
WITH recorded AS (
    INSERT INTO site_registry.site_metrics (site_id, response_count)
    SELECT site.id, 1 FROM site_registry.sites AS site
     WHERE site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id) AND site.short_id = ANY(sqlc.arg(short_ids)::text[])
     ORDER BY site.id
    ON CONFLICT (site_id) DO UPDATE SET
        response_count = site_registry.site_metrics.response_count + 1
    RETURNING site_id, click_count, impression_count, response_count, query_count
)
SELECT site.short_id, recorded.click_count, recorded.impression_count,
       recorded.response_count, recorded.query_count
  FROM recorded JOIN site_registry.sites AS site ON site.id = recorded.site_id;

-- name: IncrementGraphMetrics :exec
INSERT INTO site_registry.site_metrics (site_id, query_count, response_count)
SELECT site.id, event.increment, event.increment
  FROM (SELECT unnest(sqlc.arg(short_ids)::text[]) AS short_id,
               unnest(sqlc.arg(increments)::bigint[]) AS increment) AS event
  JOIN site_registry.sites AS site ON site.short_id = event.short_id AND site.blog_status = 'BLOG' AND NOT directory.is_redirected(site.id)
 ORDER BY site.id
ON CONFLICT (site_id) DO UPDATE SET
    query_count = site_registry.site_metrics.query_count + EXCLUDED.query_count,
    response_count = site_registry.site_metrics.response_count + EXCLUDED.response_count;
