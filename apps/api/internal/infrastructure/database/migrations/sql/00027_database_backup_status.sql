-- +goose Up

CREATE TABLE operations.database_backup_state (
    singleton boolean DEFAULT true NOT NULL, -- Enforces the single current backup status row.
    last_verified_at timestamp with time zone NOT NULL, -- Completion time of the latest independently verified off-host backup.
    recorded_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL, -- Time the verified backup timestamp was recorded in production.
    CONSTRAINT database_backup_state_pkey PRIMARY KEY (singleton),
    CONSTRAINT database_backup_state_singleton_check CHECK (singleton),
    CONSTRAINT database_backup_state_time_check CHECK (recorded_at >= last_verified_at)
);

COMMENT ON TABLE operations.database_backup_state IS 'Operator-maintained timestamp of the latest independently verified off-host database backup.';
COMMENT ON COLUMN operations.database_backup_state.singleton IS 'Enforces the single current backup status row.';
COMMENT ON COLUMN operations.database_backup_state.last_verified_at IS 'Completion time of the latest independently verified off-host backup.';
COMMENT ON COLUMN operations.database_backup_state.recorded_at IS 'Time the verified backup timestamp was recorded in production.';

GRANT SELECT ON TABLE operations.database_backup_state TO api_runtime;

-- Capture the intentional operational table in the exact schema signature. The
-- row is status metadata and is not part of the portable application backup.
-- +goose StatementBegin
DO $migration$
DECLARE expected text;
BEGIN
 SELECT md5(string_agg(n.nspname||'.'||c.relname||':'||a.attname||':'||a.atttypid::regtype::text||':'||a.attgenerated::text,',' ORDER BY n.nspname,c.relname,a.attnum)) INTO expected
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
 WHERE n.nspname IN ('identity','directory','content','operations') AND c.relkind IN ('r','p');
 EXECUTE format($definition$
 CREATE OR REPLACE FUNCTION directory.backup_check_schema() RETURNS void
 LANGUAGE plpgsql STABLE SET search_path TO pg_catalog AS $body$
 DECLARE signature text;
 BEGIN
 SELECT md5(string_agg(n.nspname||'.'||c.relname||':'||a.attname||':'||a.atttypid::regtype::text||':'||a.attgenerated::text,',' ORDER BY n.nspname,c.relname,a.attnum)) INTO signature
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
 WHERE n.nspname IN ('identity','directory','content','operations') AND c.relkind IN ('r','p');
 IF signature<>%L THEN RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE='22023'; END IF;
 END $body$;
 $definition$,expected);
END $migration$;
-- +goose StatementEnd

COMMENT ON FUNCTION directory.backup_check_schema() IS 'Checks the exact schema including operator-maintained backup verification status.';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade verified backup status; restore the previous database backup.'; END $$;
-- +goose StatementEnd
