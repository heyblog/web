-- +goose Up

-- +goose StatementBegin
DO $freeze$
DECLARE inventory text;
BEGIN
    SELECT string_agg(format('(%L::text,%L::text,%L::text)', dataset, column_name, type_name), ',' ORDER BY dataset, column_name)
    INTO inventory FROM directory.backup_columns();
    EXECUTE 'CREATE FUNCTION directory.backup_schema12_columns() RETURNS TABLE(dataset text,column_name text,type_name text)
        LANGUAGE sql IMMUTABLE SET search_path TO pg_catalog AS ' || quote_literal('VALUES ' || inventory);
END $freeze$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.backup_schema12_columns() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_schema12_columns() TO api_runtime;
COMMENT ON FUNCTION directory.backup_schema12_columns() IS 'Frozen inventory before removal generations.';

ALTER TABLE directory.sites
 ADD COLUMN removal_cycle uuid; -- Unique generation of the current formal removal.
ALTER TABLE directory.site_audits
 ADD COLUMN removal_cycle uuid; -- Removal generation at submission, checked before relisting.
ALTER TABLE directory.site_ownership_events
 ADD COLUMN removal_cycle uuid, -- Binds the prior owner to one formal removal only.
 ADD COLUMN revoke_kind text, -- Structural revocation cause. Unknown legacy events confer no rights.
 ADD CONSTRAINT ownership_release_check CHECK (
   (revoke_kind IS NULL AND removal_cycle IS NULL) OR
   (action='REVOKED' AND revoke_kind IS NOT NULL AND
    ((revoke_kind='REMOVAL' AND removal_cycle IS NOT NULL) OR
     (revoke_kind IN ('MANUAL','CLEANUP') AND removal_cycle IS NULL))));
CREATE UNIQUE INDEX ownership_release_cycle_idx ON directory.site_ownership_events(site_id,removal_cycle) WHERE removal_cycle IS NOT NULL;
COMMENT ON COLUMN directory.sites.removal_cycle IS 'Unique generation of the current formal removal.';
COMMENT ON COLUMN directory.site_audits.removal_cycle IS 'Removal generation at submission, checked before relisting.';
COMMENT ON COLUMN directory.site_ownership_events.removal_cycle IS 'Binds the prior owner to one formal removal only.';
COMMENT ON COLUMN directory.site_ownership_events.revoke_kind IS 'Structural revocation cause. Unknown legacy events confer no rights.';

ALTER TABLE directory.owner_friend_link_requests DROP CONSTRAINT owner_friend_link_requests_status_check,
 ADD CONSTRAINT owner_friend_link_requests_status_check CHECK(status IN ('PENDING','DEFERRED','CANCELLED','REJECTED','APPLIED'));
COMMENT ON COLUMN directory.owner_friend_link_requests.status IS 'DEFERRED means approved target waiting for source review; withdrawal remains possible.'; -- DEFERRED means approved target waiting for source review; withdrawal remains possible.
CREATE INDEX owner_friend_deferred_idx ON directory.owner_friend_link_requests(updated_at,id) WHERE status='DEFERRED';

-- +goose StatementBegin
CREATE FUNCTION directory.track_removal_cycle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.visibility<>'REMOVED' THEN
   NEW.removal_cycle:=NULL;
 ELSIF TG_OP='INSERT' THEN
   NEW.removal_cycle:=coalesce(NEW.removal_cycle,uuidv7());
 ELSIF OLD.visibility<>'REMOVED' THEN
   NEW.removal_cycle:=uuidv7();
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER sites_removal_cycle BEFORE INSERT OR UPDATE OF visibility ON directory.sites
FOR EACH ROW EXECUTE FUNCTION directory.track_removal_cycle();
COMMENT ON FUNCTION directory.track_removal_cycle() IS 'Opening and closing an archive generation never grants ownership.';
COMMENT ON TRIGGER sites_removal_cycle ON directory.sites IS 'Rotate restoration eligibility on visibility transitions.';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.former_site_owner(p_site uuid) RETURNS uuid
LANGUAGE sql STABLE AS $$
 SELECT e.user_id FROM directory.sites s JOIN directory.site_ownership_events e
 ON e.site_id=s.id AND e.removal_cycle=s.removal_cycle
 WHERE s.id=p_site AND s.visibility='REMOVED' AND e.revoke_kind='REMOVAL'
