-- +goose Up
ALTER TABLE identity.api_client_scopes DROP CONSTRAINT api_client_scopes_scope_check,
 ADD CONSTRAINT api_client_scopes_scope_check CHECK (scope IN ('data_import.write','example.call','site_check.read','site_check.write','site_check.edit'));

DROP INDEX site_review.site_check_request;
CREATE UNIQUE INDEX site_check_request ON site_review.site_changes(batch_id)
 WHERE kind IN ('SITE_REDIRECT','SITE_ADDRESS','SITE_INVALID','CHECK_EDIT');
COMMENT ON INDEX site_review.site_check_request IS 'One original site maintenance operation per idempotency key. Historical corrections reuse their original key.';

-- +goose Down
-- Revoke edit grants explicitly before rolling back.
ALTER TABLE identity.api_client_scopes DROP CONSTRAINT api_client_scopes_scope_check,
 ADD CONSTRAINT api_client_scopes_scope_check CHECK (scope IN ('data_import.write','example.call','site_check.read','site_check.write'));
DROP INDEX site_review.site_check_request;
CREATE UNIQUE INDEX site_check_request ON site_review.site_changes(batch_id)
 WHERE kind IN ('SITE_REDIRECT','SITE_ADDRESS','SITE_INVALID');
