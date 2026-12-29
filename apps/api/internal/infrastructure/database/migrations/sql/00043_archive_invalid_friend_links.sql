-- +goose Up
-- Capture the profile while the blog membership and graph are both still present.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.reconcile_site_annotation() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE evidence jsonb;
BEGIN
 IF NEW.blog_status<>'BLOG' THEN
  NEW.basic_annotated:=false;
  NEW.friends_annotated:=false;
 END IF;
 IF OLD.blog_status='BLOG' AND NEW.blog_status<>'BLOG' THEN
  PERFORM directory.lock_friend_graph_write();
  evidence:=directory.capture_non_blog_reference(OLD);
  INSERT INTO site_review.profile_snapshots(site_id,profile)
    VALUES(OLD.id,to_jsonb(OLD)||site_review.last_profile(OLD.id)||jsonb_build_object('recovery',evidence));
  NEW.non_blog_reference:=evidence;
  PERFORM directory.purge_site_friend_edges(OLD.id);
  DELETE FROM blog.blogs WHERE id=OLD.id;
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
COMMENT ON TRIGGER sites_reconcile_annotation ON site_registry.sites IS 'Archive both directions of friend links and detach the blog profile whenever a site leaves BLOG.';

-- Older invalidations left relationships in AGE and the original profile in recovery.
-- Capture every endpoint before purging any edges, including invalid-to-invalid links.
-- +goose StatementBegin
CREATE FUNCTION directory.archive_invalid_friend_links() RETURNS void
LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
 PERFORM directory.lock_friend_graph_write();
 WITH candidates AS MATERIALIZED (
   SELECT s.id, history.recovery, directory.capture_non_blog_reference(s) AS current_links
   FROM site_registry.sites s
   LEFT JOIN LATERAL (
     SELECT profile->'recovery' AS recovery
     FROM site_review.profile_snapshots
     WHERE site_id=s.id AND profile ? 'recovery'
     ORDER BY captured_at DESC,id DESC LIMIT 1
   ) history ON true
   WHERE s.blog_status='URL_INVALID'
     AND ((history.recovery IS NOT NULL AND history.recovery IS DISTINCT FROM s.non_blog_reference)
          OR EXISTS (SELECT FROM directory.list_recorded_friend_links(s.id))
          OR EXISTS (SELECT FROM directory.list_recorded_incoming_links(s.normalized_host)))
 ), archived AS (
   UPDATE site_registry.sites s
   SET non_blog_reference=CASE WHEN c.recovery IS NULL THEN c.current_links ELSE
         c.recovery || jsonb_build_object(
           'outgoing',directory.merge_annotation_reference_links(c.recovery->'outgoing',c.current_links->'outgoing','OUTGOING'),
           'incoming',directory.merge_annotation_reference_links(c.recovery->'incoming',c.current_links->'incoming','INCOMING'))
       END
   FROM candidates c WHERE s.id=c.id
   RETURNING s.*,c.recovery AS previous
 )
 INSERT INTO site_review.profile_snapshots(site_id,profile)
 SELECT id,(to_jsonb(a)-'previous'-'non_blog_reference') || coalesce(site_review.last_profile(id),'{}'::jsonb)
        || jsonb_build_object('recovery',non_blog_reference)
 FROM archived a WHERE previous IS DISTINCT FROM non_blog_reference;

 PERFORM directory.purge_site_friend_edges(s.id)
 FROM site_registry.sites s WHERE s.blog_status='URL_INVALID'
   AND (EXISTS (SELECT FROM directory.list_recorded_friend_links(s.id))
        OR EXISTS (SELECT FROM directory.list_recorded_incoming_links(s.normalized_host)));
 UPDATE runtime_cache.public_graph_revision SET revision=revision+1 WHERE singleton;
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.archive_invalid_friend_links() IS 'Expose invalid URL recovery evidence and migrate retained AGE links during upgrades and validated restores.';
REVOKE ALL ON FUNCTION directory.archive_invalid_friend_links() FROM PUBLIC, api_runtime;

