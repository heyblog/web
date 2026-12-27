-- +goose Up

-- Edge credentials and pairing events belong to the deployment. Keep them out
-- of the v16 archive while checking their physical schema alongside its datasets.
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
    -- Frozen from a clean migration through 00037. Never adopt local drift as the baseline.
    IF signature IS DISTINCT FROM '43ea6645fa894e05a4fc4a7d713a5c06' THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;
END $$;
-- +goose StatementEnd
SELECT directory.backup_check_schema();

ALTER FUNCTION directory.backup_target_issues(uuid) RENAME TO backup_target_issues_before_edge;
REVOKE ALL ON FUNCTION directory.backup_target_issues_before_edge(uuid) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_target_issues(p_admin uuid) RETURNS SETOF text
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    RETURN QUERY SELECT * FROM directory.backup_target_issues_before_edge(p_admin);
    IF EXISTS (SELECT FROM operations.edge_connection_events)
       OR (SELECT count(*) FROM operations.edge_connections) <> 2
       OR EXISTS (SELECT FROM operations.edge_connections
                  WHERE revision <> 1 OR enabled OR url <> '' OR verified_url <> ''
                     OR active_key_id IS NOT NULL OR active_private_key IS NOT NULL OR active_public_key IS NOT NULL
                     OR pending_key_id IS NOT NULL OR pending_private_key IS NOT NULL OR pending_public_key IS NOT NULL
                     OR verified_key_id IS NOT NULL OR verified_until IS NOT NULL OR last_check_at IS NOT NULL OR last_check_ok)
    THEN RETURN NEXT 'target_seed_changed'; END IF;
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.backup_target_issues(uuid) IS 'Checks untouched restore seeds, including both deployment-local Edge connections.';

ALTER FUNCTION directory.backup_restore_begin(uuid) RENAME TO backup_restore_begin_before_edge;
REVOKE ALL ON FUNCTION directory.backup_restore_begin_before_edge(uuid) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_begin(p_admin uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    LOCK TABLE operations.edge_connections, operations.edge_connection_events IN EXCLUSIVE MODE NOWAIT;
    PERFORM directory.backup_restore_begin_before_edge(p_admin);
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.backup_restore_begin(uuid) IS 'Locks Edge configuration before validating and restoring an untouched target.';
REVOKE ALL ON FUNCTION directory.backup_target_issues(uuid), directory.backup_restore_begin(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_target_issues(uuid), directory.backup_restore_begin(uuid) TO api_runtime;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade Edge backup guards, restore the previous database backup.'; END $$;
-- +goose StatementEnd
