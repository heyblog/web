-- +goose Up
SET LOCAL check_function_bodies = false;
SELECT directory.backup_check_schema();

-- Freeze the complete source contract before changing physical ownership.
-- +goose StatementBegin
DO $freeze$
DECLARE inventory text;
BEGIN
 SELECT string_agg(format('(%L::text,%L::text,%L::text)',dataset,column_name,type_name),',' ORDER BY dataset,column_name)
 INTO inventory FROM directory.backup_columns();
 EXECUTE 'CREATE FUNCTION directory.backup_schema14_columns() RETURNS TABLE(dataset text,column_name text,type_name text)
 LANGUAGE sql IMMUTABLE SET search_path TO pg_catalog AS ' || quote_literal('VALUES '||inventory);
END $freeze$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.backup_schema14_columns() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_schema14_columns() TO api_runtime;
COMMENT ON FUNCTION directory.backup_schema14_columns() IS 'Frozen inventory of the combined site model before URL and blog separation.';

CREATE SCHEMA taxonomy;
GRANT USAGE ON SCHEMA taxonomy TO api_runtime;
CREATE SCHEMA site_registry;
GRANT USAGE ON SCHEMA site_registry TO api_runtime;
CREATE SCHEMA blog;
GRANT USAGE ON SCHEMA blog TO api_runtime;
CREATE SCHEMA site_review;
GRANT USAGE ON SCHEMA site_review TO api_runtime;
CREATE SCHEMA site_relations;
GRANT USAGE ON SCHEMA site_relations TO api_runtime;
CREATE SCHEMA monitoring;
GRANT USAGE ON SCHEMA monitoring TO api_runtime;

CREATE TABLE blog.blogs (
    id uuid PRIMARY KEY REFERENCES directory.sites(id) ON DELETE RESTRICT, -- Stable parent URL identifier shared by the blog.
    name text NOT NULL CHECK (btrim(name) <> ''), -- Public blog name.
    summary text NOT NULL DEFAULT '', -- Public blog description.
    tag_cascade_id uuid NOT NULL REFERENCES directory.tag_cascades(id) DEFERRABLE INITIALLY DEFERRED, -- Blog classification path.
    is_ai_operated boolean NOT NULL DEFAULT false -- Whether the blog is operated autonomously by AI.
);
COMMENT ON TABLE blog.blogs IS 'Blog profiles; exactly one exists for each BLOG parent and none for other classifications.';
COMMENT ON COLUMN blog.blogs.id IS 'Stable parent URL identifier shared by the blog.';
COMMENT ON COLUMN blog.blogs.name IS 'Public blog name.';
COMMENT ON COLUMN blog.blogs.summary IS 'Public blog description.';
COMMENT ON COLUMN blog.blogs.tag_cascade_id IS 'Blog classification path.';
COMMENT ON COLUMN blog.blogs.is_ai_operated IS 'Whether the blog is operated autonomously by AI.';
GRANT SELECT, INSERT, UPDATE, DELETE ON blog.blogs TO api_runtime;

CREATE TABLE site_review.profile_snapshots (
    id uuid PRIMARY KEY DEFAULT uuidv7(), -- Immutable profile snapshot identifier.
    site_id uuid NOT NULL REFERENCES directory.sites(id) ON DELETE RESTRICT, -- Stable URL parent retained through classification changes.
    profile jsonb NOT NULL CHECK (jsonb_typeof(profile) = 'object'), -- Original combined profile and association evidence for review.
    captured_at timestamptz NOT NULL DEFAULT clock_timestamp() -- Time the historical profile was captured.
);
CREATE INDEX profile_snapshots_site_idx ON site_review.profile_snapshots(site_id, captured_at DESC, id DESC);
COMMENT ON TABLE site_review.profile_snapshots IS 'Append-only recovery evidence for non-blog classifications; restoration never rewrites this history.';
COMMENT ON COLUMN site_review.profile_snapshots.id IS 'Immutable profile snapshot identifier.';
COMMENT ON COLUMN site_review.profile_snapshots.site_id IS 'Stable URL parent retained through classification changes.';
COMMENT ON COLUMN site_review.profile_snapshots.profile IS 'Original combined profile and association evidence for review.';
COMMENT ON COLUMN site_review.profile_snapshots.captured_at IS 'Time the historical profile was captured.';
GRANT SELECT, INSERT ON site_review.profile_snapshots TO api_runtime;

INSERT INTO blog.blogs SELECT id,name,summary,tag_cascade_id,is_ai_operated FROM directory.sites WHERE blog_status='BLOG';
CREATE INDEX site_ref_properties ON directory_graph."SiteRef"
    USING gin (properties ag_catalog.gin_agtype_ops) WITH (fastupdate = off);
COMMENT ON INDEX directory_graph.site_ref_properties IS 'SiteRef containment lookups by site ID or normalized host.';

-- These are estimates for joins against site_registry.sites. High-degree sites still return every edge.
ALTER FUNCTION directory.list_recorded_friend_links(uuid) ROWS 10;
ALTER FUNCTION directory.list_recorded_incoming_links(text) ROWS 10;
ANALYZE directory_graph."SiteRef";
ANALYZE directory_graph."FRIEND_LINK";
ANALYZE directory.sites;
ANALYZE blog.blogs;

