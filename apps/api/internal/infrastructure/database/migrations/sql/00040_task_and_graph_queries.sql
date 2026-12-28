-- +goose Up
SELECT directory.backup_check_schema();

-- Deployment-local state never enters the portable dataset inventory.
CREATE TABLE identity.session_versions (
    user_id uuid PRIMARY KEY REFERENCES identity.users(id) ON DELETE CASCADE, -- Account reimported on this deployment.
    version uuid NOT NULL DEFAULT gen_random_uuid() -- Fresh session generation assigned at restore.
);
COMMENT ON TABLE identity.session_versions IS 'Accounts without a row retain the original session generation.';
COMMENT ON COLUMN identity.session_versions.user_id IS 'Account reimported on this deployment.';
COMMENT ON COLUMN identity.session_versions.version IS 'Fresh session generation assigned at restore.';
GRANT SELECT ON identity.session_versions TO api_runtime;

CREATE TABLE operations.worker_pauses (
    worker_id uuid PRIMARY KEY -- Locally paused process, independent of its live registration.
);
COMMENT ON TABLE operations.worker_pauses IS 'Manual pauses survive restore and optional task initialization.';
COMMENT ON COLUMN operations.worker_pauses.worker_id IS 'Locally paused process, independent of its live registration.';
INSERT INTO operations.worker_pauses SELECT id FROM operations.workers WHERE draining;
GRANT SELECT, INSERT, DELETE ON operations.worker_pauses TO api_runtime;

CREATE TABLE operations.latest_restore (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton), -- Only the latest successful restore qualifies.
    job_id uuid NOT NULL, -- Identifier issued when the restore was accepted.
    actor uuid NOT NULL REFERENCES identity.users(id) ON DELETE CASCADE, -- Retained administrator who authorized the overwrite.
    job jsonb NOT NULL, -- Completed restore summary for recovery after restart.
    initialized boolean NOT NULL DEFAULT false -- Whether the separate task reset committed.
);
COMMENT ON TABLE operations.latest_restore IS 'Committed restore and one-time task initialization state for this deployment.';
COMMENT ON COLUMN operations.latest_restore.singleton IS 'Only the latest successful restore qualifies.';
COMMENT ON COLUMN operations.latest_restore.job_id IS 'Identifier issued when the restore was accepted.';
COMMENT ON COLUMN operations.latest_restore.actor IS 'Retained administrator who authorized the overwrite.';
COMMENT ON COLUMN operations.latest_restore.job IS 'Completed restore summary for recovery after restart.';
COMMENT ON COLUMN operations.latest_restore.initialized IS 'Whether the separate task reset committed.';
GRANT SELECT ON operations.latest_restore TO api_runtime;

-- +goose StatementBegin
CREATE FUNCTION operations.portable_receipt(scope text) RETURNS boolean
LANGUAGE sql IMMUTABLE STRICT SET search_path TO pg_catalog AS $$
 SELECT split_part(scope, ':', 2) NOT IN ('edge', 'signing');
$$;
-- +goose StatementEnd
COMMENT ON FUNCTION operations.portable_receipt(text) IS 'Exclude receipts tied to reset Edge and signing credentials.';
REVOKE ALL ON FUNCTION operations.portable_receipt(text) FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION directory.backup_restore_finish(p_schema_version integer, p_job jsonb) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE admin_id uuid;
BEGIN
 IF NOT directory.backup_restore_is_active() THEN RAISE EXCEPTION 'restore not active'; END IF;
 SELECT actor INTO STRICT admin_id FROM pg_temp.heyblog_restore_guard;
 INSERT INTO identity.session_versions(user_id)
 SELECT id FROM identity.users EXCEPT SELECT id FROM pg_temp.heyblog_retained_admins;
 -- Consume only imported proofs, after row verification. A source clock
 -- ahead of this server must not put consumption before creation.
 UPDATE identity.password_reset_tokens t SET consumed_at=greatest(now(),t.created_at)
 WHERE t.consumed_at IS NULL AND NOT EXISTS(SELECT FROM pg_temp.heyblog_retained_admins WHERE id=t.user_id);
 UPDATE identity.email_verification_codes c SET consumed_at=greatest(now(),c.created_at)
 WHERE c.consumed_at IS NULL AND NOT EXISTS(SELECT FROM pg_temp.heyblog_retained_admins WHERE id=c.user_id);
 UPDATE operations.workers w SET draining=EXISTS(SELECT FROM operations.worker_pauses WHERE worker_id=w.id);
 -- Old version-2 transfers have already passed their original manifest checks.
 DELETE FROM operations.task_idempotency WHERE NOT operations.portable_receipt(scope);
 PERFORM directory.backup_restore_finish(p_schema_version);
 INSERT INTO operations.latest_restore(job_id,actor,job) VALUES ((p_job->>'id')::uuid,admin_id,p_job)
 ON CONFLICT (singleton) DO UPDATE SET job_id=excluded.job_id,actor=excluded.actor,job=excluded.job,initialized=false;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.backup_restore_finish(integer), directory.backup_restore_finish(integer,jsonb) FROM PUBLIC, api_runtime;