$$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.former_site_owner(uuid) IS 'Only the owner released by this specific removal may use the private restore route.';

-- +goose StatementBegin
CREATE FUNCTION directory.bind_restore_cycle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 -- During import, compare the exact source row first. Reconciliation binds
 -- pending legacy requests after all sites and ownership events are loaded.
 IF NEW.status='PENDING' AND NEW.action IN ('UPDATE','RESTORE') AND NEW.removal_cycle IS NULL
    AND NOT directory.backup_restore_is_active() THEN
   SELECT removal_cycle INTO NEW.removal_cycle FROM directory.sites WHERE id=NEW.site_id;
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER audits_bind_cycle BEFORE INSERT ON directory.site_audits FOR EACH ROW EXECUTE FUNCTION directory.bind_restore_cycle();
COMMENT ON FUNCTION directory.bind_restore_cycle() IS 'Capture archive generation while the applicant holds the site lock.';
COMMENT ON TRIGGER audits_bind_cycle ON directory.site_audits IS 'Pin pending restore and relist intent to the current archive.';

-- +goose StatementBegin
CREATE FUNCTION directory.cancel_released_recommendations() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
 UPDATE directory.owner_friend_link_requests SET status='CANCELLED'
 WHERE source_site_id=OLD.site_id AND ownership_id=OLD.id AND status IN ('PENDING','DEFERRED');
 RETURN OLD;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.cancel_released_recommendations() FROM PUBLIC;
CREATE TRIGGER ownership_cancel_recommendations AFTER DELETE ON directory.site_ownerships FOR EACH ROW EXECUTE FUNCTION directory.cancel_released_recommendations();
COMMENT ON FUNCTION directory.cancel_released_recommendations() IS 'Cancel outstanding recommendations from a released ownership generation.';
COMMENT ON TRIGGER ownership_cancel_recommendations ON directory.site_ownerships IS 'Prevents adoption of pending work after re-certification.';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.retire_site_control(p_site uuid) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
 UPDATE directory.site_claims SET status='CANCELLED',reviewed_at=clock_timestamp()
 WHERE site_id=p_site AND (status='PENDING' OR (status='VERIFIED' AND consumed_at IS NULL));
 UPDATE directory.owner_friend_link_requests SET status='CANCELLED'
 WHERE source_site_id=p_site AND status IN ('PENDING','DEFERRED');
 INSERT INTO directory.site_ownership_events(site_id,user_id,action,reason,revoke_kind,removal_cycle)
 SELECT o.site_id,o.user_id,'REVOKED','站点已下架，自动撤销认证','REMOVAL',s.removal_cycle
 FROM directory.site_ownerships o JOIN directory.sites s ON s.id=o.site_id WHERE o.site_id=p_site;
 DELETE FROM directory.site_ownerships WHERE site_id=p_site;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION directory.apply_friend_request(p_request uuid,p_target uuid) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    request_row directory.owner_friend_link_requests;
    target_row directory.sites;
    v_source_id uuid;
    final_url text;
    source_host text;