-- Preserve each original profile before dropping its columns. Complete these
-- snapshots with association evidence once all entities have moved.
INSERT INTO site_review.profile_snapshots(site_id,profile)
 SELECT s.id,to_jsonb(s) FROM directory.sites s WHERE blog_status<>'BLOG';
DROP TRIGGER sites_reconcile_annotation ON directory.sites;
DROP TRIGGER sites_ensure_cascade_scope ON directory.sites;
DROP TRIGGER invalidate_public_graph ON directory.sites;

ALTER TABLE directory.sites SET SCHEMA site_registry;
ALTER TABLE directory.tags SET SCHEMA taxonomy;
ALTER TABLE directory.tag_cascades SET SCHEMA taxonomy;
ALTER TABLE directory.tag_identity_aliases SET SCHEMA taxonomy;
ALTER TABLE directory.tag_assignment_archive SET SCHEMA taxonomy;
ALTER TABLE directory.software_components SET SCHEMA taxonomy;
ALTER TABLE directory.software_component_dependencies SET SCHEMA taxonomy;
ALTER TABLE directory.site_sources SET SCHEMA site_registry;
ALTER TABLE directory.site_origins SET SCHEMA site_registry;
ALTER TABLE directory.site_metrics SET SCHEMA site_registry;
ALTER TABLE directory.site_metric_events SET SCHEMA site_registry;
ALTER TABLE directory.site_feeds SET SCHEMA blog;
ALTER TABLE directory.site_icons SET SCHEMA blog;
ALTER TABLE directory.site_resources SET SCHEMA blog;
ALTER TABLE directory.site_software_components SET SCHEMA blog;
ALTER TABLE directory.site_tags SET SCHEMA blog;
ALTER TABLE directory.site_audits SET SCHEMA site_review;
ALTER TABLE directory.site_changes SET SCHEMA site_review;
ALTER TABLE directory.site_annotation_history SET SCHEMA site_review;
ALTER TABLE directory.site_claims SET SCHEMA site_relations;
ALTER TABLE directory.site_claim_attachments SET SCHEMA site_relations;
ALTER TABLE directory.site_ownerships SET SCHEMA site_relations;
ALTER TABLE directory.site_ownership_events SET SCHEMA site_relations;
ALTER TABLE directory.owner_friend_link_requests SET SCHEMA site_relations;
ALTER TABLE directory.site_monitoring_rounds SET SCHEMA monitoring;

-- Foreign keys, UUIDs, routing identifiers, sequences and grants follow their original tables.
ALTER TABLE site_registry.sites DROP COLUMN name, DROP COLUMN summary, DROP COLUMN tag_cascade_id, DROP COLUMN is_ai_operated;
ALTER TABLE site_registry.sites DROP CONSTRAINT sites_friends_annotation_check;
COMMENT ON TABLE site_registry.sites IS 'Hostname-unique URL identities and shared lifecycle; BLOG membership is constrained by the blog child.';

-- +goose StatementBegin
CREATE FUNCTION site_review.last_profile(p_id uuid) RETURNS jsonb
LANGUAGE sql STABLE SET search_path TO pg_catalog AS $$
 SELECT coalesce(
   (SELECT to_jsonb(b)-'id' FROM blog.blogs b WHERE b.id=p_id),
   (SELECT jsonb_build_object('name',profile->'name','summary',profile->'summary',
                              'tag_cascade_id',profile->'tag_cascade_id','is_ai_operated',profile->'is_ai_operated')
      FROM site_review.profile_snapshots WHERE site_id=p_id ORDER BY captured_at DESC,id DESC LIMIT 1)
 );