GRANT EXECUTE ON FUNCTION directory.backup_restore_finish(integer,jsonb) TO api_runtime;
COMMENT ON FUNCTION directory.backup_restore_finish(integer,jsonb) IS 'Validate the overwrite, invalidate imported sessions and one-time credentials and publish the successful job atomically.';

CREATE INDEX targets_history ON operations.targets(run_id, id);
CREATE INDEX attempts_unsettled ON operations.request_attempts(target_id) WHERE state IN ('authorized', 'sent');
CREATE INDEX runs_history ON operations.runs(created_at DESC, id DESC);
COMMENT ON INDEX operations.targets_history IS 'Target pagination and totals, including completed targets.';
COMMENT ON INDEX operations.attempts_unsettled IS 'Outstanding authorizations and sends requiring reconciliation.';
COMMENT ON INDEX operations.runs_history IS 'Most recent runs first, with stable ordering for equal timestamps.';
ANALYZE operations.targets;
ANALYZE operations.request_attempts;
ANALYZE operations.runs;

-- Keep large selections in immutable history. A cache miss after a crash or upgrade
-- falls back to the snapshot, without depending on the cache for correctness.
CREATE TABLE runtime_cache.run_configurations (
    run_id uuid PRIMARY KEY REFERENCES operations.runs(id) ON DELETE CASCADE, -- Active run with a site selection.
    configuration jsonb NOT NULL -- Execution parameters without the list of selected site IDs.
);
ALTER TABLE runtime_cache.run_configurations SET UNLOGGED;
COMMENT ON TABLE runtime_cache.run_configurations IS 'Disposable execution projection of selected-site runs, excluded from backups.';
COMMENT ON COLUMN runtime_cache.run_configurations.run_id IS 'Active run with a site selection.';
COMMENT ON COLUMN runtime_cache.run_configurations.configuration IS 'Execution parameters without the list of selected site IDs.';
GRANT SELECT ON runtime_cache.run_configurations TO api_runtime;

-- +goose StatementBegin
CREATE FUNCTION runtime_cache.project_run_configuration() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    IF NEW.finished_at IS NULL AND NEW.snapshot->'site_ids'->0 IS NOT NULL THEN
        INSERT INTO runtime_cache.run_configurations(run_id, configuration)
        VALUES (NEW.id, NEW.snapshot - 'site_ids')
        ON CONFLICT (run_id) DO UPDATE SET configuration = EXCLUDED.configuration;
    ELSIF TG_OP = 'UPDATE' THEN
        DELETE FROM runtime_cache.run_configurations WHERE run_id = NEW.id;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION runtime_cache.project_run_configuration() FROM PUBLIC;
COMMENT ON FUNCTION runtime_cache.project_run_configuration() IS 'Derives compact lease settings and removes them on settlement.';
CREATE TRIGGER project_run_configuration AFTER INSERT OR UPDATE OF snapshot, finished_at ON operations.runs
    FOR EACH ROW EXECUTE FUNCTION runtime_cache.project_run_configuration();
COMMENT ON TRIGGER project_run_configuration ON operations.runs IS 'Keep disposable lease settings synchronized with run history.';

