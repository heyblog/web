//go:build integration

package integration_test

import (
	"testing"

	"heyblog-api/internal/features/databasebackup"

	"github.com/stretchr/testify/require"
)

func TestDatabaseBackupSchemaElevenUpgradeAndRestore(t *testing.T) {
	ctx := t.Context()
	source := newAuditMigrationFixture(t)
	_, err := source.provider.UpTo(ctx, 29)
	require.NoError(t, err)
	var actor, site string
	require.NoError(t, source.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
 VALUES('upgrade@example.test','upgrade_admin','Source','SYS_ADMIN') RETURNING id::text`).Scan(&actor))
	require.NoError(t, source.pool.QueryRow(ctx, `INSERT INTO directory.sites(short_id,name,normalized_host,blog_status)
 VALUES('Upgrade11','Upgrade','upgrade.example.test','BLOG') RETURNING id::text`).Scan(&site))
	_, err = source.admin.Exec(ctx, `
 WITH clients AS (
  INSERT INTO identity.api_clients(name,audience,created_by)
  SELECT n,'INTERNAL',id FROM identity.users CROSS JOIN unnest(ARRAY['sole','mixed']) n WHERE username='upgrade_admin' RETURNING id,name
 )
 INSERT INTO identity.api_client_scopes(client_id,scope)
 SELECT id,'data_import.write' FROM clients UNION ALL SELECT id,'example.call' FROM clients WHERE name='mixed';
 WITH u AS (
  INSERT INTO identity.users(email,username,display_name) VALUES ('member@example.test','upgrade_member','Member') RETURNING id,email
 ), c AS (
  INSERT INTO identity.email_verification_codes(user_id,email,code_hash,expires_at) SELECT id,email,'legacy-code',now()+interval '1 hour' FROM u)
 INSERT INTO identity.password_reset_tokens(user_id,email,token_hash,expires_at) SELECT id,email,'legacy-reset',now()+interval '1 hour' FROM u;
 INSERT INTO content.articles(site_id,location_type,url_ref,url_key,title,tag_cascade_id)
 SELECT s.id,'RELATIVE','/post','/post','Upgrade article',c.id FROM directory.sites s CROSS JOIN directory.tag_cascades c
 WHERE s.short_id='Upgrade11' AND c.scope='ARTICLE' AND c.is_enabled LIMIT 1;
 INSERT INTO directory.site_feeds(site_id,name,location_type,url_ref,url_key,format,is_default)
 SELECT id,'Upgrade feed','RELATIVE','/feed','/feed','RSS',true FROM directory.sites WHERE short_id='Upgrade11';
 INSERT INTO operations.feed_documents(feed_id,etag) SELECT id,'v11' FROM directory.site_feeds WHERE name='Upgrade feed';
 INSERT INTO operations.feed_items(feed_id,item_key,title,url,published)
 SELECT id,repeat('1',64),'Upgrade article','https://upgrade.example.test/post','2026-01-01' FROM directory.site_feeds WHERE name='Upgrade feed';
 INSERT INTO directory.site_monitoring_rounds(site_id,generation,round_id,round_at,cn_outcome,gl_outcome)
 SELECT id,monitoring_generation,'old',now(),'OK','FAIL' FROM directory.sites WHERE short_id='Upgrade11';
 INSERT INTO operations.runs(kind,snapshot,scheduled_at) VALUES('monitor','{}',now());
 INSERT INTO operations.signing_keys(platform,public_key,encrypted_private_key) VALUES('CF','{}',decode('ab','hex'));`)
	require.NoError(t, err)
	archive := deployedAnnotationArchive(t, source, actor, 11)
	require.NotEmpty(t, archive.Tables["operations.runs"])
	require.NotEmpty(t, archive.Tables["operations.signing_keys"])
	file := archive.file(t)
	verify := func(f auditMigrationFixture, generation int, restored bool) {
		t.Helper()
		var valid bool
		require.NoError(t, f.admin.QueryRow(ctx, `SELECT
    (SELECT max(version_id)=50 FROM migration.goose_db_version)
    AND EXISTS(SELECT FROM identity.api_clients WHERE name='sole' AND disabled_at IS NOT NULL)
    AND EXISTS(SELECT FROM identity.api_clients c JOIN identity.api_client_scopes s ON c.id=s.client_id WHERE c.name='mixed' AND c.disabled_at IS NULL AND s.scope='example.call')
    AND NOT EXISTS(SELECT FROM pg_views WHERE schemaname='directory')
    AND NOT EXISTS(SELECT FROM pg_constraint WHERE contype='f' AND NOT convalidated)
    AND EXISTS(SELECT FROM identity.password_reset_tokens WHERE token_hash='legacy-reset' AND (consumed_at IS NOT NULL)=$3)
    AND EXISTS(SELECT FROM identity.email_verification_codes WHERE code_hash='legacy-code' AND (consumed_at IS NOT NULL)=$3)
    AND NOT EXISTS(SELECT FROM operations.runs)
    AND NOT EXISTS(SELECT FROM operations.signing_keys)
    AND EXISTS(SELECT FROM site_registry.sites s JOIN blog.blogs b ON b.id=s.id
      JOIN content.articles a ON a.site_id=s.id JOIN blog.site_feeds f ON f.site_id=s.id
      JOIN operations.feed_documents d ON d.feed_id=f.id JOIN operations.feed_items i ON i.feed_id=f.id
      JOIN monitoring.site_monitoring_rounds r ON r.site_id=s.id
      WHERE s.id=$1 AND b.name='Upgrade' AND a.title=i.title AND d.etag='v11' AND r.generation=1 AND r.round_id='old'
        AND s.monitoring_generation=$2)`, site, generation, restored).Scan(&valid))
		require.True(t, valid)
		_, err := f.admin.Exec(ctx, `DO $$
DECLARE fk record; orphan boolean;
BEGIN
  FOR fk IN
    SELECT c.conrelid::regclass AS child, c.confrelid::regclass AS parent, c.conname,
      string_agg(format('s.%I IS NOT NULL', a.attname), ' AND ') AS present,
      string_agg(format('p.%I = s.%I', b.attname, a.attname), ' AND ') AS matches
    FROM pg_constraint c
    CROSS JOIN LATERAL unnest(c.conkey,c.confkey) AS k(src,dst)
    JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=k.src
    JOIN pg_attribute b ON b.attrelid=c.confrelid AND b.attnum=k.dst
    WHERE c.contype='f' AND c.connamespace <> 'ag_catalog'::regnamespace
    GROUP BY c.oid
  LOOP
    EXECUTE format('SELECT EXISTS(SELECT FROM %s s WHERE %s AND NOT EXISTS(SELECT FROM %s p WHERE %s))',
      fk.child, fk.present, fk.parent, fk.matches) INTO orphan;
    IF orphan THEN RAISE EXCEPTION 'orphaned reference in %.%', fk.child, fk.conname; END IF;
  END LOOP;
END $$;`)
		require.NoError(t, err)
	}
	_, err = source.provider.Up(ctx)
	require.NoError(t, err)
	verify(source, 1, false)
	target := newAuditMigrationFixture(t)
	_, err = target.provider.Up(ctx)
	require.NoError(t, err)
	var retained string
	require.NoError(t, target.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
 VALUES('retained@example.test','retained_admin','Target','SYS_ADMIN') RETURNING id::text`).Scan(&retained))
	service := databasebackup.New(target.pool)
	preview, err := service.Inspect(ctx, file, retained)
	require.NoError(t, err)
	require.True(t, preview.CanRestore)
	require.True(t, preview.DiscardsTasks)
	_, err = service.Restore(ctx, file, retained, preview.SHA256, actor)
	require.NoError(t, err)
	verify(target, 2, true)
}