$$;
-- +goose StatementEnd
COMMENT ON FUNCTION site_review.last_profile(uuid) IS 'Recover profile attributes for review from current membership or the latest immutable snapshot.';
REVOKE ALL ON FUNCTION site_review.last_profile(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION site_review.last_profile(uuid) TO api_runtime;

-- Rewrite late-bound stored function references after moving their tables.
-- Frozen backup inventories are deliberately excluded and remain byte-for-byte historical.
-- +goose StatementBegin
DO $rewrite$
DECLARE f record; definition text; mapping record;
BEGIN
 FOR f IN SELECT p.oid FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
  WHERE n.nspname IN ('directory','identity','content','operations','runtime_cache')
    AND p.prokind='f' AND (p.proname NOT LIKE 'backup_%' OR p.proname IN ('backup_restore_is_active','backup_restore_graph_row'))
    AND p.proname NOT IN ('site_change_state','revert_site_state','capture_non_blog_reference')
 LOOP
  definition:=pg_get_functiondef(f.oid);
  IF f.oid='directory.public_friend_graph(uuid)'::regprocedure THEN
   definition:=replace(replace(definition,'site.name, site.normalized_host','b.name, site.normalized_host'),
     'FROM directory.sites AS site','FROM directory.sites AS site JOIN blog.blogs b ON b.id=site.id');
  ELSIF f.oid='directory.ensure_site_tag_assignment()'::regprocedure THEN
   definition:=replace(definition,'site.tag_cascade_id','(site_review.last_profile(site.id)->>''tag_cascade_id'')::uuid');
  ELSIF f.oid IN ('directory.annotation_incoming_links(text)'::regprocedure,'directory.annotation_outgoing_links(uuid)'::regprocedure) THEN
   definition:=regexp_replace(definition,'(source|target)[.](name|summary)\M','site_review.last_profile(\1.id)->>''\2''','g');
  END IF;
  FOR mapping IN SELECT * FROM (VALUES
   ('directory.sites','site_registry.sites'),
   ('directory.tags','taxonomy.tags'),
   ('directory.tag_cascades','taxonomy.tag_cascades'),
   ('directory.tag_identity_aliases','taxonomy.tag_identity_aliases'),
   ('directory.tag_assignment_archive','taxonomy.tag_assignment_archive'),
   ('directory.software_components','taxonomy.software_components'),
   ('directory.software_component_dependencies','taxonomy.software_component_dependencies'),
   ('directory.site_sources','site_registry.site_sources'),
   ('directory.site_origins','site_registry.site_origins'),
   ('directory.site_metrics','site_registry.site_metrics'),
   ('directory.site_metric_events','site_registry.site_metric_events'),
   ('directory.site_feeds','blog.site_feeds'),
   ('directory.site_icons','blog.site_icons'),
   ('directory.site_resources','blog.site_resources'),
   ('directory.site_software_components','blog.site_software_components'),
   ('directory.site_tags','blog.site_tags'),
   ('directory.site_audits','site_review.site_audits'),
   ('directory.site_changes','site_review.site_changes'),
   ('directory.site_annotation_history','site_review.site_annotation_history'),
   ('directory.site_claims','site_relations.site_claims'),
   ('directory.site_claim_attachments','site_relations.site_claim_attachments'),
   ('directory.site_ownerships','site_relations.site_ownerships'),
   ('directory.site_ownership_events','site_relations.site_ownership_events'),
   ('directory.owner_friend_link_requests','site_relations.owner_friend_link_requests'),
   ('directory.site_monitoring_rounds','monitoring.site_monitoring_rounds')
  ) AS names(old_name,new_name) LOOP
   definition:=regexp_replace(definition,replace(mapping.old_name,'.','\.')||'\M',mapping.new_name,'g');
  END LOOP;
  EXECUTE definition;
 END LOOP;
END $rewrite$;
-- +goose StatementEnd

-- Preserve edge timestamps when merging previous review evidence.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.merge_annotation_reference_links(p_previous jsonb, p_current jsonb, p_direction text)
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
    SELECT COALESCE(jsonb_agg(link ORDER BY
        CASE p_direction WHEN 'OUTGOING' THEN link->>'target_host' WHEN 'INCOMING' THEN link->>'source_short_id' END
    ), '[]'::jsonb) FROM retained_links;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.capture_non_blog_reference(p_site site_registry.sites) RETURNS jsonb
LANGUAGE sql STABLE SET search_path TO 'pg_catalog'
AS $$
    SELECT jsonb_build_object(
        'captured_at', statement_timestamp(),
        'friends_reviewed', false,
        'site', jsonb_build_object(
            'name', profile.name, 'summary', profile.summary, 'blog_status', p_site.blog_status,
            'url', directory.canonical_site_url(p_site.scheme, p_site.normalized_host, p_site.base_path),
            'is_ai_operated', profile.is_ai_operated,
            'visibility', p_site.visibility,
            'tag_cascade_id', COALESCE(profile.tag_cascade_id::text, ''),
            'tags', COALESCE((
                SELECT jsonb_agg(jsonb_build_object(
                    'id', tag.id, 'name', tag.name, 'description', tag.description, 'role', assignment.role,
                    'level', assignment.level, 'parent_id', COALESCE(assignment.parent_id::text, '')
                ) ORDER BY assignment.level, assignment.role, assignment.position, tag.id)
                  FROM (
                    SELECT level1_tag_id AS tag_id, 'PRIMARY' AS role, 1 AS level, 0 AS position, NULL::uuid AS parent_id
                      FROM taxonomy.tag_cascades WHERE id = profile.tag_cascade_id
                    UNION ALL
                    SELECT level2_tag_id, 'SECONDARY', 2, 0, level1_tag_id
                      FROM taxonomy.tag_cascades WHERE id = profile.tag_cascade_id
                    UNION ALL
                    SELECT tag_id, role, 3, position, NULL::uuid
                      FROM blog.site_tags WHERE site_id = p_site.id
                  ) AS assignment
                  JOIN taxonomy.tags AS tag ON tag.id = assignment.tag_id
            ), '[]'::jsonb),
            'components', COALESCE((
                SELECT jsonb_agg(jsonb_build_object('id', component.id, 'name', component.name, 'role', assignment.role)
                                 ORDER BY assignment.role, component.id)
                  FROM blog.site_software_components AS assignment
                  JOIN taxonomy.software_components AS component ON component.id = assignment.component_id
                 WHERE assignment.site_id = p_site.id
            ), '[]'::jsonb),
            'feeds', COALESCE((
                SELECT jsonb_agg(jsonb_build_object(
                    'id', feed.id, 'name', feed.name, 'format', feed.format, 'is_enabled', feed.is_enabled,
                    'is_default', feed.is_default, 'url', COALESCE(feed.external_url, p_site.scheme || '://' || p_site.normalized_host || feed.url_ref)
                ) ORDER BY feed.id)
                  FROM blog.site_feeds AS feed WHERE feed.site_id = p_site.id
            ), '[]'::jsonb),
            'resources', COALESCE((
                SELECT jsonb_agg(jsonb_build_object(
                    'kind', resource.kind, 'url', COALESCE(resource.external_url, p_site.scheme || '://' || p_site.normalized_host || resource.url_ref)
                ) ORDER BY resource.kind)
                  FROM blog.site_resources AS resource WHERE resource.site_id = p_site.id
            ), '[]'::jsonb)
        ),
        'outgoing', directory.merge_annotation_reference_links(
            p_site.non_blog_reference->'outgoing',
            (SELECT jsonb_agg((to_jsonb(link)-'is_reciprocal') || jsonb_build_object('target_site',
                 CASE WHEN t.id IS NOT NULL THEN jsonb_build_object(
                  'short_id',t.short_id,'name',details->>'name','summary',details->>'summary',
                  'url',directory.canonical_site_url(t.scheme,t.normalized_host,t.base_path),'blog_status',t.blog_status)
                 END))
             FROM directory.list_recorded_friend_links(p_site.id) link
             LEFT JOIN site_registry.sites t ON t.id=link.target_site_id
             LEFT JOIN LATERAL site_review.last_profile(t.id) details ON true), 'OUTGOING'
        ),
        'incoming', directory.merge_annotation_reference_links(
            p_site.non_blog_reference->'incoming',
            (SELECT jsonb_agg(to_jsonb(link) || jsonb_build_object(
                'source_short_id',src.short_id,'source_name',details->>'name','source_summary',details->>'summary',
                'source_blog_status',src.blog_status,'source_url',directory.canonical_site_url(src.scheme,src.normalized_host,src.base_path)))
             FROM directory.graph_incoming_links(p_site.normalized_host) link
             JOIN site_registry.sites src ON src.id=link.source_site_id
             CROSS JOIN LATERAL site_review.last_profile(src.id) details), 'INCOMING'
        )
    ) FROM jsonb_populate_record(NULL::blog.blogs,site_review.last_profile(p_site.id)) profile;
$$;
-- +goose StatementEnd


COMMENT ON FUNCTION directory.capture_non_blog_reference(site_registry.sites) IS 'Captures the complete profile and both friend directions before detaching a blog child.';
REVOKE ALL ON FUNCTION directory.capture_non_blog_reference(site_registry.sites) FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION site_registry.check_blog_membership() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
DECLARE target uuid := coalesce(NEW.id,OLD.id);
BEGIN
 IF EXISTS(SELECT FROM site_registry.sites s WHERE s.id=target
   AND (s.blog_status='BLOG') IS DISTINCT FROM EXISTS(SELECT FROM blog.blogs b WHERE b.id=s.id)) THEN
  RAISE EXCEPTION 'blog child and classification disagree' USING ERRCODE='23514',CONSTRAINT='sites_blog_membership';
 END IF;
 RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER sites_blog_membership AFTER INSERT OR UPDATE ON site_registry.sites
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION site_registry.check_blog_membership();
CREATE CONSTRAINT TRIGGER blogs_parent_membership AFTER INSERT OR UPDATE OR DELETE ON blog.blogs
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION site_registry.check_blog_membership();
COMMENT ON FUNCTION site_registry.check_blog_membership() IS 'Checks parent and child consistency at the transaction boundary, including restores.';
COMMENT ON TRIGGER sites_blog_membership ON site_registry.sites IS 'Requires BLOG parents to own exactly one blog profile.';
COMMENT ON TRIGGER blogs_parent_membership ON blog.blogs IS 'Rejects orphaned profiles and profiles for other classifications.';
REVOKE ALL ON FUNCTION site_registry.check_blog_membership() FROM PUBLIC;

CREATE TRIGGER blogs_ensure_cascade_scope BEFORE INSERT OR UPDATE OF tag_cascade_id ON blog.blogs
 FOR EACH ROW EXECUTE FUNCTION directory.ensure_site_cascade_scope();
COMMENT ON TRIGGER blogs_ensure_cascade_scope ON blog.blogs IS 'Enforces canonical SITE classification and tertiary-tag exclusions.';
CREATE TRIGGER invalidate_public_graph AFTER INSERT OR DELETE OR TRUNCATE OR UPDATE OF short_id,custom_id,scheme,normalized_host,base_path,visibility,blog_status ON site_registry.sites
 FOR EACH STATEMENT EXECUTE FUNCTION runtime_cache.invalidate_public_graph();
CREATE TRIGGER invalidate_public_graph AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON blog.blogs
 FOR EACH STATEMENT EXECUTE FUNCTION runtime_cache.invalidate_public_graph();
COMMENT ON TRIGGER invalidate_public_graph ON site_registry.sites IS 'Invalidates cached graph identity and eligibility.';
COMMENT ON TRIGGER invalidate_public_graph ON blog.blogs IS 'Invalidates cached graph profiles.';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.reconcile_site_annotation() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE evidence jsonb;
BEGIN
 IF NEW.blog_status<>'BLOG' THEN
  NEW.basic_annotated:=false;
  NEW.friends_annotated:=false;
 END IF;
 IF OLD.blog_status IN ('BLOG','URL_INVALID') AND NEW.blog_status<>'BLOG' AND OLD.blog_status<>NEW.blog_status THEN
  PERFORM directory.lock_friend_graph_write();
  evidence:=directory.capture_non_blog_reference(OLD);
  INSERT INTO site_review.profile_snapshots(site_id,profile)
    VALUES(OLD.id,to_jsonb(OLD)||site_review.last_profile(OLD.id)||jsonb_build_object('recovery',evidence));
  IF NEW.blog_status<>'URL_INVALID' THEN
   NEW.non_blog_reference:=evidence;
   PERFORM directory.purge_site_friend_edges(OLD.id);
  END IF;
  DELETE FROM blog.blogs WHERE id=OLD.id;
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER sites_reconcile_annotation BEFORE UPDATE OF blog_status ON site_registry.sites
 FOR EACH ROW EXECUTE FUNCTION directory.reconcile_site_annotation();
COMMENT ON TRIGGER sites_reconcile_annotation ON site_registry.sites IS 'Archive departing profiles before detaching membership. Invalid URLs retain graph history.';
CREATE TRIGGER invalidate_taxonomy AFTER INSERT OR DELETE OR UPDATE OR TRUNCATE ON blog.blogs
 FOR EACH STATEMENT EXECUTE FUNCTION runtime_cache.invalidate_taxonomy();
COMMENT ON TRIGGER invalidate_taxonomy ON blog.blogs IS 'Invalidate classification counts after profile changes.';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backfill_annotation_stages() RETURNS void
LANGUAGE plpgsql SET search_path TO 'pg_catalog'
AS $$
BEGIN
    UPDATE site_registry.sites AS site SET basic_annotated = true
     WHERE site.blog_status = 'BLOG' AND NOT site.basic_annotated
       AND EXISTS (
           SELECT FROM site_review.site_audits AS audit
            WHERE audit.site_id = site.id AND audit.status = 'APPROVED' AND audit.action IN ('CREATE', 'UPDATE')
       );
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.check_non_blog_graph() RETURNS void
LANGUAGE plpgsql SET search_path TO 'pg_catalog'
AS $$
BEGIN
    IF EXISTS (
        SELECT FROM site_registry.sites AS site
         WHERE site.blog_status NOT IN ('BLOG','URL_INVALID')
           AND (EXISTS (SELECT FROM directory.list_recorded_friend_links(site.id))
                OR EXISTS (SELECT FROM directory.list_recorded_incoming_links(site.normalized_host)))
    ) THEN
        RAISE EXCEPTION 'non-blog site has friend edges' USING ERRCODE = '23514';
    END IF;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.merge_friend_link_graph(p_source_site_id uuid, p_target_host text, p_target_url text, p_status text, p_created_at_ms bigint, p_updated_at_ms bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO 'pg_catalog'
AS $$
BEGIN
    PERFORM directory.lock_friend_graph_write();
    IF EXISTS (
        SELECT FROM site_registry.sites WHERE blog_status <> 'BLOG'
          AND (id = p_source_site_id OR normalized_host = p_target_host)
    ) THEN
        RAISE EXCEPTION 'non-blog friend link endpoint' USING ERRCODE = '23514', CONSTRAINT = 'friend_endpoint_excluded';
    END IF;
    PERFORM directory.merge_friend_link_graph_unchecked(p_source_site_id, p_target_host, p_target_url, p_status, p_created_at_ms, p_updated_at_ms);
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.annotation_stage_complete(
    p_mode text, p_status text, p_basic boolean, p_friends boolean
) RETURNS boolean LANGUAGE sql IMMUTABLE
AS $$
    SELECT CASE p_mode
        WHEN 'quick' THEN p_status <> 'UNREVIEWED'
        WHEN 'basic' THEN CASE WHEN p_status = 'BLOG' THEN p_basic END
        WHEN 'friends' THEN CASE WHEN p_status = 'BLOG' THEN p_friends END
    END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.archive_and_purge_legacy_non_blogs() RETURNS void
LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
 PERFORM directory.lock_friend_graph_write();
 -- Only the split migration and pre-split transfers need this step. Both
 -- start with one uncommitted snapshot per non-blog and no live history.
 UPDATE site_review.profile_snapshots p
 SET profile=p.profile||jsonb_build_object('recovery',directory.capture_non_blog_reference(s))
 FROM site_registry.sites s WHERE s.id=p.site_id AND s.blog_status<>'BLOG';
 UPDATE site_registry.sites s SET non_blog_reference=p.profile->'recovery',
   friends_annotated=false,basic_annotated=false
 FROM site_review.profile_snapshots p WHERE p.site_id=s.id AND s.blog_status NOT IN ('BLOG','URL_INVALID');
 PERFORM directory.purge_site_friend_edges(id) FROM site_registry.sites WHERE blog_status NOT IN ('BLOG','URL_INVALID');
 UPDATE runtime_cache.public_graph_revision SET revision=revision+1 WHERE singleton;
END $$;
-- +goose StatementEnd

-- Capture both directions across the complete graph before pruning edges.
ALTER TABLE site_registry.sites DISABLE TRIGGER sites_touch_site;
SELECT directory.archive_and_purge_legacy_non_blogs();
SET CONSTRAINTS ALL IMMEDIATE;
ALTER TABLE site_registry.sites ENABLE TRIGGER sites_touch_site;
ALTER TABLE site_registry.sites ADD CONSTRAINT sites_friends_annotation_check CHECK (NOT friends_annotated OR blog_status='BLOG');

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.validate_owner_audit_submission() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
    owner_row site_relations.site_ownerships;
    current_url text;
    proposed_url text;
BEGIN
    IF directory.backup_restore_is_active() THEN RETURN NEW; END IF;
    IF NEW.source_channel NOT IN ('OWNER_UPDATE', 'OWNER_FRIEND_LINK') THEN RETURN NEW; END IF;
    SELECT scheme || '://' || normalized_host || base_path INTO current_url
      FROM site_registry.sites WHERE id = NEW.source_site_id AND blog_status = 'BLOG' AND visibility <> 'REMOVED' FOR UPDATE;
    SELECT * INTO owner_row FROM site_relations.site_ownerships WHERE id = NEW.ownership_id FOR UPDATE;
    IF current_url IS NULL OR owner_row.id IS NULL OR owner_row.site_id <> NEW.source_site_id
       OR owner_row.user_id IS DISTINCT FROM NEW.submitter_user_id OR owner_row.address <> current_url THEN
        RAISE EXCEPTION 'active site ownership is required' USING ERRCODE = 'P0001';
    END IF;
    IF NEW.source_channel = 'OWNER_UPDATE' THEN
        IF NEW.action <> 'UPDATE' OR NEW.site_id <> NEW.source_site_id THEN
            RAISE EXCEPTION 'invalid owner update target';
        END IF;
        proposed_url := (NEW.proposed_snapshot ->> 'scheme') || '://' || (NEW.proposed_snapshot ->> 'normalized_host') || (NEW.proposed_snapshot ->> 'base_path');
        IF proposed_url <> current_url AND NOT EXISTS (
            SELECT 1 FROM site_relations.site_claims WHERE site_id = NEW.site_id AND user_id = NEW.submitter_user_id
             AND address = proposed_url AND status = 'VERIFIED' AND consumed_at IS NULL
             AND created_at >= owner_row.created_at
        ) THEN RAISE EXCEPTION 'new site address verification is required'; END IF;
    ELSIF NEW.action <> 'CREATE' AND NOT (NEW.action='UPDATE' AND EXISTS (SELECT FROM site_registry.sites WHERE id=NEW.site_id AND blog_status<>'BLOG')) THEN
        RAISE EXCEPTION 'friend link submission must create a site';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.touch_site() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF directory.backup_restore_is_active() THEN RETURN NEW; END IF;
    IF ROW(NEW.scheme, NEW.normalized_host, NEW.base_path) IS DISTINCT FROM ROW(OLD.scheme, OLD.normalized_host, OLD.base_path) THEN
        NEW.status := NULL;
        NEW.access_scope := NULL;
        NEW.last_checked_at := NULL;
        NEW.monitoring_generation := OLD.monitoring_generation + 1;
        DELETE FROM monitoring.site_monitoring_rounds WHERE site_id = OLD.id;
    END IF;
    IF NEW.revision IS DISTINCT FROM OLD.revision OR
       (to_jsonb(NEW) - ARRAY['status','access_scope','monitoring_generation','last_checked_at','revision','updated_at'])
       IS DISTINCT FROM (to_jsonb(OLD) - ARRAY['status','access_scope','monitoring_generation','last_checked_at','revision','updated_at']) THEN
        NEW.revision := OLD.revision + 1;
        NEW.updated_at := clock_timestamp();
    ELSE
        NEW.revision := OLD.revision;
        NEW.updated_at := OLD.updated_at;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd


-- +goose StatementBegin
CREATE FUNCTION site_relations.record_import_friend_link(p_source uuid,p_url text,p_host text,p_status text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE source site_registry.sites; target site_registry.sites; evidence jsonb; outgoing jsonb; incoming jsonb;
BEGIN
 SELECT * INTO STRICT source FROM site_registry.sites WHERE id=p_source FOR UPDATE;
 SELECT * INTO STRICT target FROM site_registry.sites WHERE normalized_host=p_host FOR UPDATE;
 IF p_url <> target.scheme||'://'||target.normalized_host||target.base_path OR source.id=target.id OR p_status NOT IN ('ACTIVE','INACTIVE') THEN
  RAISE EXCEPTION 'invalid imported friend endpoint' USING ERRCODE='23514';
 END IF;
 IF source.blog_status='BLOG' AND target.blog_status='BLOG' THEN
  PERFORM directory.upsert_registered_friend_link(p_source,p_url,p_host,p_status);
  RETURN;
 END IF;
 outgoing:=jsonb_build_array(jsonb_build_object('target_host',p_host,'target_url',p_url,'link_status',p_status,
  'target_site',jsonb_build_object('short_id',target.short_id,'name',site_review.last_profile(target.id)->>'name','summary',site_review.last_profile(target.id)->>'summary','url',p_url,'blog_status',target.blog_status)));
 evidence:=coalesce(source.non_blog_reference,directory.capture_non_blog_reference(source));
 evidence:=jsonb_set(evidence,'{outgoing}',directory.merge_annotation_reference_links(evidence->'outgoing',outgoing,'OUTGOING'));
 INSERT INTO site_review.profile_snapshots(site_id,profile) VALUES(source.id,to_jsonb(source)||site_review.last_profile(source.id)||jsonb_build_object('recovery',evidence));
 UPDATE site_registry.sites SET non_blog_reference=evidence WHERE id=source.id;
 incoming:=jsonb_build_array(jsonb_build_object('source_short_id',source.short_id,'source_name',site_review.last_profile(source.id)->>'name','source_summary',site_review.last_profile(source.id)->>'summary',
  'source_blog_status',source.blog_status,'source_url',source.scheme||'://'||source.normalized_host||source.base_path,'link_status',p_status));
 evidence:=coalesce(target.non_blog_reference,directory.capture_non_blog_reference(target));
 evidence:=jsonb_set(evidence,'{incoming}',directory.merge_annotation_reference_links(evidence->'incoming',incoming,'INCOMING'));
 INSERT INTO site_review.profile_snapshots(site_id,profile) VALUES(target.id,to_jsonb(target)||site_review.last_profile(target.id)||jsonb_build_object('recovery',evidence));
 UPDATE site_registry.sites SET non_blog_reference=evidence WHERE id=target.id;
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION site_relations.record_import_friend_link(uuid,text,text,text) IS 'Imports eligible graph edges and retains other relationships as immutable review evidence.';
REVOKE ALL ON FUNCTION site_relations.record_import_friend_link(uuid,text,text,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION site_relations.record_import_friend_link(uuid,text,text,text) TO api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.site_change_state(p_site uuid) RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog AS $$
 SELECT jsonb_build_object(
    'profile', jsonb_build_object('name',b.name,'scheme',s.scheme,'normalized_host',s.normalized_host,
        'base_path',s.base_path,'summary',b.summary,'is_ai_operated',b.is_ai_operated,'visibility',s.visibility,'visibility_reason',s.visibility_reason,
        'tag_cascade_id',b.tag_cascade_id,'blog_status',s.blog_status,
        'basic_annotated',s.basic_annotated,'friends_annotated',s.friends_annotated,'non_blog_reference',s.non_blog_reference),
    'tags',(SELECT jsonb_agg(to_jsonb(t) ORDER BY tag_id) FROM blog.site_tags t WHERE site_id=s.id),
    'components',(SELECT jsonb_agg(to_jsonb(c)-'identified_by' ORDER BY component_id,role) FROM blog.site_software_components c WHERE site_id=s.id),
    'feeds',(SELECT jsonb_agg(to_jsonb(f)-'updated_at' ORDER BY id) FROM blog.site_feeds f WHERE site_id=s.id),
    'resources',(SELECT jsonb_agg(to_jsonb(r) ORDER BY id) FROM blog.site_resources r WHERE site_id=s.id),
    'outgoing',(SELECT jsonb_agg(to_jsonb(o)-'is_reciprocal' ORDER BY target_host) FROM directory.list_recorded_friend_links(s.id) o),
    'incoming',(SELECT jsonb_agg(to_jsonb(i) ORDER BY source_site_id) FROM directory.graph_incoming_links(s.normalized_host) i),
    'ownership',(SELECT jsonb_build_object('id',o.id,'address',o.address,'revision',o.revision,'claim',o.verified_claim_id)
                 FROM site_relations.site_ownerships o WHERE o.site_id=s.id))
 FROM site_registry.sites s CROSS JOIN LATERAL jsonb_populate_record(NULL::blog.blogs,site_review.last_profile(s.id)) b WHERE s.id=p_site;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.revert_site_state(p_change uuid, p_actor uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE
 c site_review.site_changes;
 profile site_registry.sites;
 details blog.blogs;
 edge jsonb;
 prior jsonb;
 live jsonb;
BEGIN
 SELECT * INTO STRICT c FROM site_review.site_changes WHERE id=p_change;
 PERFORM 1 FROM site_registry.sites WHERE id=c.site_id FOR UPDATE;
 PERFORM directory.lock_friend_graph_write();
 live := directory.site_change_state(c.site_id);
 prior := c.before_state;
 IF c.kind NOT IN ('UPDATE','DELETE','RESTORE','ANNOTATION') OR prior IS NULL
    OR live IS DISTINCT FROM c.after_state OR live->'ownership'<>'null'::jsonb
    OR directory.site_blocker(c.site_id,live->'profile'->>'normalized_host')<>''
    OR EXISTS(SELECT FROM site_review.site_changes WHERE reverts=c.id)
    OR EXISTS(SELECT FROM site_review.site_changes n WHERE n.site_id=c.site_id AND n.id>c.id AND n.reverts IS NULL
              AND NOT EXISTS(SELECT FROM site_review.site_changes u WHERE u.reverts=n.id)) THEN
    RAISE EXCEPTION 'operation no longer reversible' USING ERRCODE='23514',CONSTRAINT='site_revert_conflict';
 END IF;
 SELECT * INTO profile FROM jsonb_populate_record(NULL::site_registry.sites,prior->'profile');
 SELECT * INTO details FROM jsonb_populate_record(NULL::blog.blogs,prior->'profile');
 IF prior->'tags' IS DISTINCT FROM live->'tags' OR details.tag_cascade_id IS DISTINCT FROM (live->'profile'->>'tag_cascade_id')::uuid THEN
    DELETE FROM blog.site_tags WHERE site_id=c.site_id;
 END IF;
 UPDATE site_registry.sites SET scheme=profile.scheme,normalized_host=profile.normalized_host,base_path=profile.base_path,
    visibility=profile.visibility,visibility_reason=profile.visibility_reason,blog_status=profile.blog_status,
    basic_annotated=profile.basic_annotated,friends_annotated=profile.friends_annotated,
    non_blog_reference=profile.non_blog_reference,revision=revision+1 WHERE id=c.site_id;
 IF profile.blog_status='BLOG' THEN
   UPDATE blog.blogs SET name=details.name,summary=details.summary,
     tag_cascade_id=details.tag_cascade_id,is_ai_operated=details.is_ai_operated WHERE id=c.site_id;
   IF NOT FOUND THEN
     INSERT INTO blog.blogs(id,name,summary,tag_cascade_id,is_ai_operated)
     VALUES(c.site_id,details.name,details.summary,details.tag_cascade_id,details.is_ai_operated);
   END IF;
 ELSE
   INSERT INTO site_review.profile_snapshots(site_id,profile) VALUES(c.site_id,prior->'profile');
 END IF;
 IF prior->'tags' IS DISTINCT FROM live->'tags' OR details.tag_cascade_id IS DISTINCT FROM (live->'profile'->>'tag_cascade_id')::uuid THEN
    INSERT INTO blog.site_tags SELECT * FROM jsonb_populate_recordset(NULL::blog.site_tags,NULLIF(prior->'tags','null')) WHERE site_id=c.site_id;
 END IF;
 IF prior->'components' IS DISTINCT FROM live->'components' THEN
    DELETE FROM blog.site_software_components WHERE site_id=c.site_id;
    INSERT INTO blog.site_software_components SELECT * FROM jsonb_populate_recordset(jsonb_populate_record(NULL::blog.site_software_components,jsonb_build_object('identified_by',p_actor)),NULLIF(prior->'components','null')) WHERE site_id=c.site_id;
 END IF;
 IF prior->'resources' IS DISTINCT FROM live->'resources' THEN
    DELETE FROM blog.site_resources WHERE site_id=c.site_id;
    INSERT INTO blog.site_resources SELECT * FROM jsonb_populate_recordset(NULL::blog.site_resources,NULLIF(prior->'resources','null')) WHERE site_id=c.site_id;
 END IF;
 IF prior->'feeds' IS DISTINCT FROM live->'feeds' THEN
    DELETE FROM blog.site_feeds f WHERE f.site_id=c.site_id AND NOT EXISTS
       (SELECT FROM jsonb_array_elements(NULLIF(prior->'feeds','null')) item WHERE item->>'id'=f.id::text AND item->>'url_key'=f.url_key);
    UPDATE blog.site_feeds SET is_default=false WHERE site_id=c.site_id AND is_default;
    INSERT INTO blog.site_feeds SELECT * FROM jsonb_populate_recordset(jsonb_populate_record(NULL::blog.site_feeds,jsonb_build_object('updated_at',now())),NULLIF(prior->'feeds','null')) WHERE site_id=c.site_id
    ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,format=EXCLUDED.format,is_enabled=EXCLUDED.is_enabled,is_default=EXCLUDED.is_default
      WHERE blog.site_feeds.site_id=c.site_id;
 END IF;
 IF prior->'outgoing' IS DISTINCT FROM live->'outgoing' OR prior->'incoming' IS DISTINCT FROM live->'incoming' THEN
    PERFORM directory.purge_site_friend_edges(c.site_id);
    FOR edge IN SELECT value FROM jsonb_array_elements(NULLIF(prior->'outgoing','null')) LOOP
      PERFORM directory.merge_friend_link_graph(c.site_id,edge->>'target_host',edge->>'target_url',edge->>'link_status',
          (edge->>'created_at_ms')::bigint,(edge->>'updated_at_ms')::bigint);
    END LOOP;
    FOR edge IN SELECT value FROM jsonb_array_elements(NULLIF(prior->'incoming','null')) LOOP
      PERFORM directory.merge_friend_link_graph((edge->>'source_site_id')::uuid,profile.normalized_host,edge->>'target_url',edge->>'link_status',
          (edge->>'created_at_ms')::bigint,(edge->>'updated_at_ms')::bigint);
    END LOOP;
 END IF;
 IF (directory.site_change_state(c.site_id) #- '{profile,non_blog_reference}') IS DISTINCT FROM (prior #- '{profile,non_blog_reference}') THEN
    RAISE EXCEPTION 'related records changed' USING ERRCODE='23514',CONSTRAINT='site_revert_conflict';
 END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'The URL registry split is forward-only; restore the previous database backup.'; END $$;
-- +goose StatementEnd
