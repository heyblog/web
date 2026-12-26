-- +goose Up

SELECT directory.backup_check_schema();

-- +goose StatementBegin
DO $freeze$
DECLARE inventory text;
BEGIN
    SELECT string_agg(format('(%L::text,%L::text,%L::text)', dataset, column_name, type_name), ',' ORDER BY dataset, column_name)
    INTO inventory FROM directory.backup_columns();
    EXECUTE 'CREATE FUNCTION directory.backup_schema13_columns() RETURNS TABLE(dataset text,column_name text,type_name text)
        LANGUAGE sql IMMUTABLE SET search_path TO pg_catalog AS ' || quote_literal('VALUES ' || inventory);
END $freeze$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.backup_schema13_columns() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_schema13_columns() TO api_runtime;
COMMENT ON FUNCTION directory.backup_schema13_columns() IS 'Frozen inventory before the URL classification migration.';

ALTER TABLE directory.sites DROP CONSTRAINT sites_blog_status_check;
ALTER TABLE directory.sites ADD CONSTRAINT sites_blog_status_check
    CHECK (blog_status IN ('UNREVIEWED', 'BLOG', 'HYBRID', 'NON_BLOG', 'URL_INVALID'));
COMMENT ON COLUMN directory.sites.blog_status IS 'Manual site classification, including invalid URLs, independent of monitoring.'; -- Manual site classification, including invalid URLs, independent of monitoring.

