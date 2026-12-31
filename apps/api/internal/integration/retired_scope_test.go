//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRetireImportGrant(t *testing.T) {
	f := newAuditMigrationFixture(t)
	ctx := t.Context()
	_, err := f.provider.UpTo(ctx, 47)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `WITH actor AS (
 INSERT INTO identity.users(email,username,display_name,role) VALUES('operator@example.test','operator','Operator','SYS_ADMIN') RETURNING id
 ), clients AS (
 INSERT INTO identity.api_clients(name,audience,created_by) SELECT n,'INTERNAL',actor.id FROM actor CROSS JOIN unnest(ARRAY['sole','mixed']) n RETURNING id,name
 )
 INSERT INTO identity.api_client_scopes(client_id,scope)
 SELECT id,'data_import.write' FROM clients UNION ALL SELECT id,'site_check.read' FROM clients WHERE name='mixed'`)
	require.NoError(t, err)
	_, err = f.provider.Up(ctx)
	require.NoError(t, err)
	var valid bool
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT
 EXISTS (SELECT FROM identity.api_clients WHERE name='sole' AND disabled_at IS NOT NULL)
 AND EXISTS (SELECT FROM identity.api_clients c JOIN identity.api_client_scopes s ON c.id=s.client_id WHERE c.name='mixed' AND c.disabled_at IS NULL AND s.scope='site_check.read')
 AND NOT EXISTS (SELECT FROM identity.api_client_scopes WHERE scope='data_import.write')
 AND to_regprocedure('directory.import_friend_link_pairs()') IS NULL
 AND to_regprocedure('site_relations.record_import_friend_link(uuid,text,text,text)') IS NULL`).Scan(&valid))
	require.True(t, valid)
}
