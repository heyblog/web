-- +goose Up
-- Retain client and key history. Never substitute a different scope.
UPDATE identity.api_clients AS c
   SET disabled_at = now(), updated_at = now()
 WHERE c.disabled_at IS NULL
   AND EXISTS (SELECT FROM identity.api_client_scopes WHERE client_id = c.id AND scope = 'data_import.write')
   AND NOT EXISTS (SELECT FROM identity.api_client_scopes WHERE client_id = c.id AND scope <> 'data_import.write');

DELETE FROM identity.api_client_scopes WHERE scope = 'data_import.write';
ALTER TABLE identity.api_client_scopes DROP CONSTRAINT api_client_scopes_scope_check,
 ADD CONSTRAINT api_client_scopes_scope_check CHECK (scope IN ('example.call','site_check.read','site_check.write','site_check.edit'));

DROP FUNCTION directory.import_friend_link_pairs();
DROP FUNCTION site_relations.record_import_friend_link(uuid,text,text,text);

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Import grants cannot be reconstructed. To downgrade, restore the previous database backup.'; END $$;
-- +goose StatementEnd
