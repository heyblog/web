-- +goose Up

SELECT directory.backup_check_schema();

ALTER TABLE directory.sites
    ADD COLUMN is_ai_operated boolean NOT NULL DEFAULT false; -- Whether the entire site is operated autonomously by AI or a bot.

COMMENT ON COLUMN directory.sites.is_ai_operated IS 'Whether the entire site is operated autonomously by AI or a bot.';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.capture_non_blog_reference(p_site directory.sites) RETURNS jsonb
LANGUAGE sql STABLE SET search_path TO 'pg_catalog'
AS $$
    SELECT jsonb_build_object(
        'captured_at', statement_timestamp(),
        'friends_reviewed', false,
        'site', jsonb_build_object(
            'name', p_site.name, 'summary', p_site.summary, 'blog_status', p_site.blog_status,
            'url', directory.canonical_site_url(p_site.scheme, p_site.normalized_host, p_site.base_path),
            'is_ai_operated', p_site.is_ai_operated,
            'url_invalid', p_site.url_invalid, 'visibility', p_site.visibility,
            'tag_cascade_id', COALESCE(p_site.tag_cascade_id::text, ''),
            'tags', COALESCE((
                SELECT jsonb_agg(jsonb_build_object(
                    'id', tag.id, 'name', tag.name, 'description', tag.description, 'role', assignment.role,
                    'level', assignment.level, 'parent_id', COALESCE(assignment.parent_id::text, '')
                ) ORDER BY assignment.level, assignment.role, assignment.position, tag.id)
                  FROM (
                    SELECT level1_tag_id AS tag_id, 'PRIMARY' AS role, 1 AS level, 0 AS position, NULL::uuid AS parent_id
                      FROM directory.tag_cascades WHERE id = p_site.tag_cascade_id
                    UNION ALL
                    SELECT level2_tag_id, 'SECONDARY', 2, 0, level1_tag_id
                      FROM directory.tag_cascades WHERE id = p_site.tag_cascade_id
                    UNION ALL
                    SELECT tag_id, role, 3, position, NULL::uuid
                      FROM directory.site_tags WHERE site_id = p_site.id
                  ) AS assignment
                  JOIN directory.tags AS tag ON tag.id = assignment.tag_id
            ), '[]'::jsonb),
            'components', COALESCE((
                SELECT jsonb_agg(jsonb_build_object('id', component.id, 'name', component.name, 'role', assignment.role)
                                 ORDER BY assignment.role, component.id)
                  FROM directory.site_software_components AS assignment
                  JOIN directory.software_components AS component ON component.id = assignment.component_id
                 WHERE assignment.site_id = p_site.id
            ), '[]'::jsonb),
            'feeds', COALESCE((
                SELECT jsonb_agg(jsonb_build_object(
                    'id', feed.id, 'name', feed.name, 'format', feed.format, 'is_enabled', feed.is_enabled,
                    'is_default', feed.is_default, 'url', COALESCE(feed.external_url, p_site.scheme || '://' || p_site.normalized_host || feed.url_ref)
                ) ORDER BY feed.id)
                  FROM directory.site_feeds AS feed WHERE feed.site_id = p_site.id
            ), '[]'::jsonb),
            'resources', COALESCE((
                SELECT jsonb_agg(jsonb_build_object(
                    'kind', resource.kind, 'url', COALESCE(resource.external_url, p_site.scheme || '://' || p_site.normalized_host || resource.url_ref)
                ) ORDER BY resource.kind)
                  FROM directory.site_resources AS resource WHERE resource.site_id = p_site.id
            ), '[]'::jsonb)
        ),
        'outgoing', directory.merge_annotation_reference_links(
            CASE WHEN p_site.non_blog_reference->>'friends_reviewed' = 'false' THEN p_site.non_blog_reference->'outgoing' END,
            (SELECT jsonb_agg(to_jsonb(link)) FROM directory.annotation_outgoing_links(p_site.id) AS link), 'OUTGOING'
        ),
        'incoming', directory.merge_annotation_reference_links(
            CASE WHEN p_site.non_blog_reference->>'friends_reviewed' = 'false' THEN p_site.non_blog_reference->'incoming' END,
            (SELECT jsonb_agg(to_jsonb(link)) FROM directory.annotation_incoming_links(p_site.normalized_host) AS link), 'INCOMING'
        )
    );
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade site AI annotations; restore the previous database backup.'; END $$;
-- +goose StatementEnd
