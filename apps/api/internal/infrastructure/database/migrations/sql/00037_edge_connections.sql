-- +goose Up
CREATE TABLE operations.edge_connections (
    platform text PRIMARY KEY CHECK (platform IN ('CF','EO')),
    url text NOT NULL DEFAULT '',
    revision integer NOT NULL DEFAULT 1,
    enabled boolean NOT NULL DEFAULT false,
    active_key_id uuid,
    active_private_key bytea,
    active_public_key jsonb,
    pending_key_id uuid,
    pending_private_key bytea,
    pending_public_key jsonb,
    verified_url text NOT NULL DEFAULT '',
    verified_key_id uuid,
    verified_until timestamptz,
    last_check_at timestamptz,
    last_check_ok boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO operations.edge_connections(platform) VALUES ('CF'),('EO') ON CONFLICT DO NOTHING;
COMMENT ON TABLE operations.edge_connections IS 'API-owned Edge executor trust and endpoint configuration. Private keys are encrypted with the request signing master key.';
CREATE TABLE operations.edge_connection_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    platform text NOT NULL REFERENCES operations.edge_connections(platform) ON DELETE CASCADE,
    actor_id uuid REFERENCES identity.users(id) ON DELETE SET NULL,
    action text NOT NULL,
    at timestamptz NOT NULL DEFAULT now(),
    success boolean NOT NULL
);
CREATE INDEX edge_connection_events_platform_at ON operations.edge_connection_events(platform, at DESC);
REVOKE ALL ON operations.edge_connections, operations.edge_connection_events FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE ON operations.edge_connections, operations.edge_connection_events TO api_runtime;
GRANT USAGE, SELECT ON SEQUENCE operations.edge_connection_events_id_seq TO api_runtime;
-- +goose Down
DROP TABLE operations.edge_connection_events;
DROP TABLE operations.edge_connections;
