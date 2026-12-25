-- +goose Up

-- +goose StatementBegin
DO $freeze$
DECLARE inventory text;
BEGIN
    SELECT string_agg(format('(%L::text,%L::text,%L::text)', dataset, column_name, type_name), ',' ORDER BY dataset, column_name)
    INTO inventory FROM directory.backup_columns();
    EXECUTE 'CREATE FUNCTION directory.backup_schema11_columns() RETURNS TABLE(dataset text,column_name text,type_name text)
        LANGUAGE sql IMMUTABLE SET search_path TO pg_catalog AS ' || quote_literal('VALUES ' || inventory);
END $freeze$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.backup_schema11_columns() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_schema11_columns() TO api_runtime;
COMMENT ON FUNCTION directory.backup_schema11_columns() IS 'Frozen inventory before the site change ledger.';

CREATE TABLE directory.site_changes (
    id uuid DEFAULT uuidv7() PRIMARY KEY, -- Time ordered change identifier.
    site_id uuid NOT NULL REFERENCES directory.sites(id), -- Affected site.
    actor_id uuid REFERENCES identity.users(id), -- Acting account, null for system actions or deleted accounts.
    kind text NOT NULL, -- Origin and action of the change.
    reason text NOT NULL, -- Operator reason or system event description.
    site_revision bigint NOT NULL, -- Committed site revision after this operation.
    before_state jsonb, -- Prior business data, null when there is no predecessor.
    after_state jsonb NOT NULL, -- Resulting business data, excluding monitoring and credentials.
    audit_id uuid REFERENCES directory.site_audits(id), -- Originating submission, if any.
    batch_id uuid, -- Shared taxonomy batch identity.
    reverts uuid UNIQUE, -- Compensated event; at most one compensation per operation.
    owner_id uuid REFERENCES identity.users(id), -- Former owner for a revocation or removal; never itself grants authority.
    created_at timestamptz NOT NULL DEFAULT clock_timestamp() -- Time recorded.
);
CREATE INDEX site_changes_recent ON directory.site_changes (site_id, id DESC);
GRANT SELECT, INSERT ON directory.site_changes TO api_runtime;
COMMENT ON TABLE directory.site_changes IS 'Append-only site business changes. Account deletion anonymizes structured principals.';
COMMENT ON COLUMN directory.site_changes.id IS 'Time ordered change identifier.';
COMMENT ON COLUMN directory.site_changes.site_id IS 'Affected site.';
COMMENT ON COLUMN directory.site_changes.actor_id IS 'Acting account, null for system actions or deleted accounts.';
COMMENT ON COLUMN directory.site_changes.kind IS 'Origin and action of the change.';
COMMENT ON COLUMN directory.site_changes.reason IS 'Operator reason or system event description.';
COMMENT ON COLUMN directory.site_changes.site_revision IS 'Committed site revision after this operation.';
COMMENT ON COLUMN directory.site_changes.before_state IS 'Prior business data, null when there is no predecessor.';
COMMENT ON COLUMN directory.site_changes.after_state IS 'Resulting business data, excluding monitoring and credentials.';
COMMENT ON COLUMN directory.site_changes.audit_id IS 'Originating submission, if any.';
COMMENT ON COLUMN directory.site_changes.batch_id IS 'Shared taxonomy batch identity.';
COMMENT ON COLUMN directory.site_changes.reverts IS 'Compensated event; at most one compensation per operation.';
COMMENT ON COLUMN directory.site_changes.owner_id IS 'Former owner for a revocation or removal; never itself grants authority.';
COMMENT ON COLUMN directory.site_changes.created_at IS 'Time recorded.';

-- +goose StatementBegin
CREATE FUNCTION directory.anonymize_site_changes() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    UPDATE directory.site_changes SET owner_id = NULL WHERE owner_id = NEW.id;
    UPDATE directory.site_changes SET actor_id = NULL WHERE actor_id = NEW.id;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER users_anonymize_site_changes AFTER UPDATE OF deleted_at ON identity.users
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION directory.anonymize_site_changes();
REVOKE ALL ON FUNCTION directory.anonymize_site_changes() FROM PUBLIC;
COMMENT ON FUNCTION directory.anonymize_site_changes() IS 'Drops account references on terminal deletion.';
COMMENT ON TRIGGER users_anonymize_site_changes ON identity.users IS 'Anonymizes site operations on terminal deletion.';

