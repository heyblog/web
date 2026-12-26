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
 EXECUTE 'CREATE FUNCTION directory.backup_schema15_columns() RETURNS TABLE(dataset text,column_name text,type_name text)
 LANGUAGE sql IMMUTABLE SET search_path TO pg_catalog AS ' || quote_literal('VALUES '||inventory);
END $freeze$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.backup_schema15_columns() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_schema15_columns() TO api_runtime;
COMMENT ON FUNCTION directory.backup_schema15_columns() IS 'Frozen inventory of the registry before shared request signing.';


-- The request ledger references retired identities. Preserve feed content and monitoring samples.
-- Complete deferred run lineage checks before the following ALTER TABLE statements.
SET CONSTRAINTS ALL IMMEDIATE;
DELETE FROM operations.request_statistics;
DELETE FROM operations.request_attempts;
DELETE FROM operations.task_events;
DELETE FROM operations.task_idempotency;
DELETE FROM operations.targets;
DELETE FROM operations.runs;
DELETE FROM operations.schedules;
DELETE FROM operations.task_settings;
DELETE FROM operations.request_configs;
DELETE FROM operations.workers;
DELETE FROM operations.route_state;
DELETE FROM operations.signing_events;
DELETE FROM operations.signing_keys;
DELETE FROM operations.signing_policy;
UPDATE operations.platform_backoff SET retry_at=NULL,reason='',stage=0,probe_id=NULL,probe_until=NULL;

DROP INDEX operations.signing_keys_active;
ALTER TABLE operations.signing_keys
    DROP COLUMN platform,
    ADD COLUMN activated_at timestamptz; -- When this key became the shared signing key, or null until activation.
CREATE UNIQUE INDEX signing_keys_active ON operations.signing_keys(state) WHERE state='active';
COMMENT ON TABLE operations.signing_keys IS 'Shared outbound signing keys for all request platforms; private material is encrypted by the API.';
COMMENT ON COLUMN operations.signing_keys.activated_at IS 'When this key became the shared signing key, or null until activation.';

ALTER TABLE operations.signing_policy
    DROP COLUMN carrier,
    ADD COLUMN rotation_days integer NOT NULL DEFAULT 90 CHECK (rotation_days BETWEEN 1 AND 365), -- Number of days after activation before automatic rotation.
    ADD COLUMN initialized boolean NOT NULL DEFAULT false, -- A shared signing key has been activated; a missing key now requires operator intervention.
    ADD COLUMN suspended boolean NOT NULL DEFAULT false, -- Key revocation or restoration requires explicit activation before automatic maintenance resumes.
    ADD COLUMN rotation_error text NOT NULL DEFAULT '', -- Safe reason code from the most recent unsuccessful rotation, cleared by activation.
    ADD COLUMN last_attempt_at timestamptz; -- Most recent automatic or manual attempt to activate a key.
COMMENT ON COLUMN operations.signing_policy.enabled IS 'Whether the API can issue new request proofs.'; -- Whether the API can issue new request proofs.
COMMENT ON COLUMN operations.signing_policy.rotation_days IS 'Number of days after activation before automatic rotation.';
COMMENT ON COLUMN operations.signing_policy.initialized IS 'A shared signing key has been activated; a missing key now requires operator intervention.';
COMMENT ON COLUMN operations.signing_policy.suspended IS 'Key revocation or restoration requires explicit activation before automatic maintenance resumes.';
COMMENT ON COLUMN operations.signing_policy.rotation_error IS 'Safe reason code from the most recent unsuccessful rotation, cleared by activation.';
COMMENT ON COLUMN operations.signing_policy.last_attempt_at IS 'Most recent automatic or manual attempt to activate a key.';
INSERT INTO operations.signing_policy(id) VALUES(1);

ALTER TABLE operations.signing_events
    ADD COLUMN details jsonb; -- Policy changes, retired key identifiers or bounded failure reasons without credentials.
COMMENT ON COLUMN operations.signing_events.details IS 'Policy changes, retired key identifiers or bounded failure reasons without credentials.';
ALTER TABLE operations.request_attempts
    ADD COLUMN user_agent text NOT NULL DEFAULT ''; -- Rendered request identity with the proof token removed before storage.
