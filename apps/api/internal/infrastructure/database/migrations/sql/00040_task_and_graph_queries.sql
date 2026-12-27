-- +goose Up
CREATE INDEX site_ref_properties ON directory_graph."SiteRef"
    USING gin (properties ag_catalog.gin_agtype_ops) WITH (fastupdate = off);
COMMENT ON INDEX directory_graph.site_ref_properties IS 'SiteRef containment lookups by site ID or normalized host.';

-- These are estimates for joins against directory.sites. High-degree sites still return every edge.
ALTER FUNCTION directory.list_recorded_friend_links(uuid) ROWS 10;
ALTER FUNCTION directory.list_recorded_incoming_links(text) ROWS 10;
ANALYZE directory_graph."SiteRef";
ANALYZE directory_graph."FRIEND_LINK";
ANALYZE site_registry.sites;
ANALYZE blog.blogs;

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

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade task and graph storage, restore the previous database backup.'; END $$;
-- +goose StatementEnd
