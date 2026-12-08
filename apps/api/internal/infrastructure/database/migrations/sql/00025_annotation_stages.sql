-- +goose Up

SELECT directory.backup_check_schema();

ALTER TABLE directory.sites
    ADD COLUMN url_invalid boolean NOT NULL DEFAULT false, -- Manual invalid-address annotation, independent of monitoring.
    ADD COLUMN basic_annotated boolean NOT NULL DEFAULT false, -- Whether basic information has been confirmed while classified as a blog.
    ADD COLUMN friends_annotated boolean NOT NULL DEFAULT false, -- Whether friend links have been reviewed for this blog or hybrid site.
    ADD COLUMN non_blog_reference jsonb, -- One pre-exclusion annotation snapshot for manual review; it never restores graph edges automatically.
    ADD CONSTRAINT sites_basic_annotation_check CHECK (NOT basic_annotated OR blog_status = 'BLOG'),
    ADD CONSTRAINT sites_friends_annotation_check CHECK (NOT friends_annotated OR blog_status IN ('BLOG', 'HYBRID')),
    ADD CONSTRAINT sites_non_blog_reference_check CHECK (
        non_blog_reference IS NULL OR (
            (jsonb_typeof(non_blog_reference) = 'object'
             AND jsonb_typeof(non_blog_reference->'captured_at') = 'string'
             AND jsonb_typeof(non_blog_reference->'site') = 'object'
             AND jsonb_typeof(non_blog_reference->'outgoing') = 'array'
             AND jsonb_typeof(non_blog_reference->'incoming') = 'array'
             AND jsonb_typeof(non_blog_reference->'friends_reviewed') = 'boolean') IS TRUE
        )
    );

COMMENT ON COLUMN directory.sites.url_invalid IS 'Manual invalid-address annotation, independent of monitoring.';
COMMENT ON COLUMN directory.sites.basic_annotated IS 'Whether basic information has been confirmed while classified as a blog.';
COMMENT ON COLUMN directory.sites.friends_annotated IS 'Whether friend links have been reviewed for this blog or hybrid site.';
COMMENT ON COLUMN directory.sites.non_blog_reference IS 'One pre-exclusion annotation snapshot for manual review; it never restores graph edges automatically.';

-- +goose StatementBegin
CREATE FUNCTION directory.lock_friend_graph_write() RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
BEGIN
    PERFORM FROM runtime_cache.public_graph_revision WHERE singleton FOR UPDATE;
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.lock_friend_graph_write() IS 'Serializes graph checks and writes before acquiring per-host graph locks.';
REVOKE ALL ON FUNCTION directory.lock_friend_graph_write() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.lock_friend_graph_write() TO api_runtime;

-- +goose StatementBegin
CREATE FUNCTION directory.annotation_stage_complete(
    p_mode text, p_status text, p_url_invalid boolean, p_basic boolean, p_friends boolean
) RETURNS boolean LANGUAGE sql IMMUTABLE
AS $$
    SELECT CASE p_mode
        WHEN 'quick' THEN p_status <> 'UNREVIEWED' OR p_url_invalid
        WHEN 'basic' THEN CASE WHEN p_status = 'BLOG' THEN p_basic END
        WHEN 'friends' THEN CASE WHEN p_status IN ('BLOG', 'HYBRID') THEN p_friends END
    END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.annotation_stage_complete(text, text, boolean, boolean, boolean) IS 'Returns annotation completion for an eligible stage, or null for an ineligible site.';