COMMENT ON COLUMN operations.request_attempts.user_agent IS 'Rendered request identity with the proof token removed before storage.';

CREATE TABLE runtime_cache.signing_counters (
    bucket timestamptz NOT NULL, -- Minute of signing, used for expiry.
    platform text NOT NULL CHECK (platform IN ('CF','EO')), -- Execution platform.
    purpose text NOT NULL CHECK (purpose IN ('monitor','rss','verification','probe')), -- Request purpose, including diagnostics.
    issued bigint NOT NULL DEFAULT 0, -- Number of successfully issued proofs.
    failed bigint NOT NULL DEFAULT 0, -- Number of signing failures.
    last_issued_at timestamptz, -- Latest successful issuance in the bucket.
    PRIMARY KEY(bucket, platform, purpose)
);
ALTER TABLE runtime_cache.signing_counters SET UNLOGGED;
COMMENT ON TABLE runtime_cache.signing_counters IS 'Short-lived signing diagnostics, independent of task samples and excluded from backups.';
COMMENT ON COLUMN runtime_cache.signing_counters.bucket IS 'Minute of signing, used for expiry.';
COMMENT ON COLUMN runtime_cache.signing_counters.platform IS 'Execution platform.';
COMMENT ON COLUMN runtime_cache.signing_counters.purpose IS 'Request purpose, including diagnostics.';
COMMENT ON COLUMN runtime_cache.signing_counters.issued IS 'Number of successfully issued proofs.';
COMMENT ON COLUMN runtime_cache.signing_counters.failed IS 'Number of signing failures.';
COMMENT ON COLUMN runtime_cache.signing_counters.last_issued_at IS 'Latest successful issuance in the bucket.';
GRANT SELECT, INSERT, UPDATE, DELETE ON runtime_cache.signing_counters TO api_runtime;

ALTER TABLE operations.workers DROP CONSTRAINT workers_protocol_check;
ALTER TABLE operations.workers ADD CONSTRAINT workers_protocol_check CHECK(protocol=4);
ALTER TABLE operations.targets
    ALTER COLUMN site_id DROP NOT NULL,
    ADD COLUMN candidate_id uuid REFERENCES site_review.site_audits(id), -- Pending review to check instead of a canonical site. Never sampled.
    ADD COLUMN route_reason text NOT NULL DEFAULT '', -- Observed scope or explicit override used when selecting the route.
 ADD CONSTRAINT target_identity CHECK ((site_id IS NOT NULL AND candidate_id IS NULL)
    OR (candidate_id IS NOT NULL AND site_id IS NULL AND kind='monitor'));
COMMENT ON COLUMN operations.targets.candidate_id IS 'Pending review to check instead of a canonical site. Never sampled.';
COMMENT ON COLUMN operations.targets.route_reason IS 'Observed scope or explicit override used when selecting the route.';
CREATE INDEX candidate_lookup ON operations.targets(candidate_id) WHERE candidate_id IS NOT NULL;
ALTER TABLE operations.runs
    ADD COLUMN condition_attempt integer NOT NULL DEFAULT 0, -- Number of automatic prerequisite retries already requested.
    ADD COLUMN condition_retry_at timestamptz; -- Do not lease until the next prerequisite check succeeds.
COMMENT ON COLUMN operations.runs.condition_attempt IS 'Number of automatic prerequisite retries already requested.';
COMMENT ON COLUMN operations.runs.condition_retry_at IS 'Do not lease until the next prerequisite check succeeds.';
ALTER TABLE operations.schedules
    ADD COLUMN builtin boolean NOT NULL DEFAULT false, -- Event-only address check; may be paused but not archived.
    ADD COLUMN blocked_count integer NOT NULL DEFAULT 0 CHECK(blocked_count BETWEEN 0 AND 3), -- Consecutive whole-batch dispatches missing prerequisites.
    ADD COLUMN blocked_at timestamptz, -- Last failed system prerequisite check.
    ADD COLUMN blocked_reason text NOT NULL DEFAULT '', -- Last safe prerequisite reason list.
 ADD CONSTRAINT builtin_monitor CHECK(NOT builtin OR (kind='monitor' AND NOT archived AND next_at IS NULL));
