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
-- Preserve unresolved relationships even when an older review marked its reference reviewed.
-- +goose StatementBegin
DO $capture$
DECLARE definition text;
BEGIN
 definition:=pg_get_functiondef('directory.capture_non_blog_reference(directory.sites)'::regprocedure);
 definition:=replace(definition,'CASE WHEN p_site.non_blog_reference->>''friends_reviewed'' = ''false'' THEN p_site.non_blog_reference->''outgoing'' END','p_site.non_blog_reference->''outgoing''');
 definition:=replace(definition,'CASE WHEN p_site.non_blog_reference->>''friends_reviewed'' = ''false'' THEN p_site.non_blog_reference->''incoming'' END','p_site.non_blog_reference->''incoming''');
 EXECUTE definition;
END $capture$;
-- +goose StatementEnd
-- Capture all endpoints before pruning any graph relationship.
INSERT INTO site_review.profile_snapshots(site_id,profile)
 SELECT s.id,to_jsonb(s)||jsonb_build_object('recovery',directory.capture_non_blog_reference(s))
 FROM directory.sites s WHERE blog_status<>'BLOG';
ALTER TABLE directory.sites DISABLE TRIGGER sites_touch_site;
ALTER TABLE directory.sites DISABLE TRIGGER sites_reconcile_annotation;
UPDATE directory.sites s SET non_blog_reference=p.profile->'recovery',friends_annotated=false
 FROM site_review.profile_snapshots p WHERE p.site_id=s.id AND s.blog_status<>'URL_INVALID';
SELECT directory.purge_site_friend_edges(id) FROM directory.sites WHERE blog_status NOT IN ('BLOG','URL_INVALID');
ALTER TABLE directory.sites ENABLE TRIGGER sites_touch_site;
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
ALTER TABLE site_registry.sites ADD CONSTRAINT sites_friends_annotation_check CHECK (NOT friends_annotated OR blog_status='BLOG');
COMMENT ON TABLE site_registry.sites IS 'Hostname-unique URL identities and shared lifecycle; BLOG membership is constrained by the blog child.';

-- Scalar profile projections keep FOR UPDATE locking on the single parent row.
-- The historical fallback is review data, never a public blog membership signal.
CREATE VIEW directory.sites AS
SELECT s.id,s.short_id,s.custom_id,
 coalesce((SELECT b.name FROM blog.blogs b WHERE b.id=s.id),(SELECT p.profile->>'name' FROM site_review.profile_snapshots p WHERE p.site_id=s.id ORDER BY p.captured_at DESC,p.id DESC LIMIT 1),s.normalized_host)::text AS name,
 s.scheme,s.normalized_host,s.base_path,
 coalesce((SELECT b.summary FROM blog.blogs b WHERE b.id=s.id),(SELECT p.profile->>'summary' FROM site_review.profile_snapshots p WHERE p.site_id=s.id ORDER BY p.captured_at DESC,p.id DESC LIMIT 1),'')::text AS summary,
 s.access_scope,s.visibility,s.visibility_reason,s.revision,s.joined_at,s.updated_at,
 coalesce((SELECT b.tag_cascade_id FROM blog.blogs b WHERE b.id=s.id),(SELECT (p.profile->>'tag_cascade_id')::uuid FROM site_review.profile_snapshots p WHERE p.site_id=s.id ORDER BY p.captured_at DESC,p.id DESC LIMIT 1))::uuid AS tag_cascade_id,
 s.blog_status,s.status,s.monitoring_generation,s.last_checked_at,s.basic_annotated,s.friends_annotated,s.non_blog_reference,
 coalesce((SELECT b.is_ai_operated FROM blog.blogs b WHERE b.id=s.id),(SELECT (p.profile->>'is_ai_operated')::boolean FROM site_review.profile_snapshots p WHERE p.site_id=s.id ORDER BY p.captured_at DESC,p.id DESC LIMIT 1),false)::boolean AS is_ai_operated,
 s.removal_cycle