BEGIN
    SELECT source_site_id INTO STRICT request_row.source_site_id FROM directory.owner_friend_link_requests WHERE id=p_request;
    SELECT normalized_host INTO source_host FROM directory.sites WHERE id=request_row.source_site_id FOR UPDATE;
    SELECT * INTO request_row FROM directory.owner_friend_link_requests WHERE id=p_request AND status IN ('PENDING','DEFERRED') FOR UPDATE;
    IF NOT FOUND THEN RETURN; END IF;
    IF pg_trigger_depth()=0 AND NOT EXISTS (
        SELECT FROM directory.site_audits WHERE id=request_row.audit_id AND status='APPROVED' AND site_id=p_target
    ) THEN RAISE EXCEPTION 'recommendation target has not been approved' USING ERRCODE='23514'; END IF;
    SELECT * INTO target_row FROM directory.sites WHERE id=p_target;
    IF NOT FOUND OR target_row.blog_status<>'BLOG' OR target_row.visibility='REMOVED'
       OR request_row.source_site_id=p_target OR NOT EXISTS (
         SELECT FROM directory.site_ownerships o JOIN directory.sites s ON s.id=o.site_id
         JOIN identity.users u ON u.id=o.user_id
         WHERE o.id=request_row.ownership_id AND o.site_id=request_row.source_site_id AND o.user_id=request_row.user_id
           AND s.blog_status='BLOG' AND s.visibility<>'REMOVED' AND u.deleted_at IS NULL
           AND u.access_status='ACTIVE' AND u.deletion_requested_at IS NULL
           AND o.address=s.scheme||'://'||s.normalized_host||s.base_path) THEN
        UPDATE directory.owner_friend_link_requests SET status='CANCELLED' WHERE id=p_request;
    ELSIF directory.site_blocker(request_row.source_site_id,source_host)='pending' THEN
        UPDATE directory.owner_friend_link_requests SET status='DEFERRED' WHERE id=p_request;
    ELSE
        final_url:=target_row.scheme||'://'||target_row.normalized_host||target_row.base_path;
            PERFORM directory.upsert_registered_friend_link(request_row.source_site_id, final_url, target_row.normalized_host, 'ACTIVE');
            INSERT INTO directory.site_sources (source_key, name) VALUES ('OWNER_FRIEND_LINK', '站主友链推荐')
            ON CONFLICT (source_key) DO UPDATE SET is_enabled = true RETURNING id INTO v_source_id;
            INSERT INTO directory.site_origins (site_id, source_id, external_reference, metadata)
            VALUES (p_target, v_source_id, request_row.audit_id::text, jsonb_build_object('channel', 'OWNER_FRIEND_LINK', 'recommendations', jsonb_build_array(jsonb_build_object('user_id', request_row.user_id, 'source_site_id', request_row.source_site_id, 'audit_id', request_row.audit_id))))
            ON CONFLICT (site_id, source_id) DO UPDATE SET metadata = directory.site_origins.metadata || jsonb_build_object('recommendations', COALESCE(directory.site_origins.metadata -> 'recommendations', '[]'::jsonb) || (EXCLUDED.metadata -> 'recommendations'));
            UPDATE directory.owner_friend_link_requests SET status = 'APPLIED' WHERE id = request_row.id;
    END IF;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.apply_friend_request(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.apply_friend_request(uuid,uuid) TO api_runtime;
COMMENT ON FUNCTION directory.apply_friend_request(uuid,uuid) IS 'Apply a recommendation only after rechecking the source generation and its pending work.';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.apply_owner_audit_effects() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
    request_row directory.owner_friend_link_requests;
    target_row directory.sites;
    final_url text;
    v_source_key text;
    v_source_id uuid;
BEGIN
    IF (OLD.removal_cycle IS NOT NULL AND OLD.removal_cycle IS DISTINCT FROM NEW.removal_cycle) OR OLD.source_channel IS DISTINCT FROM NEW.source_channel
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
    FOR request_row IN SELECT * FROM directory.owner_friend_link_requests
        WHERE audit_id=NEW.id AND status='PENDING' ORDER BY source_site_id LOOP
        PERFORM directory.apply_friend_request(request_row.id,NEW.site_id);
    END LOOP;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION directory.resume_friend_request() RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE candidate record;
BEGIN
    SELECT r.id,r.source_site_id,a.site_id INTO candidate
    FROM directory.owner_friend_link_requests r
    JOIN directory.site_audits a ON a.id=r.audit_id
    JOIN directory.sites s ON s.id=r.source_site_id
    WHERE r.status='DEFERRED' AND a.status='APPROVED'
      AND directory.site_blocker(s.id,s.normalized_host)<>'pending'
    ORDER BY r.updated_at,r.id LIMIT 1 FOR UPDATE OF a SKIP LOCKED;
    IF NOT FOUND THEN RETURN false; END IF;
    PERFORM 1 FROM directory.sites WHERE id IN(candidate.source_site_id,candidate.site_id) ORDER BY id FOR UPDATE;
    PERFORM directory.lock_friend_graph_write();
    PERFORM directory.apply_friend_request(candidate.id,candidate.site_id);
    RETURN true;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.resume_friend_request() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.resume_friend_request() TO api_runtime;
COMMENT ON FUNCTION directory.resume_friend_request() IS 'Retry one released deferred request using the current target address and a fresh eligibility check.';

CREATE TABLE runtime_cache.friend_link_notices (
    request_id uuid PRIMARY KEY REFERENCES directory.owner_friend_link_requests(id) ON DELETE CASCADE, -- Applied request; delivery resolves the active recipient.
    next_attempt timestamptz NOT NULL DEFAULT now(), -- Next retry or lease expiry.
    attempts integer NOT NULL DEFAULT 0 -- Delivery attempts.
);
COMMENT ON TABLE runtime_cache.friend_link_notices IS 'Transient notifications of actual friend-link activation after deferral.';
COMMENT ON COLUMN runtime_cache.friend_link_notices.request_id IS 'Applied request; delivery resolves the active recipient.';
COMMENT ON COLUMN runtime_cache.friend_link_notices.next_attempt IS 'Next retry or lease expiry.';
COMMENT ON COLUMN runtime_cache.friend_link_notices.attempts IS 'Delivery attempts.';
GRANT SELECT,UPDATE,DELETE ON runtime_cache.friend_link_notices TO api_runtime;

-- +goose StatementBegin
CREATE FUNCTION directory.queue_friend_activation() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
 INSERT INTO runtime_cache.friend_link_notices(request_id) VALUES(NEW.id) ON CONFLICT DO NOTHING;
 RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.queue_friend_activation() FROM PUBLIC;
CREATE TRIGGER friend_activation_notice AFTER UPDATE OF status ON directory.owner_friend_link_requests
 FOR EACH ROW WHEN (OLD.status='DEFERRED' AND NEW.status='APPLIED' AND NEW.notify_by_email) EXECUTE FUNCTION directory.queue_friend_activation();
COMMENT ON FUNCTION directory.queue_friend_activation() IS 'Notify only on actual deferred activation.';
COMMENT ON TRIGGER friend_activation_notice ON directory.owner_friend_link_requests IS 'Queue one post-commit friend notice.';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.reconcile_site_control() RETURNS void LANGUAGE plpgsql AS $$
DECLARE target uuid;
BEGIN
 -- History is append-only. Never silently detach a compensation from its
 -- original change or allow it to suppress a change on a different site.
 IF EXISTS (
    SELECT FROM directory.site_changes r
    LEFT JOIN directory.site_changes c ON c.id=r.reverts AND c.site_id=r.site_id
    WHERE (r.kind='REVERT') IS DISTINCT FROM (r.reverts IS NOT NULL)
       OR (r.reverts IS NOT NULL AND (c.id IS NULL OR c.reverts IS NOT NULL))
 ) THEN
    RAISE EXCEPTION 'invalid site change compensation' USING ERRCODE='23514';
 END IF;

 UPDATE directory.sites SET removal_cycle=uuidv7() WHERE visibility='REMOVED' AND removal_cycle IS NULL;
 UPDATE directory.sites SET removal_cycle=NULL WHERE visibility<>'REMOVED' AND removal_cycle IS NOT NULL;

 -- Older archives did not record a cycle. Only trust the most recent transition
 -- if the approved owner deletion, original ownership and released user agree.
 WITH last_transition AS (
    SELECT DISTINCT ON (c.site_id) c.* FROM directory.site_changes c
    WHERE (c.before_state #>> '{profile,visibility}') IS DISTINCT FROM (c.after_state #>> '{profile,visibility}')
    ORDER BY c.site_id,c.id DESC
 ), proven AS (
    SELECT s.removal_cycle,e.id FROM last_transition c
    JOIN directory.sites s ON s.id=c.site_id AND s.visibility='REMOVED'
    JOIN directory.site_audits a ON a.id=c.audit_id AND a.site_id=s.id
    JOIN LATERAL (SELECT * FROM directory.site_ownership_events x WHERE x.site_id=s.id ORDER BY x.created_at DESC,x.id DESC LIMIT 1) e ON true
    WHERE c.kind='AUDIT_DELETE' AND a.source_channel='OWNER_DELETE' AND a.status='APPROVED'
      AND c.after_state #>> '{profile,visibility}'='REMOVED'
      AND c.before_state #>> '{ownership,id}'=a.ownership_id::text
      AND e.action='REVOKED' AND e.user_id=a.submitter_user_id AND e.revoke_kind IS NULL
      AND e.created_at<=c.created_at AND NOT EXISTS(SELECT FROM directory.site_ownerships o WHERE o.site_id=s.id)
 )
 UPDATE directory.site_ownership_events e SET revoke_kind='REMOVAL',removal_cycle=p.removal_cycle FROM proven p WHERE p.id=e.id;

 FOR target IN SELECT id FROM directory.sites WHERE visibility='REMOVED' LOOP
   INSERT INTO directory.site_changes(site_id,kind,reason,site_revision,owner_id,before_state,after_state)
   SELECT s.id,'AUTO_REVOKE','清理已下架站点的历史授权',s.revision,o.user_id,directory.site_change_state(s.id),directory.site_change_state(s.id)||'{"ownership":null}'::jsonb
   FROM directory.sites s JOIN directory.site_ownerships o ON o.site_id=s.id WHERE s.id=target;
   INSERT INTO directory.site_ownership_events(site_id,user_id,action,reason,revoke_kind)
     SELECT site_id,user_id,'REVOKED','清理历史授权','CLEANUP' FROM directory.site_ownerships WHERE site_id=target;
   DELETE FROM directory.site_ownerships WHERE site_id=target;
   PERFORM directory.retire_site_control(target);
 END LOOP;
 FOR target IN SELECT site_id FROM directory.site_ownerships LOOP
   PERFORM directory.close_public_site_audits(target);
 END LOOP;
 UPDATE directory.site_audits a SET removal_cycle=s.removal_cycle FROM directory.sites s
 WHERE a.site_id=s.id AND a.status='PENDING' AND a.removal_cycle IS NULL AND s.visibility='REMOVED'
 AND (a.action='RESTORE' OR (a.action='UPDATE' AND a.base_snapshot->>'visibility'='REMOVED'));
 WITH closed AS (
    UPDATE directory.site_audits a SET status='CLOSED', reviewed_at=clock_timestamp(),
       reviewer_comment='本次下架不再符合原站长恢复条件，请通过新增收录申请重新收录。'
    WHERE a.status='PENDING' AND a.source_channel='FORMER_OWNER_RESTORE' AND NOT EXISTS (
       SELECT FROM directory.sites s WHERE s.id=a.site_id AND s.removal_cycle=a.removal_cycle
       AND directory.former_site_owner(s.id)=a.submitter_user_id)
    RETURNING id,notify_by_email
 )
 INSERT INTO runtime_cache.closed_audit_notices(audit_id) SELECT id FROM closed WHERE notify_by_email ON CONFLICT DO NOTHING;
 UPDATE directory.owner_friend_link_requests r SET status='CANCELLED'
 WHERE r.status IN ('PENDING','DEFERRED') AND NOT EXISTS (
   SELECT FROM directory.site_ownerships o WHERE o.id=r.ownership_id AND o.user_id=r.user_id AND o.site_id=r.source_site_id);
 DELETE FROM runtime_cache.closed_audit_notices n WHERE NOT EXISTS (
   SELECT FROM directory.site_audits a WHERE a.id=n.audit_id AND a.status='CLOSED' AND a.notify_by_email);
END $$;
-- +goose StatementEnd
-- Assigning removal cycles is a migration, not a user edit.
ALTER TABLE directory.sites DISABLE TRIGGER sites_touch_site;
SELECT directory.reconcile_site_control();
ALTER TABLE directory.sites ENABLE TRIGGER sites_touch_site;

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

ALTER FUNCTION directory.backup_restore_finish(integer) RENAME TO backup_restore_finish_v12;
REVOKE ALL ON FUNCTION directory.backup_restore_finish_v12(integer) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_finish(p_schema_version integer) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    IF p_schema_version IS NULL OR p_schema_version NOT BETWEEN 3 AND 13 THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;

    -- Verify full original graph coverage and flush FK events before adapting legacy data.
    PERFORM directory.backup_restore_finish_v12(LEAST(p_schema_version, 12));
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION directory.backup_restore_finish(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_restore_finish(integer) TO api_runtime;
COMMENT ON FUNCTION directory.backup_restore_finish(integer) IS 'Validates an authorized restore, reconciles ownership and closes ineligible pending submissions.';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade site workflow backups; restore the previous database backup.'; END $$;
-- +goose StatementEnd