CREATE UNIQUE INDEX one_address_monitor ON operations.schedules(builtin) WHERE builtin;
COMMENT ON COLUMN operations.schedules.builtin IS 'Event-only address check; may be paused but not archived.';
COMMENT ON COLUMN operations.schedules.blocked_count IS 'Consecutive whole-batch dispatches missing prerequisites.';
COMMENT ON COLUMN operations.schedules.blocked_at IS 'Last failed system prerequisite check.';
COMMENT ON COLUMN operations.schedules.blocked_reason IS 'Last safe prerequisite reason list.';
ALTER TABLE site_registry.sites DROP CONSTRAINT sites_access_scope_check;
ALTER TABLE site_registry.sites ADD CONSTRAINT sites_access_scope_check CHECK(access_scope IN ('CN','GL','ALL','NONE'));
COMMENT ON COLUMN site_registry.sites.access_scope IS 'CN or GL only, both (ALL), neither (NONE), or not yet measured.'; -- CN or GL only, both (ALL), neither (NONE), or not yet measured.
COMMENT ON COLUMN site_registry.sites.status IS 'Initial observation followed by ten-round health windows.'; -- Initial observation followed by ten-round health windows.
ALTER TABLE monitoring.site_monitoring_rounds
    ADD COLUMN single_platform text NOT NULL DEFAULT '' CHECK(single_platform IN ('','CF','EO')); -- Selected single node; empty for dual checks including partially observed checks.
COMMENT ON COLUMN monitoring.site_monitoring_rounds.single_platform IS 'Selected single node; empty for dual checks including partially observed checks.';

-- +goose StatementBegin
CREATE FUNCTION directory.seed_request_tasks() RETURNS void LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
 INSERT INTO operations.request_configs(name,purpose,enabled,parameters)
 SELECT name,kind,true,'{"headers":{},"timeout_seconds":8,"interval_ms":1000,"retries":0,"max_redirects":3}'::jsonb
 FROM (VALUES ('站点检测','monitor'),('RSS 抓取','rss'),('HTTP 认证','verification')) defaults(name,kind);
 INSERT INTO operations.task_settings SELECT 1,id FROM operations.request_configs WHERE purpose='verification';
 INSERT INTO operations.schedules(name,kind,request_config_id,configuration,builtin,enabled)
 SELECT CASE WHEN b THEN '站点地址自动检测' ELSE name END,purpose,id,
 jsonb_build_object('request_config_id',id,'mode','interval','interval_seconds',3600,'timezone','Asia/Shanghai','scope','all',
 'site_ids','[]'::jsonb,'concurrency',2,'feed_mode','all','run_timeout_seconds',86400,'force_dual',b,'include_hidden',b),b,b
 FROM operations.request_configs CROSS JOIN (VALUES(false),(true)) flags(b)
 WHERE purpose='monitor' OR purpose='rss' AND NOT b;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION directory.seed_request_tasks() FROM PUBLIC, api_runtime;
COMMENT ON FUNCTION directory.seed_request_tasks() IS 'Seed the shared request profiles and built-in address monitor on migration or legacy restore.';
SELECT directory.seed_request_tasks();

-- Transactional outbox. Delivery is fenced by the immutable proposal or current URL generation.
CREATE TABLE runtime_cache.address_checks (
    audit_id uuid NOT NULL REFERENCES site_review.site_audits(id) ON DELETE CASCADE, -- Originating site application.
    candidate boolean NOT NULL, -- True before approval; otherwise check the applied URL.
    generation bigint NOT NULL, -- Approved address generation or zero for an immutable application.
    created_at timestamptz NOT NULL DEFAULT now(), -- Outbox ordering timestamp.
 PRIMARY KEY(audit_id,candidate)
);
COMMENT ON TABLE runtime_cache.address_checks IS 'Pending address checks; consumed in the same transaction as run creation and excluded from backups.';
COMMENT ON COLUMN runtime_cache.address_checks.audit_id IS 'Originating site application.';
COMMENT ON COLUMN runtime_cache.address_checks.candidate IS 'True before approval; otherwise check the applied URL.';
COMMENT ON COLUMN runtime_cache.address_checks.generation IS 'Approved address generation or zero for an immutable application.';
COMMENT ON COLUMN runtime_cache.address_checks.created_at IS 'Outbox ordering timestamp.';
GRANT SELECT,INSERT,UPDATE,DELETE ON runtime_cache.address_checks TO api_runtime;