FROM site_registry.sites s;
COMMENT ON VIEW directory.sites IS 'Stable API projection of URL identity, current blog profile or historical review profile.';
GRANT SELECT, INSERT, UPDATE ON directory.sites TO api_runtime;
ALTER VIEW directory.sites ALTER COLUMN id SET DEFAULT uuidv7();
ALTER VIEW directory.sites ALTER COLUMN scheme SET DEFAULT 'https';
ALTER VIEW directory.sites ALTER COLUMN base_path SET DEFAULT '/';
ALTER VIEW directory.sites ALTER COLUMN summary SET DEFAULT '';
ALTER VIEW directory.sites ALTER COLUMN visibility SET DEFAULT 'VISIBLE';
ALTER VIEW directory.sites ALTER COLUMN revision SET DEFAULT 1;
ALTER VIEW directory.sites ALTER COLUMN joined_at SET DEFAULT now();
ALTER VIEW directory.sites ALTER COLUMN updated_at SET DEFAULT now();
ALTER VIEW directory.sites ALTER COLUMN blog_status SET DEFAULT 'UNREVIEWED';
ALTER VIEW directory.sites ALTER COLUMN monitoring_generation SET DEFAULT 1;
ALTER VIEW directory.sites ALTER COLUMN basic_annotated SET DEFAULT false;
ALTER VIEW directory.sites ALTER COLUMN friends_annotated SET DEFAULT false;
ALTER VIEW directory.sites ALTER COLUMN is_ai_operated SET DEFAULT false;
CREATE VIEW directory.tags WITH (security_invoker=true) AS SELECT * FROM taxonomy.tags;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.tags TO api_runtime;
CREATE VIEW directory.tag_cascades WITH (security_invoker=true) AS SELECT * FROM taxonomy.tag_cascades;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.tag_cascades TO api_runtime;
CREATE VIEW directory.tag_identity_aliases WITH (security_invoker=true) AS SELECT * FROM taxonomy.tag_identity_aliases;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.tag_identity_aliases TO api_runtime;
CREATE VIEW directory.tag_assignment_archive WITH (security_invoker=true) AS SELECT * FROM taxonomy.tag_assignment_archive;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.tag_assignment_archive TO api_runtime;
CREATE VIEW directory.software_components WITH (security_invoker=true) AS SELECT * FROM taxonomy.software_components;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.software_components TO api_runtime;
CREATE VIEW directory.software_component_dependencies WITH (security_invoker=true) AS SELECT * FROM taxonomy.software_component_dependencies;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.software_component_dependencies TO api_runtime;
CREATE VIEW directory.site_sources WITH (security_invoker=true) AS SELECT * FROM site_registry.site_sources;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_sources TO api_runtime;
CREATE VIEW directory.site_origins WITH (security_invoker=true) AS SELECT * FROM site_registry.site_origins;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_origins TO api_runtime;
CREATE VIEW directory.site_metrics WITH (security_invoker=true) AS SELECT * FROM site_registry.site_metrics;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_metrics TO api_runtime;
CREATE VIEW directory.site_metric_events WITH (security_invoker=true) AS SELECT * FROM site_registry.site_metric_events;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_metric_events TO api_runtime;
CREATE VIEW directory.site_feeds WITH (security_invoker=true) AS SELECT * FROM blog.site_feeds;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_feeds TO api_runtime;
CREATE VIEW directory.site_icons WITH (security_invoker=true) AS SELECT * FROM blog.site_icons;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_icons TO api_runtime;
CREATE VIEW directory.site_resources WITH (security_invoker=true) AS SELECT * FROM blog.site_resources;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_resources TO api_runtime;
CREATE VIEW directory.site_software_components WITH (security_invoker=true) AS SELECT * FROM blog.site_software_components;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_software_components TO api_runtime;
CREATE VIEW directory.site_tags WITH (security_invoker=true) AS SELECT * FROM blog.site_tags;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_tags TO api_runtime;
CREATE VIEW directory.site_audits WITH (security_invoker=true) AS SELECT * FROM site_review.site_audits;
GRANT SELECT,INSERT,UPDATE ON directory.site_audits TO api_runtime;
CREATE VIEW directory.site_changes WITH (security_invoker=true) AS SELECT * FROM site_review.site_changes;
GRANT SELECT,INSERT ON directory.site_changes TO api_runtime;
CREATE VIEW directory.site_annotation_history WITH (security_invoker=true) AS SELECT * FROM site_review.site_annotation_history;
GRANT SELECT,INSERT ON directory.site_annotation_history TO api_runtime;
CREATE VIEW directory.site_claims WITH (security_invoker=true) AS SELECT * FROM site_relations.site_claims;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_claims TO api_runtime;
CREATE VIEW directory.site_claim_attachments WITH (security_invoker=true) AS SELECT * FROM site_relations.site_claim_attachments;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_claim_attachments TO api_runtime;
CREATE VIEW directory.site_ownerships WITH (security_invoker=true) AS SELECT * FROM site_relations.site_ownerships;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_ownerships TO api_runtime;
CREATE VIEW directory.site_ownership_events WITH (security_invoker=true) AS SELECT * FROM site_relations.site_ownership_events;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_ownership_events TO api_runtime;
CREATE VIEW directory.owner_friend_link_requests WITH (security_invoker=true) AS SELECT * FROM site_relations.owner_friend_link_requests;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.owner_friend_link_requests TO api_runtime;
CREATE VIEW directory.site_monitoring_rounds WITH (security_invoker=true) AS SELECT * FROM monitoring.site_monitoring_rounds;
GRANT SELECT,INSERT,UPDATE,DELETE ON directory.site_monitoring_rounds TO api_runtime;

