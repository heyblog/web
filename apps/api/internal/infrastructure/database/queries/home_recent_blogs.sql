-- name: ListHomeRecentBlogs :many
SELECT s.short_id, s.normalized_host, b.name, a.reviewed_at
  FROM site_review.site_audits a
  JOIN site_registry.sites s ON s.id = a.site_id
  JOIN blog.blogs b ON b.id = s.id
 WHERE s.visibility = 'VISIBLE' AND s.blog_status = 'BLOG'
   AND b.name ~ '[^[:space:]]' AND NOT directory.is_redirected(s.id)
   AND a.status = 'APPROVED' AND a.action = 'CREATE'
   AND NOT EXISTS (
       SELECT FROM site_review.site_audits newer
        WHERE newer.site_id = a.site_id AND newer.status = 'APPROVED' AND newer.action = 'CREATE'
          AND (newer.reviewed_at, newer.id) > (a.reviewed_at, a.id)
   )
 ORDER BY a.reviewed_at DESC, a.id DESC
 LIMIT sqlc.arg(list_limit);