-- +goose StatementBegin
CREATE FUNCTION site_review.queue_address_check() RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
DECLARE snapshot jsonb; candidate boolean; generation bigint:=0;
BEGIN
 IF NEW.action NOT IN ('CREATE','UPDATE') OR NOT EXISTS(SELECT FROM operations.schedules WHERE builtin AND enabled)
 THEN RETURN NEW; END IF;
 candidate:=TG_OP='INSERT';
 IF candidate THEN
  IF NEW.status<>'PENDING' THEN RETURN NEW; END IF;
  snapshot:=NEW.proposed_snapshot;
 ELSE
  IF NEW.status<>'APPROVED' OR OLD.status='APPROVED' THEN RETURN NEW; END IF;
  snapshot:=NEW.final_snapshot;
  SELECT monitoring_generation INTO generation FROM site_registry.sites WHERE id=NEW.site_id AND blog_status='BLOG' AND visibility<>'REMOVED';
  IF generation IS NULL THEN RETURN NEW; END IF;
 END IF;
 IF snapshot->>'normalized_host' IS NOT NULL AND (NEW.action='CREATE' OR
  (snapshot->>'scheme',snapshot->>'normalized_host',snapshot->>'base_path') IS DISTINCT FROM
  (NEW.base_snapshot->>'scheme',NEW.base_snapshot->>'normalized_host',NEW.base_snapshot->>'base_path')) THEN
  INSERT INTO runtime_cache.address_checks VALUES(NEW.id,candidate,generation,now()) ON CONFLICT DO NOTHING;
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION site_review.queue_address_check() IS 'Queue checks only for submitted and approved address changes.';
CREATE TRIGGER queue_address_check AFTER INSERT OR UPDATE OF status ON site_review.site_audits
 FOR EACH ROW EXECUTE FUNCTION site_review.queue_address_check();