-- +goose StatementBegin
DROP FUNCTION directory.backup_table_rows(text,uuid);
CREATE FUNCTION directory.backup_table_rows(p_table text) RETURNS SETOF jsonb
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog SET "TimeZone" TO 'UTC' AS $$
BEGIN
 PERFORM directory.backup_check_schema();
 IF NOT p_table=ANY(directory.backup_tables()) THEN RAISE EXCEPTION 'unsupported backup dataset'; END IF;
 IF p_table='operations.task_idempotency' THEN
  RETURN QUERY SELECT directory.backup_encode_row(p_table,to_jsonb(t)) FROM operations.task_idempotency t
   WHERE operations.portable_receipt(t.scope) ORDER BY to_jsonb(t)::text;
  RETURN;
 END IF;
 RETURN QUERY EXECUTE format('SELECT directory.backup_encode_row(%L,to_jsonb(t)) FROM %s t ORDER BY to_jsonb(t)::text',p_table,p_table);
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.backup_table_rows(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_table_rows(text) TO api_runtime;
COMMENT ON FUNCTION directory.backup_table_rows(text) IS 'Export portable rows including all administrator accounts and authentication data.';

-- +goose StatementBegin
CREATE FUNCTION operations.initialize_tasks(p_admin uuid, p_job uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
 IF NOT pg_try_advisory_xact_lock(728640312) THEN RAISE EXCEPTION 'restore running' USING ERRCODE='55P03'; END IF;
 PERFORM FROM identity.users WHERE id=p_admin AND role='SYS_ADMIN' AND access_status='ACTIVE' AND deleted_at IS NULL FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'active administrator required' USING ERRCODE='42501'; END IF;
 -- The restore advisory lock serializes replacement and initialization. A failed
 -- transaction rolls back the flag together with every task table.
 UPDATE operations.latest_restore SET initialized=true WHERE actor=p_admin AND job_id=p_job AND NOT initialized;
 IF NOT FOUND THEN
  IF EXISTS(SELECT FROM operations.latest_restore WHERE actor=p_admin AND job_id=p_job AND initialized) THEN RETURN; END IF;
  RAISE EXCEPTION 'restore job unavailable' USING ERRCODE='55000';
 END IF;
 TRUNCATE operations.request_statistics, operations.request_attempts, operations.task_events,
    operations.task_idempotency, operations.targets, operations.runs, operations.schedules,
    operations.task_settings, operations.request_configs, operations.workers, operations.route_state,
    operations.signing_events, operations.signing_keys, operations.signing_policy, operations.platform_backoff,
    runtime_cache.worker_platforms, runtime_cache.address_checks, runtime_cache.signing_counters, runtime_cache.run_configurations;
 INSERT INTO operations.signing_policy(id,initialized,suspended) VALUES (1,true,true);
 INSERT INTO operations.platform_backoff(platform) VALUES ('CF'),('EO');
 PERFORM directory.seed_request_tasks();
 UPDATE operations.request_configs SET enabled=false;
 UPDATE operations.schedules SET enabled=false,next_at=NULL;
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION operations.initialize_tasks(uuid,uuid) IS 'Discard task and signing history and recreate disabled defaults while preserving feeds and business records.';
REVOKE ALL ON FUNCTION operations.initialize_tasks(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION operations.initialize_tasks(uuid,uuid) TO api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_check_schema() RETURNS void
LANGUAGE plpgsql STABLE SET search_path TO pg_catalog AS $$
DECLARE signature text;
BEGIN
    SELECT md5(string_agg(n.nspname || '.' || c.relname || ':' || a.attname || ':' ||
                          a.atttypid::regtype::text || ':' || a.attgenerated::text,
                          ',' ORDER BY n.nspname COLLATE "C", c.relname COLLATE "C", a.attnum))
      INTO signature
      FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
      JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
     WHERE n.nspname IN ('identity', 'directory', 'site_registry', 'blog', 'taxonomy', 'site_review',
                         'site_relations', 'monitoring', 'content', 'operations') AND c.relkind IN ('r', 'p');
    -- Frozen from a clean migration through 00040. Never adopt local drift as the baseline.
    IF signature IS DISTINCT FROM '48d1539cdc2a93ff39e64dfec0f6ebe4' THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;
END $$;
-- +goose StatementEnd
SELECT directory.backup_check_schema();

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade task and graph storage, restore the previous database backup.'; END $$;
-- +goose StatementEnd