-- Normalize the stored representation without changing content revisions.
ALTER TABLE site_registry.sites DISABLE TRIGGER sites_touch_site;
SELECT directory.archive_invalid_friend_links();
SET CONSTRAINTS ALL IMMEDIATE;
ALTER TABLE site_registry.sites ENABLE TRIGGER sites_touch_site;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.check_non_blog_graph() RETURNS void
LANGUAGE plpgsql SET search_path TO 'pg_catalog'
AS $$
BEGIN
    IF EXISTS (
        SELECT FROM site_registry.sites AS site
         WHERE site.blog_status<>'BLOG'
           AND (EXISTS (SELECT FROM directory.list_recorded_friend_links(site.id))
                OR EXISTS (SELECT FROM directory.list_recorded_incoming_links(site.normalized_host)))
    ) THEN
        RAISE EXCEPTION 'non-blog site has friend edges' USING ERRCODE = '23514';
    END IF;
END;
$$;
-- +goose StatementEnd
SELECT directory.check_non_blog_graph();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_finish(p_schema_version integer) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    IF p_schema_version IS NULL OR p_schema_version NOT BETWEEN 3 AND 16 THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;
    -- Validate all source vertices and edges before any legacy normalization.
    IF NOT directory.backup_restore_is_active() THEN RAISE EXCEPTION 'restore not active'; END IF;
    UPDATE pg_temp.heyblog_restore_guard SET checked=true;
    PERFORM directory.backup_restore_finish();
    SET CONSTRAINTS ALL DEFERRED;
    IF p_schema_version < 7 THEN
        UPDATE site_registry.sites AS site SET blog_status = 'BLOG'
        WHERE site.blog_status = 'UNREVIEWED' AND EXISTS (
            SELECT FROM site_review.site_audits AS audit WHERE audit.site_id = site.id
              AND audit.status = 'APPROVED' AND audit.action IN ('CREATE', 'UPDATE')
        );
        INSERT INTO blog.blogs(id,name,summary,tag_cascade_id,is_ai_operated)
          SELECT s.id,b.name,b.summary,b.tag_cascade_id,b.is_ai_operated
          FROM site_registry.sites s CROSS JOIN LATERAL jsonb_populate_record(NULL::blog.blogs,site_review.last_profile(s.id)) b
          WHERE s.blog_status='BLOG' AND NOT EXISTS(SELECT FROM blog.blogs WHERE id=s.id);
    END IF;
    IF p_schema_version < 10 THEN
        PERFORM directory.backfill_annotation_stages();
    END IF;
    IF p_schema_version BETWEEN 10 AND 13 THEN
        SET CONSTRAINTS ALL IMMEDIATE;
        PERFORM directory.upgrade_annotation_history();
        SET CONSTRAINTS ALL DEFERRED;
    END IF;
    IF p_schema_version < 15 THEN
        PERFORM directory.archive_and_purge_legacy_non_blogs();
    ELSIF EXISTS (
        -- Reject invalid current-format edges before pruning an invalid URL
        -- that might share an edge with another excluded classification.
        SELECT FROM pg_temp.heyblog_restore_graph_edges e
        JOIN site_registry.sites s ON s.normalized_host IN (e.source_host,e.target_host)
        WHERE s.blog_status NOT IN ('BLOG','URL_INVALID')
    ) THEN
        RAISE EXCEPTION 'non-blog site has friend edges' USING ERRCODE='23514';
    END IF;
    PERFORM directory.archive_invalid_friend_links();
    PERFORM directory.check_non_blog_graph();
    PERFORM directory.reconcile_site_control();
    SET CONSTRAINTS ALL IMMEDIATE;
    DELETE FROM pg_temp.heyblog_restore_guard;
END $$;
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
 -- Undoing an exclusion restores the profile only. The annotation editor
 -- must re-check each archived target before rebuilding a relationship.
 IF prior #>> '{profile,blog_status}'='BLOG' AND live #>> '{profile,blog_status}'<>'BLOG' THEN
    prior:=jsonb_set(prior,'{profile,non_blog_reference}',live #> '{profile,non_blog_reference}');
    prior:=jsonb_set(prior,'{profile,friends_annotated}','false') || '{"outgoing":null,"incoming":null}'::jsonb;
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
DO $$ BEGIN RAISE EXCEPTION 'Cannot reconstruct unreviewed graph edges during downgrade. Restore a pre-migration backup.'; END $$;
-- +goose StatementEnd