-- Rewrite late-bound stored function references after moving their tables.
-- Frozen backup inventories are deliberately excluded and remain byte-for-byte historical.
-- +goose StatementBegin
DO $rewrite$
DECLARE f record; definition text; mapping record;
BEGIN
 FOR f IN SELECT p.oid FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
  WHERE n.nspname IN ('directory','identity','content','operations','runtime_cache')
    AND p.prokind='f' AND p.proname NOT LIKE 'backup_%'
 LOOP
  definition:=pg_get_functiondef(f.oid);
  IF f.oid='directory.upgrade_annotation_history()'::regprocedure THEN
   definition:=replace(definition,'directory.sites','site_registry.sites');
  END IF;
  FOR mapping IN SELECT * FROM (VALUES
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

-- The original function argument followed the moved parent type. Recreate it
-- against the complete API profile for snapshot capture.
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
            'visibility', p_site.visibility,
            'tag_cascade_id', COALESCE(p_site.tag_cascade_id::text, ''),
            'tags', COALESCE((
                SELECT jsonb_agg(jsonb_build_object(
                    'id', tag.id, 'name', tag.name, 'description', tag.description, 'role', assignment.role,
                    'level', assignment.level, 'parent_id', COALESCE(assignment.parent_id::text, '')
                ) ORDER BY assignment.level, assignment.role, assignment.position, tag.id)
                  FROM (
                    SELECT level1_tag_id AS tag_id, 'PRIMARY' AS role, 1 AS level, 0 AS position, NULL::uuid AS parent_id
                      FROM taxonomy.tag_cascades WHERE id = p_site.tag_cascade_id
                    UNION ALL
                    SELECT level2_tag_id, 'SECONDARY', 2, 0, level1_tag_id
                      FROM taxonomy.tag_cascades WHERE id = p_site.tag_cascade_id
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
            (SELECT jsonb_agg(to_jsonb(link)) FROM directory.annotation_outgoing_links(p_site.id) AS link), 'OUTGOING'
        ),
        'incoming', directory.merge_annotation_reference_links(
            p_site.non_blog_reference->'incoming',
            (SELECT jsonb_agg(to_jsonb(link)) FROM directory.annotation_incoming_links(p_site.normalized_host) AS link), 'INCOMING'
        )
    );
$$;
-- +goose StatementEnd


COMMENT ON FUNCTION directory.capture_non_blog_reference(directory.sites) IS 'Captures the complete profile and both friend directions before detaching a blog child.';
REVOKE ALL ON FUNCTION directory.capture_non_blog_reference(directory.sites) FROM PUBLIC;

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
CREATE FUNCTION site_registry.write_site_profile() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE parent site_registry.sites; original_profile jsonb:=to_jsonb(NEW); restoring boolean := directory.backup_restore_is_active();
BEGIN
 IF NEW.tag_cascade_id IS NULL THEN
  SELECT id INTO NEW.tag_cascade_id FROM taxonomy.tag_cascades WHERE scope='SITE' AND taxonomy_key='other/topic-other-other';
 END IF;
 IF NEW.blog_status<>'BLOG' THEN NEW.basic_annotated:=false; NEW.friends_annotated:=false; END IF;
 IF TG_OP='UPDATE' AND NOT restoring THEN
  IF OLD.blog_status IN ('BLOG','URL_INVALID') AND NEW.blog_status<>'BLOG' AND OLD.blog_status<>NEW.blog_status THEN
   PERFORM directory.lock_friend_graph_write();
   INSERT INTO site_review.profile_snapshots(site_id,profile)
    VALUES(OLD.id,to_jsonb(OLD)||jsonb_build_object('recovery',directory.capture_non_blog_reference(OLD)));
   -- Invalid URLs retain existing links for reclassification and undo, but cannot add links.
   IF NEW.blog_status<>'URL_INVALID' THEN
    NEW.non_blog_reference:=directory.capture_non_blog_reference(OLD);
    PERFORM directory.purge_site_friend_edges(OLD.id);
   END IF;
  END IF;
  IF ROW(NEW.name,NEW.summary,NEW.tag_cascade_id,NEW.is_ai_operated) IS DISTINCT FROM ROW(OLD.name,OLD.summary,OLD.tag_cascade_id,OLD.is_ai_operated) THEN
   NEW.revision:=OLD.revision+1;
  END IF;
 END IF;
 IF TG_OP='INSERT' THEN
  INSERT INTO site_registry.sites(id,short_id,custom_id,scheme,normalized_host,base_path,access_scope,visibility,visibility_reason,revision,joined_at,updated_at,blog_status,status,monitoring_generation,last_checked_at,basic_annotated,friends_annotated,non_blog_reference,removal_cycle)
  VALUES(NEW.id,NEW.short_id,NEW.custom_id,NEW.scheme,NEW.normalized_host,NEW.base_path,NEW.access_scope,NEW.visibility,NEW.visibility_reason,NEW.revision,NEW.joined_at,NEW.updated_at,NEW.blog_status,NEW.status,NEW.monitoring_generation,NEW.last_checked_at,NEW.basic_annotated,NEW.friends_annotated,NEW.non_blog_reference,NEW.removal_cycle)
  RETURNING * INTO parent;
 ELSE
  UPDATE site_registry.sites SET short_id=NEW.short_id,custom_id=NEW.custom_id,scheme=NEW.scheme,normalized_host=NEW.normalized_host,base_path=NEW.base_path,access_scope=NEW.access_scope,visibility=NEW.visibility,visibility_reason=NEW.visibility_reason,revision=NEW.revision,joined_at=NEW.joined_at,updated_at=NEW.updated_at,blog_status=NEW.blog_status,status=NEW.status,monitoring_generation=NEW.monitoring_generation,last_checked_at=NEW.last_checked_at,basic_annotated=NEW.basic_annotated,friends_annotated=NEW.friends_annotated,non_blog_reference=NEW.non_blog_reference,removal_cycle=NEW.removal_cycle
  WHERE id=OLD.id AND revision=OLD.revision RETURNING * INTO parent;
  IF NOT FOUND THEN RETURN NULL; END IF;
 END IF;
 NEW.id:=parent.id; NEW.revision:=parent.revision; NEW.updated_at:=parent.updated_at; NEW.removal_cycle:=parent.removal_cycle;
 NEW.access_scope:=parent.access_scope; NEW.status:=parent.status; NEW.monitoring_generation:=parent.monitoring_generation; NEW.last_checked_at:=parent.last_checked_at;
 IF NEW.blog_status='BLOG' THEN
  UPDATE blog.blogs SET name=NEW.name,summary=NEW.summary,tag_cascade_id=NEW.tag_cascade_id,is_ai_operated=NEW.is_ai_operated WHERE id=NEW.id;
  IF NOT FOUND THEN
   INSERT INTO blog.blogs(id,name,summary,tag_cascade_id,is_ai_operated)
   VALUES(NEW.id,NEW.name,NEW.summary,NEW.tag_cascade_id,NEW.is_ai_operated);
  END IF;
 ELSE
  DELETE FROM blog.blogs WHERE id=NEW.id;
  IF TG_OP='INSERT' OR ROW(NEW.name,NEW.summary,NEW.tag_cascade_id,NEW.is_ai_operated) IS DISTINCT FROM ROW(OLD.name,OLD.summary,OLD.tag_cascade_id,OLD.is_ai_operated) THEN
   INSERT INTO site_review.profile_snapshots(site_id,profile) VALUES(NEW.id,CASE WHEN restoring THEN original_profile ELSE to_jsonb(NEW) END);
  END IF;
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER sites_write_profile INSTEAD OF INSERT OR UPDATE ON directory.sites
 FOR EACH ROW EXECUTE FUNCTION site_registry.write_site_profile();
COMMENT ON FUNCTION site_registry.write_site_profile() IS 'Atomically writes shared URL identity and eligible blog profile while preserving recovery evidence.';
COMMENT ON TRIGGER sites_write_profile ON directory.sites IS 'Maintains the stable API projection over separately owned records.';
REVOKE ALL ON FUNCTION site_registry.write_site_profile() FROM PUBLIC;

-- +goose StatementBegin
DO $comments$
DECLARE item record; source_table text;
BEGIN
 FOR item IN SELECT c.relname,c.oid FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='directory' AND c.relkind='v' LOOP
  SELECT n.nspname||'.'||c.relname INTO source_table FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
   WHERE c.relname=item.relname AND n.nspname IN ('site_registry','blog','taxonomy','site_review','site_relations','monitoring') AND c.relkind='r';
  IF source_table IS NOT NULL THEN
   EXECUTE format('COMMENT ON VIEW directory.%I IS %L',item.relname,'Compatibility projection of '||source_table||'.');
   FOR item IN SELECT a.attname,coalesce(col_description(source_table::regclass,a.attnum),'Historical blog profile field.') AS description
    FROM pg_attribute a WHERE a.attrelid=source_table::regclass AND a.attnum>0 AND NOT a.attisdropped LOOP
    EXECUTE format('COMMENT ON COLUMN directory.%I.%I IS %L',split_part(source_table,'.',2),item.attname,item.description);
   END LOOP;
  END IF;
 END LOOP;
END $comments$;
-- +goose StatementEnd
COMMENT ON COLUMN directory.sites.name IS 'Current blog profile or archived review value.'; -- Current blog profile or archived review value.
COMMENT ON COLUMN directory.sites.summary IS 'Current blog profile or archived review value.'; -- Current blog profile or archived review value.
COMMENT ON COLUMN directory.sites.tag_cascade_id IS 'Current blog profile or archived review value.'; -- Current blog profile or archived review value.
COMMENT ON COLUMN directory.sites.is_ai_operated IS 'Current blog profile or archived review value.'; -- Current blog profile or archived review value.

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backfill_annotation_stages() RETURNS void
LANGUAGE plpgsql SET search_path TO 'pg_catalog'
AS $$
BEGIN
    UPDATE directory.sites AS site SET basic_annotated = true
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
        SELECT FROM directory.sites AS site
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
        SELECT FROM directory.sites WHERE blog_status <> 'BLOG'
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
 INSERT INTO site_review.profile_snapshots(site_id,profile)
 SELECT s.id,to_jsonb(s)||jsonb_build_object('recovery',directory.capture_non_blog_reference(s)) FROM directory.sites s WHERE blog_status NOT IN ('BLOG','URL_INVALID');
 UPDATE site_registry.sites s SET non_blog_reference=(
  SELECT p.profile->'recovery' FROM site_review.profile_snapshots p
  WHERE p.site_id=s.id AND p.profile ? 'recovery' ORDER BY p.captured_at DESC,p.id DESC LIMIT 1
 ),friends_annotated=false,basic_annotated=false WHERE s.blog_status NOT IN ('BLOG','URL_INVALID');
 PERFORM directory.purge_site_friend_edges(id) FROM site_registry.sites WHERE blog_status NOT IN ('BLOG','URL_INVALID');
 UPDATE runtime_cache.public_graph_revision SET revision=revision+1 WHERE singleton;
END $$;
-- +goose StatementEnd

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
      FROM directory.sites WHERE id = NEW.source_site_id AND blog_status = 'BLOG' AND visibility <> 'REMOVED' FOR UPDATE;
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
DECLARE source directory.sites; target directory.sites; evidence jsonb; outgoing jsonb; incoming jsonb;
BEGIN
 SELECT * INTO STRICT source FROM directory.sites WHERE id=p_source FOR UPDATE;
 SELECT * INTO STRICT target FROM directory.sites WHERE normalized_host=p_host FOR UPDATE;
 IF p_url <> target.scheme||'://'||target.normalized_host||target.base_path OR source.id=target.id OR p_status NOT IN ('ACTIVE','INACTIVE') THEN
  RAISE EXCEPTION 'invalid imported friend endpoint' USING ERRCODE='23514';
 END IF;
 IF source.blog_status='BLOG' AND target.blog_status='BLOG' THEN
  PERFORM directory.upsert_registered_friend_link(p_source,p_url,p_host,p_status);
  RETURN;
 END IF;
 outgoing:=jsonb_build_array(jsonb_build_object('target_host',p_host,'target_url',p_url,'link_status',p_status,
  'target_site',jsonb_build_object('short_id',target.short_id,'name',target.name,'summary',target.summary,'url',p_url,'blog_status',target.blog_status)));
 evidence:=coalesce(source.non_blog_reference,directory.capture_non_blog_reference(source));
 evidence:=jsonb_set(evidence,'{outgoing}',directory.merge_annotation_reference_links(evidence->'outgoing',outgoing,'OUTGOING'));
 INSERT INTO site_review.profile_snapshots(site_id,profile) VALUES(source.id,to_jsonb(source)||jsonb_build_object('recovery',evidence));
 UPDATE site_registry.sites SET non_blog_reference=evidence WHERE id=source.id;
 incoming:=jsonb_build_array(jsonb_build_object('source_short_id',source.short_id,'source_name',source.name,'source_summary',source.summary,
  'source_blog_status',source.blog_status,'source_url',source.scheme||'://'||source.normalized_host||source.base_path,'link_status',p_status));
 evidence:=coalesce(target.non_blog_reference,directory.capture_non_blog_reference(target));
 evidence:=jsonb_set(evidence,'{incoming}',directory.merge_annotation_reference_links(evidence->'incoming',incoming,'INCOMING'));
 INSERT INTO site_review.profile_snapshots(site_id,profile) VALUES(target.id,to_jsonb(target)||jsonb_build_object('recovery',evidence));
 UPDATE site_registry.sites SET non_blog_reference=evidence WHERE id=target.id;
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION site_relations.record_import_friend_link(uuid,text,text,text) IS 'Imports eligible graph edges and retains other relationships as immutable review evidence.';
REVOKE ALL ON FUNCTION site_relations.record_import_friend_link(uuid,text,text,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION site_relations.record_import_friend_link(uuid,text,text,text) TO api_runtime;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'The URL registry split is forward-only; restore the previous database backup.'; END $$;
-- +goose StatementEnd
