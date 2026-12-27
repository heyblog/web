-- +goose Up
SELECT directory.backup_check_schema();
CREATE INDEX targets_claim_order ON operations.targets(run_id,id) WHERE state IN ('pending','retry_wait');
CREATE INDEX targets_running_capacity ON operations.targets(run_id,worker_id) WHERE state='running';

ALTER TABLE operations.edge_connections
    ADD COLUMN retired_key_id uuid, -- Previous execution-only key identifier.
    ADD COLUMN retired_public_key jsonb, -- Public JWK retained only for in-flight executions.
    ADD COLUMN retired_at timestamptz, -- Latest allowed issuance time of a retired execution token.
    ADD COLUMN retired_until timestamptz, -- Exclusive end of the execution grace period.
    ADD COLUMN revoked_at timestamptz, -- Most recent emergency revocation on this platform.
    ADD COLUMN last_jwks_refreshed_at timestamptz, -- Last refresh confirmed by the paired Edge instance.
    ADD COLUMN last_jwks_etag text, -- Verified public key set ETag.
    ADD COLUMN last_jwks_cache text, -- Fetch result for the last verified refresh.
    ADD COLUMN last_jwks_key_id uuid, -- Pairing key used for the last verified refresh.
    ADD COLUMN last_jwks_checked_at timestamptz, -- Completion time of the most recent Edge verification.
    ADD COLUMN last_jwks_check_ok boolean NOT NULL DEFAULT false, -- Whether the latest Edge verification succeeded.
    ADD COLUMN last_jwks_error text NOT NULL DEFAULT '', -- Bounded failure category for the most recent verification.
    ADD CONSTRAINT edge_retired_state CHECK (
        num_nonnulls(retired_key_id, retired_public_key, retired_at, retired_until) = 0 OR
        (num_nonnulls(retired_key_id, retired_public_key, retired_at, retired_until) = 4
         AND enabled AND active_key_id IS NOT NULL AND retired_key_id <> active_key_id
         AND retired_key_id IS DISTINCT FROM pending_key_id
         AND retired_public_key->>'kid' IS NOT DISTINCT FROM retired_key_id::text
         AND NOT (retired_public_key ? 'd') AND retired_until = retired_at + interval '65 seconds')),
    ADD CONSTRAINT edge_refresh_state CHECK (
        num_nonnulls(last_jwks_refreshed_at, last_jwks_etag, last_jwks_cache, last_jwks_key_id) IN (0,4)
        AND last_jwks_cache IN ('refreshed','revalidated')
        AND length(last_jwks_etag) BETWEEN 1 AND 256
        AND (NOT last_jwks_check_ok OR (last_jwks_refreshed_at IS NOT NULL AND last_jwks_checked_at IS NOT NULL))
        AND (last_jwks_error = '' OR (NOT last_jwks_check_ok AND last_jwks_checked_at IS NOT NULL
            AND last_jwks_error IN ('rejected','unavailable','timeout'))));

COMMENT ON COLUMN operations.edge_connections.retired_key_id IS 'Previous execution-only key identifier.';
COMMENT ON COLUMN operations.edge_connections.retired_public_key IS 'Public JWK retained only for in-flight executions.';
COMMENT ON COLUMN operations.edge_connections.retired_at IS 'Latest allowed issuance time of a retired execution token.';
COMMENT ON COLUMN operations.edge_connections.retired_until IS 'Exclusive end of the execution grace period.';
COMMENT ON COLUMN operations.edge_connections.revoked_at IS 'Most recent emergency revocation on this platform.';
COMMENT ON COLUMN operations.edge_connections.last_jwks_refreshed_at IS 'Last refresh confirmed by the paired Edge instance.';
COMMENT ON COLUMN operations.edge_connections.last_jwks_etag IS 'Verified public key set ETag.';
COMMENT ON COLUMN operations.edge_connections.last_jwks_cache IS 'Fetch result for the last verified refresh.';
COMMENT ON COLUMN operations.edge_connections.last_jwks_key_id IS 'Pairing key used for the last verified refresh.';
COMMENT ON COLUMN operations.edge_connections.last_jwks_checked_at IS 'Completion time of the most recent Edge verification.';
COMMENT ON COLUMN operations.edge_connections.last_jwks_check_ok IS 'Whether the latest Edge verification succeeded.';
COMMENT ON COLUMN operations.edge_connections.last_jwks_error IS 'Bounded failure category for the most recent verification.';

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
    -- Frozen from a clean migration through 00039. Never adopt local drift as the baseline.
    IF signature IS DISTINCT FROM '95dde925b52bfc546eb40fafabd6f14b' THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;
END $$;
-- +goose StatementEnd
SELECT directory.backup_check_schema();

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
                     OR verified_key_id IS NOT NULL OR verified_until IS NOT NULL OR last_check_at IS NOT NULL OR last_check_ok
                     OR retired_key_id IS NOT NULL OR retired_public_key IS NOT NULL
                     OR retired_at IS NOT NULL OR retired_until IS NOT NULL OR revoked_at IS NOT NULL
                     OR last_jwks_refreshed_at IS NOT NULL OR last_jwks_etag IS NOT NULL
                     OR last_jwks_cache IS NOT NULL OR last_jwks_key_id IS NOT NULL
                     OR last_jwks_checked_at IS NOT NULL OR last_jwks_check_ok OR last_jwks_error <> '')
    THEN RETURN NEXT 'target_seed_changed'; END IF;
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.backup_target_issues(uuid) IS 'Checks untouched restore seeds, including both deployment-local Edge connections.';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade Edge trust state, restore the previous database backup.'; END $$;
-- +goose StatementEnd