COMMENT ON TRIGGER queue_address_check ON site_review.site_audits IS 'Enqueue one check per pending or approved address change.';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_target_issues(p_admin uuid) RETURNS SETOF text
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE dataset text; occupied boolean;
BEGIN
 IF (SELECT count(*) FROM identity.users)<>1 OR NOT EXISTS(SELECT 1 FROM identity.users WHERE id=p_admin AND role='SYS_ADMIN' AND access_status='ACTIVE' AND deleted_at IS NULL) THEN
  RETURN NEXT 'target_admin_invalid';
 END IF;
 FOREACH dataset IN ARRAY directory.backup_tables() LOOP
  IF dataset=ANY(ARRAY['identity.users','identity.oauth_identities','identity.email_verification_codes','identity.password_reset_tokens',
   'identity.user_management_permissions','taxonomy.tags','taxonomy.tag_cascades','taxonomy.tag_identity_aliases',
   'taxonomy.software_components','operations.schedules','operations.signing_policy','operations.request_configs',
   'operations.task_settings','operations.platform_backoff','operations.signing_events','operations.signing_keys']) THEN CONTINUE; END IF;
  EXECUTE format('SELECT EXISTS(SELECT 1 FROM %s)',dataset) INTO occupied;
  IF occupied THEN RETURN NEXT 'target_not_empty'; RETURN; END IF;
 END LOOP;
 IF EXISTS(SELECT FROM operations.signing_events WHERE actor_id IS NOT NULL)
 OR EXISTS(SELECT FROM operations.signing_keys k WHERE NOT EXISTS
 (SELECT FROM operations.signing_events e WHERE e.key_id=k.id AND e.actor_id IS NULL)) THEN RETURN NEXT 'target_not_empty'; END IF;
 IF NOT EXISTS(SELECT FROM operations.schedules WHERE builtin AND name='站点地址自动检测') OR EXISTS(
 SELECT FROM operations.schedules WHERE configuration->'force_dual' IS DISTINCT FROM to_jsonb(builtin) OR configuration->'include_hidden' IS DISTINCT FROM to_jsonb(builtin)) THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF (SELECT count(*) FROM operations.signing_policy)<>1 OR NOT EXISTS(SELECT 1 FROM operations.signing_policy
  WHERE id=1 AND enabled AND NOT suspended AND rotation_days=90 AND ttl_seconds=300 AND revision=1) THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF (SELECT count(*) FROM operations.schedules)<>3 OR EXISTS(SELECT 1 FROM operations.schedules
  WHERE enabled<>builtin OR blocked_count<>0 OR archived OR next_at IS NOT NULL OR revision<>1
  OR (configuration->'force_dual') IS DISTINCT FROM to_jsonb(builtin)
  OR (configuration->'include_hidden') IS DISTINCT FROM to_jsonb(builtin)
  OR configuration->>'request_config_id' IS DISTINCT FROM request_config_id::text
  OR configuration-ARRAY['request_config_id','force_dual','include_hidden'] <> '{"mode":"interval","interval_seconds":3600,"timezone":"Asia/Shanghai","scope":"all","site_ids":[],"concurrency":2,"feed_mode":"all","run_timeout_seconds":86400}'::jsonb)
  OR NOT EXISTS(SELECT 1 FROM operations.schedules WHERE kind='monitor' AND NOT builtin AND name='站点检测')
  OR NOT EXISTS(SELECT 1 FROM operations.schedules WHERE kind='rss' AND name='RSS 抓取')
  OR NOT EXISTS(SELECT FROM operations.schedules s JOIN operations.request_configs c ON c.id=s.request_config_id
   WHERE s.builtin AND s.name='站点地址自动检测' AND c.purpose='monitor') THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF (SELECT count(*) FROM operations.request_configs)<>3 OR EXISTS(SELECT 1 FROM operations.request_configs c
  WHERE NOT enabled OR archived OR revision<>1
  OR parameters IS DISTINCT FROM '{"headers":{},"timeout_seconds":8,"interval_ms":1000,"retries":0,"max_redirects":3}'::jsonb
  OR purpose<>'verification' AND NOT EXISTS(SELECT 1 FROM operations.schedules s WHERE s.request_config_id=c.id AND s.kind=c.purpose AND s.name=c.name)
  OR purpose='verification' AND name<>'HTTP 认证') THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF (SELECT count(*) FROM operations.task_settings)<>1 OR NOT EXISTS(SELECT 1 FROM operations.task_settings s
  JOIN operations.request_configs c ON c.id=s.verification_config_id WHERE s.id=1 AND c.purpose='verification') THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF (SELECT count(*) FROM operations.platform_backoff)<>2 OR EXISTS(SELECT 1 FROM operations.platform_backoff
  WHERE retry_at IS NOT NULL OR reason<>'' OR stage<>0 OR probe_id IS NOT NULL OR probe_until IS NOT NULL) THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF directory.backup_seed_fingerprint()<>'5f865e286d7181374a1d15c0efc64abc' THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF EXISTS(SELECT 1 FROM directory.backup_graph_rows('vertices')) OR EXISTS(SELECT 1 FROM directory.backup_graph_rows('edges')) THEN RETURN NEXT 'target_graph_not_empty'; END IF;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_begin(p_admin uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
 PERFORM directory.backup_restore_begin_v8(p_admin);
 DELETE FROM operations.task_settings;
 DELETE FROM operations.schedules;
 DELETE FROM operations.request_configs;
 DELETE FROM operations.signing_events;
 DELETE FROM operations.signing_keys;
 DELETE FROM runtime_cache.signing_counters;
 DELETE FROM operations.signing_policy;
 DELETE FROM operations.platform_backoff;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_finish() RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$

BEGIN
 IF NOT directory.backup_restore_is_active() THEN RAISE EXCEPTION 'restore not active'; END IF;
 UPDATE operations.targets SET state='cancelled',reason='database_restored',finished_at=now()
  WHERE state IN ('pending','running','retry_wait');
 UPDATE operations.targets SET lease_token=NULL,lease_until=NULL,worker_id=NULL;
 UPDATE operations.runs SET state='cancelled',reason='database_restored',finished_at=now(),paused_at=NULL
  WHERE state IN ('queued','running','pausing','paused','cancelling');
 UPDATE operations.workers SET draining=true,heartbeat_at='1970-01-01';
 UPDATE operations.request_attempts SET state='unknown' WHERE state IN ('authorized','sent');
 UPDATE operations.request_statistics s SET unknown=true FROM operations.request_attempts a
  WHERE a.id=s.attempt_id AND a.state='unknown' AND NOT s.received;
 UPDATE operations.platform_backoff SET retry_at=NULL,reason='',stage=0,probe_id=NULL,probe_until=NULL;
 INSERT INTO operations.platform_backoff(platform) VALUES('CF'),('EO') ON CONFLICT DO NOTHING;
 INSERT INTO operations.signing_policy(id) VALUES(1) ON CONFLICT DO NOTHING;
 UPDATE operations.signing_policy SET initialized=true,suspended=true,revision=revision+1;
 UPDATE operations.signing_keys SET state='revoked',revoked_at=COALESCE(revoked_at,now());
 IF NOT EXISTS(SELECT FROM operations.request_configs) THEN
  PERFORM directory.seed_request_tasks();
 END IF;
 UPDATE operations.request_configs SET enabled=false,parameters=parameters-ARRAY['signed','carrier','ttl_seconds','user_agent'];
 UPDATE operations.schedules SET enabled=false,next_at=NULL,blocked_count=0,blocked_at=NULL,blocked_reason='';
 DELETE FROM runtime_cache.address_checks;
 DELETE FROM directory.site_monitoring_rounds;
 DELETE FROM operations.route_state;
 UPDATE directory.sites SET status=NULL,access_scope=NULL,last_checked_at=NULL;
 PERFORM directory.backup_restore_finish_v8();
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_finish(p_schema_version integer) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    IF p_schema_version IS NULL OR p_schema_version NOT BETWEEN 3 AND 16 THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;
    -- Validate all source vertices and edges before any legacy normalization.
    PERFORM directory.backup_restore_finish();
    SET CONSTRAINTS ALL DEFERRED;
    IF p_schema_version < 7 THEN
        UPDATE directory.sites AS site SET blog_status = 'BLOG'
        WHERE site.blog_status = 'UNREVIEWED' AND EXISTS (
            SELECT FROM site_review.site_audits AS audit WHERE audit.site_id = site.id
              AND audit.status = 'APPROVED' AND audit.action IN ('CREATE', 'UPDATE')
        );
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
    END IF;
    PERFORM directory.check_non_blog_graph();
    PERFORM directory.reconcile_site_control();
    SET CONSTRAINTS ALL IMMEDIATE;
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
     WHERE n.nspname IN ('identity', 'directory', 'site_registry', 'blog', 'taxonomy', 'site_review', 'site_relations', 'monitoring', 'content', 'operations') AND c.relkind IN ('r', 'p');

    EXECUTE format($definition$
        CREATE OR REPLACE FUNCTION directory.backup_check_schema() RETURNS void
        LANGUAGE plpgsql STABLE SET search_path TO pg_catalog AS $body$
        DECLARE signature text;
        BEGIN
            SELECT md5(string_agg(n.nspname || '.' || c.relname || ':' || a.attname || ':' || a.atttypid::regtype::text || ':' || a.attgenerated::text,
                                  ',' ORDER BY n.nspname, c.relname, a.attnum)) INTO signature
              FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
              JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
             WHERE n.nspname IN ('identity', 'directory', 'site_registry', 'blog', 'taxonomy', 'site_review', 'site_relations', 'monitoring', 'content', 'operations') AND c.relkind IN ('r', 'p');
            IF signature <> %L THEN RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023'; END IF;
        END $body$;
    $definition$, expected);
END $migration$;
-- +goose StatementEnd


-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade request identities; restore the previous database backup.'; END $$;
-- +goose StatementEnd
