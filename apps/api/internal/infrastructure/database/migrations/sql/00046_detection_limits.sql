-- +goose Up
ALTER TABLE operations.request_attempts DROP CONSTRAINT request_attempts_logical_retry_check,
 ADD CONSTRAINT request_attempts_logical_retry_check CHECK (logical_retry BETWEEN 0 AND 5);
ALTER TABLE operations.request_statistics DROP CONSTRAINT request_statistics_retries_check,
 ADD CONSTRAINT request_statistics_retries_check CHECK (retries BETWEEN 0 AND 5);
ALTER TABLE operations.workers DROP CONSTRAINT workers_protocol_check,
 ADD CONSTRAINT workers_protocol_check CHECK (protocol IN (4,5,6));

CREATE TABLE runtime_cache.target_cooldowns (
    host_digest text PRIMARY KEY, -- SHA256 of normalized hostname.
    retry_at timestamptz NOT NULL -- Earliest next authorized request.
);
CREATE INDEX target_cooldown_expiry ON runtime_cache.target_cooldowns(retry_at);
COMMENT ON TABLE runtime_cache.target_cooldowns IS 'Shared monitor host cooldowns from verified response reports.';
COMMENT ON COLUMN runtime_cache.target_cooldowns.host_digest IS 'SHA256 of normalized hostname.';
COMMENT ON COLUMN runtime_cache.target_cooldowns.retry_at IS 'Earliest next authorized request.';
CREATE TABLE runtime_cache.monitor_rechecks (
    target_id uuid PRIMARY KEY, -- Original target identity and generation.
    retry_at timestamptz NOT NULL, -- Earliest next independent round.
    remaining integer NOT NULL CHECK (remaining BETWEEN 0 AND 4) -- Remaining retry budget after the deferred request.
);
COMMENT ON TABLE runtime_cache.monitor_rechecks IS 'Deferred, bounded rate-limit checks across sampling windows.';
COMMENT ON COLUMN runtime_cache.monitor_rechecks.target_id IS 'Original target identity and generation.';
COMMENT ON COLUMN runtime_cache.monitor_rechecks.retry_at IS 'Earliest next independent round.';
COMMENT ON COLUMN runtime_cache.monitor_rechecks.remaining IS 'Remaining retry budget after the deferred request.';
GRANT SELECT,INSERT,UPDATE,DELETE ON runtime_cache.target_cooldowns,runtime_cache.monitor_rechecks TO api_runtime;
CREATE INDEX monitor_rechecks_due ON runtime_cache.monitor_rechecks(retry_at);
-- Runtime state is outside backup datasets. Keep TRUNCATE restore compatible
-- with the explicit restore allowlist and discard the old deadlines atomically.
-- +goose StatementBegin
CREATE FUNCTION runtime_cache.reset_monitor_deadlines() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
 TRUNCATE runtime_cache.monitor_rechecks, runtime_cache.target_cooldowns;
 RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION runtime_cache.reset_monitor_deadlines() FROM PUBLIC;
CREATE TRIGGER reset_monitor_deadlines AFTER TRUNCATE ON operations.targets
FOR EACH STATEMENT EXECUTE FUNCTION runtime_cache.reset_monitor_deadlines();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.seed_request_tasks() RETURNS void LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
 INSERT INTO operations.request_configs(name,purpose,enabled,parameters)
 SELECT name,kind,true,'{"headers":{},"timeout_seconds":8,"interval_ms":1000,"retries":0,"max_redirects":3}'::jsonb
 || CASE WHEN kind='monitor' THEN '{"retries":1,"transport_allowance_seconds":6}'::jsonb ELSE '{}'::jsonb END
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

-- +goose Down
DROP TRIGGER reset_monitor_deadlines ON operations.targets;
DROP FUNCTION runtime_cache.reset_monitor_deadlines();
ALTER TABLE operations.request_attempts DROP CONSTRAINT request_attempts_logical_retry_check,
 ADD CONSTRAINT request_attempts_logical_retry_check CHECK (logical_retry BETWEEN 0 AND 2);
ALTER TABLE operations.request_statistics DROP CONSTRAINT request_statistics_retries_check,
 ADD CONSTRAINT request_statistics_retries_check CHECK (retries BETWEEN 0 AND 2);
ALTER TABLE operations.workers DROP CONSTRAINT workers_protocol_check,
 ADD CONSTRAINT workers_protocol_check CHECK (protocol IN (4,5));
DROP TABLE runtime_cache.target_cooldowns,runtime_cache.monitor_rechecks;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.seed_request_tasks() RETURNS void LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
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