-- +goose StatementBegin
CREATE FUNCTION directory.site_change_state(p_site uuid) RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog AS $$
 SELECT jsonb_build_object(
    'profile', jsonb_build_object('name',s.name,'scheme',s.scheme,'normalized_host',s.normalized_host,
        'base_path',s.base_path,'summary',s.summary,'is_ai_operated',s.is_ai_operated,'visibility',s.visibility,'visibility_reason',s.visibility_reason,
        'tag_cascade_id',s.tag_cascade_id,'blog_status',s.blog_status,'url_invalid',s.url_invalid,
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
REVOKE ALL ON FUNCTION directory.site_change_state(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.site_change_state(uuid) TO api_runtime;
COMMENT ON FUNCTION directory.site_change_state(uuid) IS 'Site business aggregate for conflict checks and compensation, without monitoring or live proof material.';

-- +goose StatementBegin
CREATE FUNCTION directory.site_blocker(p_site uuid, p_host text) RETURNS text
LANGUAGE sql STABLE AS $$
 SELECT CASE WHEN EXISTS (SELECT FROM directory.site_audits a WHERE a.status='PENDING' AND
              (a.site_id=p_site OR (a.action='CREATE' AND a.proposed_snapshot->>'normalized_host'=p_host))) THEN 'pending'
             WHEN EXISTS (SELECT FROM directory.site_ownerships WHERE site_id=p_site) THEN 'owned'
             ELSE '' END
$$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.site_blocker(uuid,text) IS 'Single-site management protection, including host-matched pending creations.';

-- +goose StatementBegin
CREATE FUNCTION directory.former_site_owner(p_site uuid) RETURNS uuid
LANGUAGE sql STABLE AS $$
 SELECT CASE WHEN action='REVOKED' THEN user_id END FROM directory.site_ownership_events
 WHERE site_id=p_site ORDER BY created_at DESC,id DESC LIMIT 1
$$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.former_site_owner(uuid) IS 'Latest revoked owner, for requesting re-listing only.';

ALTER TABLE directory.site_audits
    ALTER COLUMN status SET DEFAULT 'PENDING', -- PENDING, APPROVED, REJECTED, or CLOSED by system after certification.
    ALTER COLUMN source_channel SET DEFAULT 'ANONYMOUS', -- Server assigned origin including owner removal and former owner restoration.
    DROP CONSTRAINT site_audits_status_check,
 DROP CONSTRAINT site_audits_review_state_check, DROP CONSTRAINT site_audits_source_channel_check,
 DROP CONSTRAINT site_audits_owner_context_check,
 ADD CONSTRAINT site_audits_status_check CHECK(status IN ('PENDING','APPROVED','REJECTED','CLOSED')),
 ADD CONSTRAINT site_audits_review_state_check CHECK(
   (status='PENDING' AND final_snapshot IS NULL AND reviewer_comment IS NULL AND reviewed_by IS NULL AND reviewed_at IS NULL)
   OR (status='APPROVED' AND final_snapshot IS NOT NULL AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL)
   OR (status IN ('REJECTED','CLOSED') AND final_snapshot IS NULL AND COALESCE(btrim(reviewer_comment),'')<>''
        AND (reviewed_by IS NULL)=(status='CLOSED') AND reviewed_at IS NOT NULL)),
 ADD CONSTRAINT site_audits_source_channel_check CHECK(source_channel IN ('ANONYMOUS','ACCOUNT_SUBMISSION','OWNER_UPDATE','OWNER_DELETE','FORMER_OWNER_RESTORE','OWNER_FRIEND_LINK')),
 ADD CONSTRAINT site_audits_owner_context_check CHECK(
   (source_channel IN ('ANONYMOUS','ACCOUNT_SUBMISSION','FORMER_OWNER_RESTORE') AND source_site_id IS NULL AND ownership_id IS NULL)
   OR (source_channel IN ('OWNER_UPDATE','OWNER_DELETE','OWNER_FRIEND_LINK') AND source_site_id IS NOT NULL AND ownership_id IS NOT NULL));
COMMENT ON COLUMN directory.site_audits.status IS 'PENDING, APPROVED, REJECTED, or CLOSED by system after certification.';
COMMENT ON COLUMN directory.site_audits.source_channel IS 'Server assigned origin including owner removal and former owner restoration.';

-- +goose StatementBegin
CREATE FUNCTION directory.retire_site_control(p_site uuid) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
 UPDATE directory.site_claims SET status='CANCELLED', reviewed_at=clock_timestamp()
 WHERE site_id=p_site AND (status='PENDING' OR (status='VERIFIED' AND consumed_at IS NULL));
 UPDATE directory.owner_friend_link_requests SET status='CANCELLED' WHERE source_site_id=p_site AND status='PENDING';
 INSERT INTO directory.site_ownership_events(site_id,user_id,action,reason)
 SELECT site_id,user_id,'REVOKED','站点已下架，自动撤销认证' FROM directory.site_ownerships WHERE site_id=p_site;
 DELETE FROM directory.site_ownerships WHERE site_id=p_site;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.retire_site_control(uuid) FROM PUBLIC;
COMMENT ON FUNCTION directory.retire_site_control(uuid) IS 'Invalidates claims and old control on formal removal only.';

-- +goose StatementBegin
CREATE FUNCTION directory.on_site_removal() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
 PERFORM directory.retire_site_control(NEW.id);
 RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.on_site_removal() FROM PUBLIC;
CREATE TRIGGER sites_retire_control AFTER UPDATE OF visibility ON directory.sites
FOR EACH ROW WHEN (NEW.visibility='REMOVED' AND OLD.visibility<>'REMOVED') EXECUTE FUNCTION directory.on_site_removal();
COMMENT ON FUNCTION directory.on_site_removal() IS 'Releases site control in the same transaction as archival.';
COMMENT ON TRIGGER sites_retire_control ON directory.sites IS 'Archive transitions revoke; annotation and restoration do not grant or revoke.';

CREATE TABLE runtime_cache.closed_audit_notices (
    audit_id uuid PRIMARY KEY, -- Committed closed submission; contact is read at delivery time.
    next_attempt timestamptz NOT NULL DEFAULT now(), -- Delivery lease expiry or scheduled retry.
    attempts integer NOT NULL DEFAULT 0 -- Number of bounded delivery attempts.
);
COMMENT ON TABLE runtime_cache.closed_audit_notices IS 'Transient delivery queue for system-closed submission emails.';
COMMENT ON COLUMN runtime_cache.closed_audit_notices.audit_id IS 'Committed closed submission; contact is read at delivery time.';
COMMENT ON COLUMN runtime_cache.closed_audit_notices.next_attempt IS 'Delivery lease expiry or scheduled retry.';
COMMENT ON COLUMN runtime_cache.closed_audit_notices.attempts IS 'Number of bounded delivery attempts.';
GRANT SELECT,UPDATE,DELETE ON runtime_cache.closed_audit_notices TO api_runtime;

-- +goose StatementBegin
CREATE FUNCTION directory.close_public_site_audits(p_site uuid) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
 WITH closed AS (UPDATE directory.site_audits a SET status='CLOSED', reviewed_at=clock_timestamp(), reviewer_comment='站点已完成站长认证，原申请已自动关闭。'
 WHERE a.status='PENDING' AND a.source_channel IN ('ANONYMOUS','ACCOUNT_SUBMISSION','FORMER_OWNER_RESTORE')
 AND (a.site_id=p_site OR (a.action='CREATE' AND a.proposed_snapshot->>'normalized_host'=
       (SELECT normalized_host FROM directory.sites WHERE id=p_site))) RETURNING id,notify_by_email)
 INSERT INTO runtime_cache.closed_audit_notices(audit_id) SELECT id FROM closed WHERE notify_by_email;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.close_public_site_audits(uuid) FROM PUBLIC;
COMMENT ON FUNCTION directory.close_public_site_audits(uuid) IS 'Preserves pending visitor evidence while releasing the single review slot.';

-- +goose StatementBegin
CREATE FUNCTION directory.on_site_certification() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
 IF NOT directory.backup_restore_is_active() THEN
   PERFORM directory.close_public_site_audits(NEW.site_id);
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.on_site_certification() FROM PUBLIC;
CREATE TRIGGER site_ownerships_close_audits AFTER INSERT ON directory.site_ownerships
FOR EACH ROW EXECUTE FUNCTION directory.on_site_certification();
COMMENT ON FUNCTION directory.on_site_certification() IS 'Closes outstanding public proposals on grant of ownership.';
COMMENT ON TRIGGER site_ownerships_close_audits ON directory.site_ownerships IS 'Certification takes priority over pending visitor changes.';

-- +goose StatementBegin
CREATE FUNCTION directory.reconcile_site_control() RETURNS void
LANGUAGE plpgsql AS $$
DECLARE target uuid;
BEGIN
 FOR target IN SELECT s.id FROM directory.sites s JOIN directory.site_ownerships o ON o.site_id=s.id WHERE s.visibility='REMOVED' LOOP
   INSERT INTO directory.site_changes(site_id,kind,reason,site_revision,owner_id,before_state,after_state)
   SELECT s.id,'AUTO_REVOKE','清理已下架站点的历史授权',s.revision,o.user_id,directory.site_change_state(s.id),directory.site_change_state(s.id)-'ownership'||'{"ownership":null}'::jsonb
   FROM directory.sites s JOIN directory.site_ownerships o ON o.site_id=s.id WHERE s.id=target;
   PERFORM directory.retire_site_control(target);
 END LOOP;
 FOR target IN SELECT site_id FROM directory.site_ownerships LOOP
   PERFORM directory.close_public_site_audits(target);
 END LOOP;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.reconcile_site_control() FROM PUBLIC;
COMMENT ON FUNCTION directory.reconcile_site_control() IS 'Reconciles legacy inactive ownership and visitor proposals on migration and restore.';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.apply_owner_audit_effects() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
    request_row directory.owner_friend_link_requests;
    owner_row directory.site_ownerships;
    target_row directory.sites;
    final_url text;
    v_source_key text;
    v_source_id uuid;
BEGIN
    IF OLD.source_channel IS DISTINCT FROM NEW.source_channel
       OR OLD.source_site_id IS DISTINCT FROM NEW.source_site_id
       OR OLD.ownership_id IS DISTINCT FROM NEW.ownership_id
       OR (OLD.submitter_user_id IS DISTINCT FROM NEW.submitter_user_id AND (NEW.submitter_user_id IS NOT NULL OR EXISTS (SELECT 1 FROM identity.users WHERE id = OLD.submitter_user_id AND deleted_at IS NULL))) THEN
        RAISE EXCEPTION 'audit provenance is immutable';
    END IF;
    IF OLD.status <> 'PENDING' OR NEW.status = 'PENDING' THEN RETURN NEW; END IF;
    IF NEW.status IN ('REJECTED','CLOSED') THEN
        UPDATE directory.owner_friend_link_requests SET status = 'REJECTED' WHERE audit_id = NEW.id AND status = 'PENDING';
        RETURN NEW;
    END IF;
    -- Let the existing approval constraint reject a missing target before applying effects.
    IF NEW.site_id IS NULL THEN RETURN NEW; END IF;
    SELECT * INTO STRICT target_row FROM directory.sites WHERE id = NEW.site_id;
    final_url := target_row.scheme || '://' || target_row.normalized_host || target_row.base_path;
    IF NEW.source_channel = 'OWNER_UPDATE' THEN
        PERFORM directory.apply_verified_site_address(NEW.site_id, NEW.submitter_user_id, final_url, NEW.ownership_id);
    END IF;
    IF NEW.action = 'CREATE' AND NEW.source_channel <> 'ANONYMOUS' THEN
        v_source_key := CASE WHEN NEW.source_channel = 'OWNER_FRIEND_LINK' THEN 'OWNER_FRIEND_LINK' ELSE 'ACCOUNT_SUBMISSION' END;
        INSERT INTO directory.site_sources (source_key, name) VALUES (v_source_key, CASE WHEN v_source_key = 'OWNER_FRIEND_LINK' THEN '站主友链推荐' ELSE '用户提交' END)
        ON CONFLICT (source_key) DO UPDATE SET is_enabled = true RETURNING id INTO v_source_id;
        INSERT INTO directory.site_origins (site_id, source_id, external_reference, metadata)
        VALUES (NEW.site_id, v_source_id, NEW.id::text, jsonb_build_object('channel', NEW.source_channel, 'user_id', NEW.submitter_user_id, 'source_site_id', NEW.source_site_id, 'audit_id', NEW.id))
        ON CONFLICT (site_id, source_id) DO NOTHING;
    END IF;
    FOR request_row IN SELECT * FROM directory.owner_friend_link_requests WHERE audit_id = NEW.id AND status = 'PENDING' ORDER BY source_site_id FOR UPDATE LOOP
        PERFORM 1 FROM directory.sites WHERE id = request_row.source_site_id FOR UPDATE;
        SELECT o.* INTO owner_row FROM directory.site_ownerships o JOIN directory.sites s ON s.id = o.site_id
         WHERE o.id = request_row.ownership_id AND o.user_id = request_row.user_id
           AND s.blog_status = 'BLOG' AND s.visibility <> 'REMOVED' AND o.address = s.scheme || '://' || s.normalized_host || s.base_path FOR UPDATE OF o;
        IF owner_row.id IS NULL OR owner_row.site_id = NEW.site_id THEN
            UPDATE directory.owner_friend_link_requests SET status = 'CANCELLED' WHERE id = request_row.id;
        ELSE
            PERFORM directory.upsert_registered_friend_link(request_row.source_site_id, final_url, target_row.normalized_host, 'ACTIVE');
            INSERT INTO directory.site_sources (source_key, name) VALUES ('OWNER_FRIEND_LINK', '站主友链推荐')
            ON CONFLICT (source_key) DO UPDATE SET is_enabled = true RETURNING id INTO v_source_id;
            INSERT INTO directory.site_origins (site_id, source_id, external_reference, metadata)
            VALUES (NEW.site_id, v_source_id, NEW.id::text, jsonb_build_object('channel', 'OWNER_FRIEND_LINK', 'recommendations', jsonb_build_array(jsonb_build_object('user_id', request_row.user_id, 'source_site_id', request_row.source_site_id, 'audit_id', NEW.id))))
            ON CONFLICT (site_id, source_id) DO UPDATE SET metadata = directory.site_origins.metadata || jsonb_build_object('recommendations', COALESCE(directory.site_origins.metadata -> 'recommendations', '[]'::jsonb) || (EXCLUDED.metadata -> 'recommendations'));
            UPDATE directory.owner_friend_link_requests SET status = 'APPLIED' WHERE id = request_row.id;
        END IF;
    END LOOP;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd


SELECT directory.reconcile_site_control();

-- +goose StatementBegin
CREATE FUNCTION directory.revert_site_state(p_change uuid, p_actor uuid) RETURNS void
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
    url_invalid=profile.url_invalid,basic_annotated=profile.basic_annotated,friends_annotated=profile.friends_annotated,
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
REVOKE ALL ON FUNCTION directory.revert_site_state(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.revert_site_state(uuid,uuid) TO api_runtime;
COMMENT ON FUNCTION directory.revert_site_state(uuid,uuid) IS 'Compensates an unchanged aggregate and its eligible graph links without restoring ownership, metrics or monitoring results.';


-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_tables() RETURNS text[]
LANGUAGE sql IMMUTABLE AS $$
 SELECT ARRAY[
 'identity.users','identity.oauth_identities','identity.email_verification_codes','identity.password_reset_tokens','identity.user_management_permissions',
 'identity.api_clients','identity.api_client_scopes','identity.api_keys',
 'directory.tags','directory.tag_cascades','directory.tag_identity_aliases','directory.tag_assignment_archive',
 'directory.software_components','directory.software_component_dependencies','directory.site_sources',
 'directory.sites','directory.site_feeds','directory.site_icons','directory.site_resources','directory.site_software_components','directory.site_origins','directory.site_tags',
 'directory.site_claims','directory.site_claim_attachments','directory.site_ownerships','directory.site_ownership_events',
 'directory.site_audits','directory.site_changes','directory.site_annotation_history','directory.owner_friend_link_requests','directory.site_metrics','directory.site_metric_events',
 'content.articles','content.article_tags','content.announcements','content.announcement_revisions',
 'directory.site_monitoring_rounds',
 'operations.request_configs','operations.task_settings','operations.workers','operations.schedules','operations.runs','operations.targets',
 'operations.signing_policy','operations.signing_keys','operations.signing_events','operations.request_attempts',
 'operations.feed_documents','operations.feed_items','operations.route_state',
 'operations.task_events','operations.task_idempotency','operations.platform_backoff','operations.request_statistics']::text[];
$$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.backup_tables() IS 'Schema twelve backup inventory including site changes.';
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

ALTER FUNCTION directory.backup_restore_finish(integer) RENAME TO backup_restore_finish_v11;
REVOKE ALL ON FUNCTION directory.backup_restore_finish_v11(integer) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_finish(p_schema_version integer) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    IF p_schema_version IS NULL OR p_schema_version NOT BETWEEN 3 AND 12 THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;

    -- Verify full original graph coverage and flush FK events before adapting legacy data.
    PERFORM directory.backup_restore_finish_v11(LEAST(p_schema_version, 11));
    PERFORM directory.reconcile_site_control();
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION directory.backup_restore_finish(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_restore_finish(integer) TO api_runtime;
COMMENT ON FUNCTION directory.backup_restore_finish(integer) IS 'Validates an authorized restore, reconciles ownership and closes ineligible pending submissions.';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade site workflow backups; restore the previous database backup.'; END $$;
-- +goose StatementEnd
