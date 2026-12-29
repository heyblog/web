-- +goose Up
ALTER TABLE site_review.site_audits
 DROP CONSTRAINT site_audits_source_channel_check,
 DROP CONSTRAINT site_audits_owner_context_check,
 ADD CONSTRAINT site_audits_source_channel_check CHECK(source_channel IN (
    'ANONYMOUS','ACCOUNT_SUBMISSION','OWNER_UPDATE','OWNER_DELETE','FORMER_OWNER_RESTORE','OWNER_FRIEND_LINK','FRIEND_ANNOTATION')),
 ADD CONSTRAINT site_audits_owner_context_check CHECK(
   (source_channel IN ('ANONYMOUS','ACCOUNT_SUBMISSION','FORMER_OWNER_RESTORE') AND source_site_id IS NULL AND ownership_id IS NULL)
   OR (source_channel IN ('OWNER_UPDATE','OWNER_DELETE','OWNER_FRIEND_LINK') AND source_site_id IS NOT NULL AND ownership_id IS NOT NULL)
   OR (source_channel='FRIEND_ANNOTATION' AND action='CREATE' AND source_site_id IS NOT NULL
       AND ownership_id IS NULL AND submitter_user_id IS NULL AND submitter_name IS NULL AND submitter_email IS NULL
       AND site_id IS DISTINCT FROM source_site_id));
COMMENT ON COLUMN site_review.site_audits.source_channel IS 'Server-assigned origin including direct publication from friend annotation.'; -- Server-assigned origin including direct publication from friend annotation.
COMMENT ON COLUMN site_review.site_audits.source_site_id IS 'Source site of an owner operation or an administrative friend annotation.'; -- Source site of an owner operation or an administrative friend annotation.

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.apply_owner_audit_effects() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
DECLARE
    request_row site_relations.owner_friend_link_requests;
    target_row site_registry.sites;
    final_url text;
    v_source_key text;
    v_source_id uuid;
BEGIN
    IF (OLD.removal_cycle IS NOT NULL AND OLD.removal_cycle IS DISTINCT FROM NEW.removal_cycle) OR OLD.source_channel IS DISTINCT FROM NEW.source_channel
       OR OLD.source_site_id IS DISTINCT FROM NEW.source_site_id
       OR OLD.ownership_id IS DISTINCT FROM NEW.ownership_id
       OR (OLD.submitter_user_id IS DISTINCT FROM NEW.submitter_user_id AND (NEW.submitter_user_id IS NOT NULL OR EXISTS (SELECT 1 FROM identity.users WHERE id = OLD.submitter_user_id AND deleted_at IS NULL))) THEN
        RAISE EXCEPTION 'audit provenance is immutable';
    END IF;
    IF OLD.status <> 'PENDING' OR NEW.status = 'PENDING' THEN RETURN NEW; END IF;
    IF NEW.status IN ('REJECTED','CLOSED') THEN
        UPDATE site_relations.owner_friend_link_requests SET status = 'REJECTED' WHERE audit_id = NEW.id AND status = 'PENDING';
        RETURN NEW;
    END IF;
    IF NEW.site_id IS NULL THEN RETURN NEW; END IF;
    IF NEW.source_channel = 'OWNER_UPDATE' THEN
        SELECT * INTO STRICT target_row FROM site_registry.sites WHERE id = NEW.site_id;
        final_url := target_row.scheme || '://' || target_row.normalized_host || target_row.base_path;
        PERFORM directory.apply_verified_site_address(NEW.site_id, NEW.submitter_user_id, final_url, NEW.ownership_id);
    END IF;
    IF NEW.action = 'CREATE' AND NEW.source_channel <> 'ANONYMOUS' THEN
        v_source_key := CASE WHEN NEW.source_channel IN ('OWNER_FRIEND_LINK','FRIEND_ANNOTATION')
                             THEN NEW.source_channel ELSE 'ACCOUNT_SUBMISSION' END;
        INSERT INTO site_registry.site_sources (source_key, name)
        VALUES (v_source_key, CASE v_source_key WHEN 'OWNER_FRIEND_LINK' THEN '站主友链推荐'
                                                WHEN 'FRIEND_ANNOTATION' THEN '友链标注收录' ELSE '用户提交' END)
        ON CONFLICT (source_key) DO UPDATE SET is_enabled = true RETURNING id INTO v_source_id;
        INSERT INTO site_registry.site_origins (site_id, source_id, external_reference, metadata)
        VALUES (NEW.site_id, v_source_id, NEW.id::text, jsonb_build_object('channel', NEW.source_channel, 'user_id', NEW.submitter_user_id, 'source_site_id', NEW.source_site_id, 'audit_id', NEW.id))
        ON CONFLICT (site_id, source_id) DO NOTHING;
    END IF;
    FOR request_row IN SELECT * FROM site_relations.owner_friend_link_requests
        WHERE audit_id=NEW.id AND status='PENDING' ORDER BY source_site_id LOOP
        PERFORM directory.apply_friend_request(request_row.id,NEW.site_id);
    END LOOP;
    RETURN NEW;
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION directory.apply_owner_audit_effects() IS 'Preserve submission provenance, record approved origins and process pending owner recommendations.';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot discard friend annotation provenance, restore the previous database backup.'; END $$;
-- +goose StatementEnd
