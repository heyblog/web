-- +goose Up
-- Keep historical receipts readable; only v3 instances advertise live routes.
ALTER TABLE operations.workers DROP CONSTRAINT workers_protocol_check;
ALTER TABLE operations.workers ADD CONSTRAINT workers_protocol_check CHECK (protocol IN (2,3));

-- Capabilities are renewed on heartbeat and never transferred with a backup.
CREATE TABLE runtime_cache.worker_platforms (
    worker_id uuid PRIMARY KEY REFERENCES operations.workers(id) ON DELETE CASCADE, -- Worker process registration.
    platforms text[] NOT NULL CHECK (platforms <@ ARRAY['CF','EO']::text[]) -- Configured Edge endpoints without tokens or addresses.
);
ALTER TABLE runtime_cache.worker_platforms SET UNLOGGED;
COMMENT ON TABLE runtime_cache.worker_platforms IS 'Live Edge routing capabilities, excluded from backup.';
COMMENT ON COLUMN runtime_cache.worker_platforms.worker_id IS 'Worker process registration.';
COMMENT ON COLUMN runtime_cache.worker_platforms.platforms IS 'Configured Edge endpoints without tokens or addresses.';
GRANT SELECT, INSERT, UPDATE ON runtime_cache.worker_platforms TO api_runtime;

CREATE INDEX targets_site_history ON operations.targets(site_id,generation,kind,id DESC);
CREATE INDEX attempts_platform_received ON operations.request_attempts(platform,received_at DESC) WHERE received_at IS NOT NULL;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade worker protocol; restore the previous database backup.'; END $$;
-- +goose StatementEnd