-- Full profiles also occur inside the undo ledger and archived non-blog references.
-- +goose StatementBegin
CREATE FUNCTION directory.upgrade_annotation_profile(profile jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE STRICT SET search_path TO pg_catalog AS $$
    SELECT (profile - 'url_invalid') ||
        CASE WHEN profile->'url_invalid' = 'true'::jsonb THEN
            '{"blog_status":"URL_INVALID"}'::jsonb ||
            CASE WHEN profile ? 'basic_annotated' THEN '{"basic_annotated":false}'::jsonb ELSE '{}'::jsonb END ||
            CASE WHEN profile ? 'friends_annotated' THEN '{"friends_annotated":false}'::jsonb ELSE '{}'::jsonb END
        ELSE '{}'::jsonb END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.upgrade_annotation_profile(jsonb) FROM PUBLIC;
COMMENT ON FUNCTION directory.upgrade_annotation_profile(jsonb) IS 'Converts one legacy profile without adding absent stage fields.';

-- +goose StatementBegin
CREATE FUNCTION directory.upgrade_annotation_state(state jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE STRICT SET search_path TO pg_catalog AS $$
DECLARE profile jsonb := state->'profile';
BEGIN
    IF jsonb_typeof(profile) IS DISTINCT FROM 'object' THEN RETURN state; END IF;
    IF profile #> '{non_blog_reference,site,url_invalid}' IS NOT NULL THEN
        profile := jsonb_set(profile, '{non_blog_reference,site}',
            directory.upgrade_annotation_profile(profile #> '{non_blog_reference,site}'));
    END IF;
    RETURN jsonb_set(state, '{profile}', directory.upgrade_annotation_profile(profile));
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.upgrade_annotation_state(jsonb) FROM PUBLIC;
COMMENT ON FUNCTION directory.upgrade_annotation_state(jsonb) IS 'Keeps ledger profiles and embedded references comparable for undo.';

-- +goose StatementBegin
CREATE FUNCTION directory.upgrade_annotation_history() RETURNS void
LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    -- Diffs omit unchanged fields. Use the exact ledger side where available,
    -- otherwise carry classifications through adjacent revisions of this site.
    WITH sides AS (
        SELECT h.id, h.site_id, h.site_revision, v.is_after, v.diff,
               COALESCE(v.profile->>'blog_status', v.diff->>'blog_status',
                   CASE WHEN v.diff->'quick_annotated' = 'false'::jsonb THEN 'UNREVIEWED' END) AS status,
               COALESCE(v.profile->>'url_invalid', v.diff->>'url_invalid') AS invalid
        FROM directory.site_annotation_history h
        LEFT JOIN directory.site_changes c ON c.site_id=h.site_id AND c.site_revision=h.site_revision
            AND CASE
                WHEN h.source='ANNOTATION' THEN c.kind='ANNOTATION'
                WHEN h.source='AUDIT' THEN c.audit_id=h.site_audit_id
                ELSE false
            END
        CROSS JOIN LATERAL (VALUES (false,h.before_snapshot,c.before_state->'profile'),
                                   (true,h.after_snapshot,c.after_state->'profile')) v(is_after,diff,profile)
        WHERE h.before_snapshot ?| ARRAY['blog_status','url_invalid']
           OR h.after_snapshot ?| ARRAY['blog_status','url_invalid']
    ), runs AS (
        SELECT *, count(status) OVER forward AS prev_status, count(status) OVER backward AS next_status,
                  count(invalid) OVER forward AS prev_invalid
        FROM sides
        WINDOW forward AS (PARTITION BY site_id ORDER BY site_revision,is_after),
               backward AS (PARTITION BY site_id ORDER BY site_revision DESC,is_after DESC)
    ), resolved AS (
        SELECT r.*, coalesce(max(r.status) OVER (PARTITION BY site_id,prev_status),
                             max(r.status) OVER (PARTITION BY site_id,next_status),
                             nullif(s.blog_status,'URL_INVALID')) AS classification,
               max(invalid) OVER (PARTITION BY site_id,prev_invalid) AS marked
        FROM runs r JOIN directory.sites s ON s.id=r.site_id
    ), converted AS (
        SELECT id,is_after,
            CASE WHEN marked='true' THEN directory.upgrade_annotation_profile(diff || '{"url_invalid":true}'::jsonb)
                 WHEN diff ? 'url_invalid' AND classification IS NOT NULL
                     THEN (diff - 'url_invalid') || jsonb_build_object('blog_status',classification)
                 ELSE diff - 'url_invalid' END AS snapshot
        FROM resolved
    )
    UPDATE directory.site_annotation_history h SET before_snapshot=b.snapshot, after_snapshot=a.snapshot
    FROM converted b JOIN converted a ON a.id=b.id AND a.is_after
    WHERE h.id=b.id AND NOT b.is_after
      AND (h.before_snapshot,h.after_snapshot) IS DISTINCT FROM (b.snapshot,a.snapshot);

    UPDATE directory.site_changes
       SET before_state=directory.upgrade_annotation_state(before_state),
           after_state=directory.upgrade_annotation_state(after_state)
     WHERE before_state->'profile' ? 'url_invalid' OR after_state->'profile' ? 'url_invalid';

    ALTER TABLE directory.sites DISABLE TRIGGER sites_touch_site;
    UPDATE directory.sites
       SET non_blog_reference=jsonb_set(non_blog_reference,'{site}',
           directory.upgrade_annotation_profile(non_blog_reference->'site'))
     WHERE non_blog_reference->'site' ? 'url_invalid';
    ALTER TABLE directory.sites ENABLE TRIGGER sites_touch_site;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.upgrade_annotation_history() FROM PUBLIC;
COMMENT ON FUNCTION directory.upgrade_annotation_history() IS 'Migrates legacy annotation diffs, site change snapshots and archived references during upgrade or restore.';

SELECT directory.upgrade_annotation_history();

-- Reclassification resets ineligible stages through the existing trigger.
-- Only NON_BLOG transitions remove graph edges.
ALTER TABLE directory.sites DISABLE TRIGGER sites_touch_site;
UPDATE directory.sites SET blog_status='URL_INVALID' WHERE url_invalid;
ALTER TABLE directory.sites ENABLE TRIGGER sites_touch_site;
ALTER TABLE directory.sites DROP COLUMN url_invalid;
DROP FUNCTION directory.annotation_stage_complete(text,text,boolean,boolean,boolean);

-- +goose StatementBegin
CREATE FUNCTION directory.annotation_stage_complete(
    p_mode text, p_status text, p_basic boolean, p_friends boolean
) RETURNS boolean LANGUAGE sql IMMUTABLE
AS $$
    SELECT CASE p_mode
        WHEN 'quick' THEN p_status <> 'UNREVIEWED'
        WHEN 'basic' THEN CASE WHEN p_status = 'BLOG' THEN p_basic END
        WHEN 'friends' THEN CASE WHEN p_status IN ('BLOG', 'HYBRID') THEN p_friends END
    END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.annotation_stage_complete(text, text, boolean, boolean) IS 'Returns annotation completion for an eligible stage, or null for an ineligible site.';
REVOKE ALL ON FUNCTION directory.annotation_stage_complete(text, text, boolean, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.annotation_stage_complete(text, text, boolean, boolean) TO api_runtime;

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

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.site_change_state(p_site uuid) RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog AS $$
 SELECT jsonb_build_object(
    'profile', jsonb_build_object('name',s.name,'scheme',s.scheme,'normalized_host',s.normalized_host,
        'base_path',s.base_path,'summary',s.summary,'is_ai_operated',s.is_ai_operated,'visibility',s.visibility,'visibility_reason',s.visibility_reason,
        'tag_cascade_id',s.tag_cascade_id,'blog_status',s.blog_status,
        'basic_annotated',s.basic_annotated,'friends_annotated',s.friends_annotated,'non_blog_reference',s.non_blog_reference),
    'tags',(SELECT jsonb_agg(to_jsonb(t) ORDER BY tag_id) FROM directory.site_tags t WHERE site_id=s.id),
    'components',(SELECT jsonb_agg(to_jsonb(c)-'identified_by' ORDER BY component_id,role) FROM directory.site_software_components c WHERE site_id=s.id),
    'feeds',(SELECT jsonb_agg(to_jsonb(f)-'updated_at' ORDER BY id) FROM directory.site_feeds f WHERE site_id=s.id),
    'resources',(SELECT jsonb_agg(to_jsonb(r) ORDER BY id) FROM directory.site_resources r WHERE site_id=s.id),
    'outgoing',(SELECT jsonb_agg(to_jsonb(o)-'is_reciprocal' ORDER BY target_host) FROM directory.list_recorded_friend_links(s.id) o),
    'incoming',(SELECT jsonb_agg(to_jsonb(i) ORDER BY source_site_id) FROM directory.graph_incoming_links(s.normalized_host) i),
    'ownership',(SELECT jsonb_build_object('id',o.id,'address',o.address,'revision',o.revision,'claim',o.verified_claim_id)
                 FROM directory.site_ownerships o WHERE o.site_id=s.id))
 FROM directory.sites s WHERE s.id=p_site;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.revert_site_state(p_change uuid, p_actor uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE
 c directory.site_changes;
 profile directory.sites;
 edge jsonb;
 prior jsonb;
 live jsonb;
BEGIN
 SELECT * INTO STRICT c FROM directory.site_changes WHERE id=p_change;
 PERFORM 1 FROM directory.sites WHERE id=c.site_id FOR UPDATE;
 PERFORM directory.lock_friend_graph_write();
 live := directory.site_change_state(c.site_id);
 prior := c.before_state;
 IF c.kind NOT IN ('UPDATE','DELETE','RESTORE','ANNOTATION') OR prior IS NULL
    OR live IS DISTINCT FROM c.after_state OR live->'ownership'<>'null'::jsonb
    OR directory.site_blocker(c.site_id,live->'profile'->>'normalized_host')<>''
    OR EXISTS(SELECT FROM directory.site_changes WHERE reverts=c.id)
    OR EXISTS(SELECT FROM directory.site_changes n WHERE n.site_id=c.site_id AND n.id>c.id AND n.reverts IS NULL
              AND NOT EXISTS(SELECT FROM directory.site_changes u WHERE u.reverts=n.id)) THEN
    RAISE EXCEPTION 'operation no longer reversible' USING ERRCODE='23514',CONSTRAINT='site_revert_conflict';
 END IF;
 SELECT * INTO profile FROM jsonb_populate_record(NULL::directory.sites,prior->'profile');
 IF prior->'tags' IS DISTINCT FROM live->'tags' OR profile.tag_cascade_id IS DISTINCT FROM (live->'profile'->>'tag_cascade_id')::uuid THEN
    DELETE FROM directory.site_tags WHERE site_id=c.site_id;
 END IF;
 UPDATE directory.sites SET name=profile.name,scheme=profile.scheme,normalized_host=profile.normalized_host,base_path=profile.base_path,
    summary=profile.summary,is_ai_operated=profile.is_ai_operated,visibility=profile.visibility,visibility_reason=profile.visibility_reason,blog_status=profile.blog_status,
    basic_annotated=profile.basic_annotated,friends_annotated=profile.friends_annotated,
    non_blog_reference=profile.non_blog_reference,tag_cascade_id=profile.tag_cascade_id,revision=revision+1 WHERE id=c.site_id;
 IF prior->'tags' IS DISTINCT FROM live->'tags' OR profile.tag_cascade_id IS DISTINCT FROM (live->'profile'->>'tag_cascade_id')::uuid THEN
    INSERT INTO directory.site_tags SELECT * FROM jsonb_populate_recordset(NULL::directory.site_tags,NULLIF(prior->'tags','null')) WHERE site_id=c.site_id;
 END IF;
 IF prior->'components' IS DISTINCT FROM live->'components' THEN
    DELETE FROM directory.site_software_components WHERE site_id=c.site_id;
    INSERT INTO directory.site_software_components SELECT * FROM jsonb_populate_recordset(jsonb_populate_record(NULL::directory.site_software_components,jsonb_build_object('identified_by',p_actor)),NULLIF(prior->'components','null')) WHERE site_id=c.site_id;
 END IF;
 IF prior->'resources' IS DISTINCT FROM live->'resources' THEN
    DELETE FROM directory.site_resources WHERE site_id=c.site_id;
    INSERT INTO directory.site_resources SELECT * FROM jsonb_populate_recordset(NULL::directory.site_resources,NULLIF(prior->'resources','null')) WHERE site_id=c.site_id;
 END IF;
 IF prior->'feeds' IS DISTINCT FROM live->'feeds' THEN
    DELETE FROM directory.site_feeds f WHERE f.site_id=c.site_id AND NOT EXISTS
       (SELECT FROM jsonb_array_elements(NULLIF(prior->'feeds','null')) item WHERE item->>'id'=f.id::text AND item->>'url_key'=f.url_key);
    UPDATE directory.site_feeds SET is_default=false WHERE site_id=c.site_id AND is_default;
    INSERT INTO directory.site_feeds SELECT * FROM jsonb_populate_recordset(jsonb_populate_record(NULL::directory.site_feeds,jsonb_build_object('updated_at',now())),NULLIF(prior->'feeds','null')) WHERE site_id=c.site_id
    ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,format=EXCLUDED.format,is_enabled=EXCLUDED.is_enabled,is_default=EXCLUDED.is_default
      WHERE directory.site_feeds.site_id=c.site_id;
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

-- +goose StatementBegin
DO $migration$
DECLARE expected text;
BEGIN
    SELECT md5(string_agg(n.nspname || '.' || c.relname || ':' || a.attname || ':' || a.atttypid::regtype::text || ':' || a.attgenerated::text,
                          ',' ORDER BY n.nspname, c.relname, a.attnum)) INTO expected
      FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
      JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
     WHERE n.nspname IN ('identity', 'directory', 'content', 'operations') AND c.relkind IN ('r', 'p');

    EXECUTE format($definition$
        CREATE OR REPLACE FUNCTION directory.backup_check_schema() RETURNS void
        LANGUAGE plpgsql STABLE SET search_path TO pg_catalog AS $body$
        DECLARE signature text;
        BEGIN
            SELECT md5(string_agg(n.nspname || '.' || c.relname || ':' || a.attname || ':' || a.atttypid::regtype::text || ':' || a.attgenerated::text,
                                  ',' ORDER BY n.nspname, c.relname, a.attnum)) INTO signature
              FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
              JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
             WHERE n.nspname IN ('identity', 'directory', 'content', 'operations') AND c.relkind IN ('r', 'p');
            IF signature <> %L THEN RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023'; END IF;
        END $body$;
    $definition$, expected);
END $migration$;
-- +goose StatementEnd

ALTER FUNCTION directory.backup_restore_finish(integer) RENAME TO backup_restore_finish_v13;
REVOKE ALL ON FUNCTION directory.backup_restore_finish_v13(integer) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_finish(p_schema_version integer) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    IF p_schema_version IS NULL OR p_schema_version NOT BETWEEN 3 AND 14 THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;

    -- Verify full original graph coverage and flush FK events before adapting legacy data.
    PERFORM directory.backup_restore_finish_v13(LEAST(p_schema_version, 13));
    IF p_schema_version BETWEEN 10 AND 13 THEN
        PERFORM directory.upgrade_annotation_history();
    END IF;
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION directory.backup_restore_finish(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_restore_finish(integer) TO api_runtime;
COMMENT ON FUNCTION directory.backup_restore_finish(integer) IS 'Validates a restore and upgrades legacy URL classifications in annotation and site change history.';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade URL classifications; restore the previous database backup.'; END $$;
-- +goose StatementEnd
