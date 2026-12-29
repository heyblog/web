-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION directory.is_redirected(p_site uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT FROM site_review.site_changes
         WHERE site_id = p_site AND kind = 'SITE_REDIRECT'
    )
$$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.is_redirected(uuid) IS 'Cross-host migration source, independent of visibility, pending audits and ownership.';
REVOKE ALL ON FUNCTION directory.is_redirected(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.is_redirected(uuid) TO api_runtime;

UPDATE site_relations.site_claims
   SET status='CANCELLED', reviewed_at=clock_timestamp()
 WHERE (status='PENDING' OR (status='VERIFIED' AND consumed_at IS NULL))
   AND directory.is_redirected(site_id);

UPDATE site_registry.sites SET monitoring_generation=monitoring_generation+1
 WHERE directory.is_redirected(id);
UPDATE runtime_cache.public_graph_revision SET revision=revision+1 WHERE singleton;
UPDATE runtime_cache.taxonomy_revision SET revision=revision+1 WHERE singleton;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot restore invalidated claims during downgrade, restore the previous database backup.'; END $$;
-- +goose StatementEnd
