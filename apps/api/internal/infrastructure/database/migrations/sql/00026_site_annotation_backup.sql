-- +goose Up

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

COMMENT ON FUNCTION directory.backup_check_schema() IS 'Checks the exact schema including site annotation stages and recovery references.';

-- +goose StatementBegin
DO $freeze$
DECLARE inventory text;
BEGIN
    SELECT string_agg(format('(%L::text,%L::text,%L::text)', dataset, column_name, type_name), ',' ORDER BY dataset, column_name)
      INTO inventory
      FROM directory.backup_columns()
     WHERE dataset <> 'directory.sites'
        OR column_name NOT IN ('url_invalid', 'basic_annotated', 'friends_annotated', 'non_blog_reference');
    EXECUTE 'CREATE FUNCTION directory.backup_schema9_columns() RETURNS TABLE(dataset text,column_name text,type_name text)
        LANGUAGE sql IMMUTABLE SET search_path TO pg_catalog AS ' || quote_literal('VALUES ' || inventory);
END $freeze$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION directory.backup_schema9_columns() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_schema9_columns() TO api_runtime;
COMMENT ON FUNCTION directory.backup_schema9_columns() IS 'Frozen schema-nine source column inventory without the site annotation stages or recovery reference.';

ALTER FUNCTION directory.backup_restore_finish(integer) RENAME TO backup_restore_finish_v9;
REVOKE ALL ON FUNCTION directory.backup_restore_finish_v9(integer) FROM PUBLIC, api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_finish(p_schema_version integer) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    IF p_schema_version IS NULL OR p_schema_version NOT BETWEEN 3 AND 10 THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;

    -- Verify full original graph coverage and flush FK events before adapting legacy data.
    PERFORM directory.backup_restore_finish_v9(LEAST(p_schema_version, 9));
    IF p_schema_version < 10 THEN
        PERFORM directory.backfill_annotation_stages();
        PERFORM directory.archive_and_purge_legacy_non_blogs();
    END IF;
    PERFORM directory.check_non_blog_graph();
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION directory.backup_restore_finish(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_restore_finish(integer) TO api_runtime;
COMMENT ON FUNCTION directory.backup_restore_finish(integer) IS 'Validates an authorized restore, upgrades legacy annotation state and verifies non-blog graph isolation.';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade annotation backups; restore the previous database backup.'; END $$;
-- +goose StatementEnd