REVOKE ALL ON FUNCTION directory.annotation_stage_complete(text, text, boolean, boolean, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.annotation_stage_complete(text, text, boolean, boolean, boolean) TO api_runtime;

-- +goose StatementBegin
CREATE FUNCTION directory.annotation_outgoing_links(p_site_id uuid)
RETURNS TABLE(target_host text, target_url text, link_status text, updated_at_ms bigint, target_site jsonb)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
    SELECT link.target_host, link.target_url, link.link_status, link.updated_at_ms,
           CASE WHEN target.id IS NOT NULL THEN jsonb_build_object(
               'short_id', target.short_id, 'name', target.name, 'summary', target.summary,
               'url', directory.canonical_site_url(target.scheme, target.normalized_host, target.base_path),
               'blog_status', target.blog_status
           ) END
      FROM directory.list_recorded_friend_links(p_site_id) AS link
      LEFT JOIN directory.sites AS target ON target.id = link.target_site_id
     ORDER BY link.target_host;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION directory.annotation_incoming_links(p_host text)
RETURNS TABLE(source_short_id text, source_name text, source_summary text, source_blog_status text, source_url text, link_status text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
    SELECT source.short_id, source.name, source.summary, source.blog_status,
           directory.canonical_site_url(source.scheme, source.normalized_host, source.base_path), link.link_status
      FROM directory.list_recorded_incoming_links(p_host) AS link
      JOIN directory.sites AS source ON source.id = link.source_site_id
     ORDER BY source.normalized_host, source.id;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.annotation_outgoing_links(uuid) IS 'Projects recorded outgoing edges with a registered target profile when available.';
COMMENT ON FUNCTION directory.annotation_incoming_links(text) IS 'Projects recorded incoming edges with their registered source profiles.';
REVOKE ALL ON FUNCTION directory.annotation_outgoing_links(uuid), directory.annotation_incoming_links(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.annotation_outgoing_links(uuid), directory.annotation_incoming_links(text) TO api_runtime;

-- +goose StatementBegin
CREATE FUNCTION directory.merge_annotation_reference_links(p_previous jsonb, p_current jsonb, p_direction text)
RETURNS jsonb LANGUAGE sql IMMUTABLE SET search_path TO 'pg_catalog'
AS $$
    WITH current_links AS (
        SELECT link FROM jsonb_array_elements(p_current) AS link
    ), retained_links AS (
        SELECT link FROM current_links
        UNION ALL
        SELECT previous.link FROM jsonb_array_elements(p_previous) AS previous(link)
         WHERE NOT EXISTS (
             SELECT FROM current_links AS current
              WHERE CASE p_direction
                  WHEN 'OUTGOING' THEN current.link->>'target_host' = previous.link->>'target_host'
                    OR current.link->'target_site'->>'short_id' = previous.link->'target_site'->>'short_id'
                  WHEN 'INCOMING' THEN current.link->>'source_short_id' = previous.link->>'source_short_id'
              END
         )
    )
    SELECT COALESCE(jsonb_agg(link - 'updated_at_ms' ORDER BY
        CASE p_direction WHEN 'OUTGOING' THEN link->>'target_host' WHEN 'INCOMING' THEN link->>'source_short_id' END
    ), '[]'::jsonb) FROM retained_links;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION directory.capture_non_blog_reference(p_site directory.sites) RETURNS jsonb
LANGUAGE sql STABLE SET search_path TO 'pg_catalog'
AS $$
    SELECT jsonb_build_object(
        'captured_at', statement_timestamp(),
        'friends_reviewed', false,
        'site', jsonb_build_object(
            'name', p_site.name, 'summary', p_site.summary, 'blog_status', p_site.blog_status,
            'url', directory.canonical_site_url(p_site.scheme, p_site.normalized_host, p_site.base_path),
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

COMMENT ON FUNCTION directory.merge_annotation_reference_links(jsonb, jsonb, text) IS 'Keeps unresolved references alongside current edges, preferring the current edge for the same endpoint.';
COMMENT ON FUNCTION directory.capture_non_blog_reference(directory.sites) IS 'Captures profile, annotations and both directions of friend links before exclusion.';
REVOKE ALL ON FUNCTION directory.merge_annotation_reference_links(jsonb, jsonb, text), directory.capture_non_blog_reference(directory.sites) FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION directory.purge_site_friend_edges(p_site_id uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog', 'ag_catalog', 'directory'
AS $$
BEGIN
    EXECUTE format(
        $query$
        SELECT * FROM ag_catalog.cypher('directory_graph', $cypher$
            MATCH (source:SiteRef {site_id: %s})-[edge:FRIEND_LINK]->(:SiteRef)
            DELETE edge
        $cypher$) AS (ignored ag_catalog.agtype)
        $query$, to_json(p_site_id::text)::text
    );
    EXECUTE format(
        $query$
        SELECT * FROM ag_catalog.cypher('directory_graph', $cypher$
            MATCH (:SiteRef)-[edge:FRIEND_LINK]->(target:SiteRef {site_id: %s})
            DELETE edge
        $cypher$) AS (ignored ag_catalog.agtype)
        $query$, to_json(p_site_id::text)::text
    );
    -- The calling site update already invalidates the public graph revision in the same transaction.
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.purge_site_friend_edges(uuid) IS 'Deletes both directions and all states of friend edges without deleting the site vertex.';
REVOKE ALL ON FUNCTION directory.purge_site_friend_edges(uuid) FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION directory.reconcile_site_annotation() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
BEGIN
    IF NEW.blog_status <> 'BLOG' THEN
        NEW.basic_annotated := false;
    END IF;
    IF NEW.blog_status NOT IN ('BLOG', 'HYBRID') THEN
        NEW.friends_annotated := false;
    END IF;
    IF NEW.blog_status = 'NON_BLOG' AND OLD.blog_status <> 'NON_BLOG' THEN
        PERFORM directory.lock_friend_graph_write();
        NEW.non_blog_reference := directory.capture_non_blog_reference(OLD);
        PERFORM directory.purge_site_friend_edges(OLD.id);
    ELSIF NEW.friends_annotated AND NEW.non_blog_reference IS NOT NULL THEN
        NEW.non_blog_reference := jsonb_set(NEW.non_blog_reference, '{friends_reviewed}', 'true'::jsonb);
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER sites_reconcile_annotation
BEFORE UPDATE OF blog_status, friends_annotated ON directory.sites
FOR EACH ROW EXECUTE FUNCTION directory.reconcile_site_annotation();
COMMENT ON FUNCTION directory.reconcile_site_annotation() IS 'Resets ineligible stages and archives and removes all links on a transition to non-blog.';
COMMENT ON TRIGGER sites_reconcile_annotation ON directory.sites IS 'Keeps annotation stages and graph exclusions consistent with the new blog classification.';
REVOKE ALL ON FUNCTION directory.reconcile_site_annotation() FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION directory.backfill_annotation_stages() RETURNS void
LANGUAGE plpgsql SET search_path TO 'pg_catalog'
AS $$
BEGIN
    ALTER TABLE directory.sites DISABLE TRIGGER sites_touch_site;
    UPDATE directory.sites AS site SET basic_annotated = true
     WHERE site.blog_status = 'BLOG' AND NOT site.basic_annotated
       AND EXISTS (
           SELECT FROM directory.site_audits AS audit
            WHERE audit.site_id = site.id AND audit.status = 'APPROVED' AND audit.action IN ('CREATE', 'UPDATE')
       );
    ALTER TABLE directory.sites ENABLE TRIGGER sites_touch_site;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION directory.archive_and_purge_legacy_non_blogs() RETURNS void
LANGUAGE plpgsql SET search_path TO 'pg_catalog'
AS $$
BEGIN
    PERFORM directory.lock_friend_graph_write();
    ALTER TABLE directory.sites DISABLE TRIGGER sites_touch_site;
    UPDATE directory.sites AS site
       SET non_blog_reference = directory.capture_non_blog_reference(site)
     WHERE site.blog_status = 'NON_BLOG' AND site.non_blog_reference IS NULL;
    ALTER TABLE directory.sites ENABLE TRIGGER sites_touch_site;

    PERFORM directory.purge_site_friend_edges(site.id)
      FROM directory.sites AS site WHERE site.blog_status = 'NON_BLOG';
    UPDATE runtime_cache.public_graph_revision SET revision = revision + 1 WHERE singleton;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION directory.check_non_blog_graph() RETURNS void
LANGUAGE plpgsql SET search_path TO 'pg_catalog'
AS $$
BEGIN
    IF EXISTS (
        SELECT FROM directory.sites AS site
         WHERE site.blog_status = 'NON_BLOG'
           AND (EXISTS (SELECT FROM directory.list_recorded_friend_links(site.id))
                OR EXISTS (SELECT FROM directory.list_recorded_incoming_links(site.normalized_host)))
    ) THEN
        RAISE EXCEPTION 'non-blog site has friend edges' USING ERRCODE = '23514';
    END IF;
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.backfill_annotation_stages() IS 'Confirms basic information for legacy approved blogs without changing content revisions.';
COMMENT ON FUNCTION directory.archive_and_purge_legacy_non_blogs() IS 'Captures all legacy exclusions before purging edges so shared excluded endpoints are captured in both snapshots.';
COMMENT ON FUNCTION directory.check_non_blog_graph() IS 'Rejects any restored graph that contains a live or inactive edge to or from a non-blog.';
REVOKE ALL ON FUNCTION directory.backfill_annotation_stages(), directory.archive_and_purge_legacy_non_blogs(), directory.check_non_blog_graph() FROM PUBLIC;

ALTER FUNCTION directory.merge_friend_link_graph(uuid, text, text, text, bigint, bigint) RENAME TO merge_friend_link_graph_unchecked;
REVOKE ALL ON FUNCTION directory.merge_friend_link_graph_unchecked(uuid, text, text, text, bigint, bigint) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.merge_friend_link_graph(p_source_site_id uuid, p_target_host text, p_target_url text, p_status text, p_created_at_ms bigint, p_updated_at_ms bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
BEGIN
    PERFORM directory.lock_friend_graph_write();
    IF EXISTS (
        SELECT FROM directory.sites WHERE blog_status = 'NON_BLOG'
          AND (id = p_source_site_id OR normalized_host = p_target_host)
    ) THEN
        RAISE EXCEPTION 'non-blog friend link endpoint' USING ERRCODE = '23514', CONSTRAINT = 'friend_endpoint_excluded';
    END IF;
    PERFORM directory.merge_friend_link_graph_unchecked(p_source_site_id, p_target_host, p_target_url, p_status, p_created_at_ms, p_updated_at_ms);
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.merge_friend_link_graph(uuid, text, text, text, bigint, bigint) IS 'Merges a FRIEND_LINK only while both endpoints are eligible for recorded relationships.';
REVOKE ALL ON FUNCTION directory.merge_friend_link_graph(uuid, text, text, text, bigint, bigint) FROM PUBLIC;

ALTER FUNCTION directory.upsert_friend_link(uuid, text, text, text) RENAME TO upsert_friend_link_unchecked;
REVOKE ALL ON FUNCTION directory.upsert_friend_link_unchecked(uuid, text, text, text) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.upsert_friend_link(p_source_site_id uuid, p_target_url text, p_target_host text, p_status text DEFAULT 'ACTIVE') RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
BEGIN
    PERFORM directory.lock_friend_graph_write();
    PERFORM directory.upsert_friend_link_unchecked(p_source_site_id, p_target_url, p_target_host, p_status);
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.upsert_friend_link(uuid, text, text, text) IS 'Serializes graph updates before mutating site references or relationships.';
REVOKE ALL ON FUNCTION directory.upsert_friend_link(uuid, text, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.upsert_friend_link(uuid, text, text, text) TO api_runtime;

ALTER FUNCTION directory.upsert_registered_friend_link(uuid, text, text, text) RENAME TO upsert_registered_friend_link_unchecked;
REVOKE ALL ON FUNCTION directory.upsert_registered_friend_link_unchecked(uuid, text, text, text) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.upsert_registered_friend_link(p_source_site_id uuid, p_target_url text, p_target_host text, p_status text DEFAULT 'ACTIVE') RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
BEGIN
    PERFORM directory.lock_friend_graph_write();
    PERFORM directory.upsert_registered_friend_link_unchecked(p_source_site_id, p_target_url, p_target_host, p_status);
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.upsert_registered_friend_link(uuid, text, text, text) IS 'Serializes graph updates before mutating site references or relationships.';
REVOKE ALL ON FUNCTION directory.upsert_registered_friend_link(uuid, text, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.upsert_registered_friend_link(uuid, text, text, text) TO api_runtime;

ALTER FUNCTION directory.remove_owner_friend_link(uuid, text) RENAME TO remove_owner_friend_link_unchecked;
REVOKE ALL ON FUNCTION directory.remove_owner_friend_link_unchecked(uuid, text) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.remove_owner_friend_link(p_source_site_id uuid, p_target_host text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
BEGIN
    PERFORM FROM directory.sites WHERE id = p_source_site_id FOR UPDATE;
    PERFORM directory.lock_friend_graph_write();
    RETURN directory.remove_owner_friend_link_unchecked(p_source_site_id, p_target_host);
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.remove_owner_friend_link(uuid, text) IS 'Serializes graph updates before mutating site references or relationships.';
REVOKE ALL ON FUNCTION directory.remove_owner_friend_link(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.remove_owner_friend_link(uuid, text) TO api_runtime;

ALTER FUNCTION directory.upsert_site_ref(uuid, text) RENAME TO upsert_site_ref_unchecked;
REVOKE ALL ON FUNCTION directory.upsert_site_ref_unchecked(uuid, text) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.upsert_site_ref(p_site_id uuid, p_normalized_host text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
BEGIN
    PERFORM directory.lock_friend_graph_write();
    PERFORM directory.upsert_site_ref_unchecked(p_site_id, p_normalized_host);
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.upsert_site_ref(uuid, text) IS 'Serializes graph updates before mutating site references or relationships.';
REVOKE ALL ON FUNCTION directory.upsert_site_ref(uuid, text) FROM PUBLIC;

ALTER FUNCTION directory.move_site_ref(uuid, text, text, text, text) RENAME TO move_site_ref_unchecked;
REVOKE ALL ON FUNCTION directory.move_site_ref_unchecked(uuid, text, text, text, text) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.move_site_ref(p_site_id uuid, p_old_host text, p_new_host text, p_new_scheme text, p_new_base_path text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
BEGIN
    PERFORM directory.lock_friend_graph_write();
    PERFORM directory.move_site_ref_unchecked(p_site_id, p_old_host, p_new_host, p_new_scheme, p_new_base_path);
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.move_site_ref(uuid, text, text, text, text) IS 'Serializes graph updates before mutating site references or relationships.';
REVOKE ALL ON FUNCTION directory.move_site_ref(uuid, text, text, text, text) FROM PUBLIC;

SELECT directory.backfill_annotation_stages();
SELECT directory.archive_and_purge_legacy_non_blogs();

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade annotation stages; restore the previous database backup.'; END $$;
-- +goose StatementEnd
