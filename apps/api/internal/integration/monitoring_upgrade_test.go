//go:build integration

package integration_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMonitoringUpgradeFromDeployedBaseline(t *testing.T) {
	// Given deployed schema 8 with business data and a previous access conclusion.
	upgraded := newAuditMigrationFixture(t)
	_, err := upgraded.provider.UpTo(t.Context(), 20)
	require.NoError(t, err)
	var id string
	var revision int64
	var updated time.Time
	require.NoError(t, upgraded.pool.QueryRow(t.Context(), `INSERT INTO directory.sites
		(short_id,name,scheme,normalized_host,base_path,access_scope,visibility)
		VALUES('Upgrade01','Deployed content','https','upgrade.example.test','/','CN_ONLY','VISIBLE')
		RETURNING id::text,revision,updated_at`).Scan(&id, &revision, &updated))
	// When the remaining migrations are applied.
	results, err := upgraded.provider.Up(t.Context())
	require.NoError(t, err)
	require.Len(t, results, 30)
	var name string
	var scope, status *string
	var isAIOperated bool
	var actualRevision int64
	var actualUpdated time.Time
	require.NoError(t, upgraded.pool.QueryRow(t.Context(), `SELECT site_review.last_profile(id)->>'name',access_scope,status,revision,updated_at,(site_review.last_profile(id)->>'is_ai_operated')::boolean
		FROM site_registry.sites WHERE id=$1`, id).Scan(&name, &scope, &status, &actualRevision, &actualUpdated, &isAIOperated))
	require.Equal(t, "Deployed content", name)
	require.Nil(t, scope)
	require.Nil(t, status)
	require.Equal(t, revision, actualRevision)
	require.Equal(t, updated, actualUpdated)
	require.False(t, isAIOperated)
	var datasets, addedColumns int
	require.NoError(t, upgraded.pool.QueryRow(t.Context(), `SELECT count(DISTINCT dataset),
		count(*) FILTER (WHERE dataset LIKE 'operations.%' OR column_name IN ('monitoring_generation','last_checked_at'))
		FROM directory.backup_schema8_columns()`).Scan(&datasets, &addedColumns))
	require.Equal(t, 35, datasets)
	require.Zero(t, addedColumns)
	// Then fresh initialization has the same columns, constraints, indexes, grants and seed semantics.
	fresh := newAuditMigrationFixture(t)
	_, err = fresh.provider.Up(t.Context())
	require.NoError(t, err)
	require.Equal(t, monitoringSchemaSnapshot(t, fresh), monitoringSchemaSnapshot(t, upgraded))
	results, err = upgraded.provider.Up(t.Context())
	require.NoError(t, err)
	require.Empty(t, results)
	version, err := upgraded.provider.GetDBVersion(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 50, version)
}

func monitoringSchemaSnapshot(t *testing.T, fixture auditMigrationFixture) string {
	t.Helper()
	var snapshot string
	require.NoError(t, fixture.admin.QueryRow(t.Context(), `SELECT jsonb_build_object(
		'columns',(SELECT jsonb_agg(to_jsonb(c) ORDER BY table_schema,table_name,ordinal_position)
		 FROM information_schema.columns c WHERE table_schema IN ('identity','directory','content','operations','site_registry','site_review','site_relations','blog','monitoring','taxonomy','runtime_cache')),
		'constraints',(SELECT jsonb_agg(jsonb_build_array(n.nspname,c.relname,k.conname,pg_get_constraintdef(k.oid)) ORDER BY n.nspname,c.relname,k.conname)
		 FROM pg_constraint k JOIN pg_class c ON c.oid=k.conrelid JOIN pg_namespace n ON n.oid=c.relnamespace
		 WHERE n.nspname IN ('identity','directory','content','operations','site_registry','site_review','site_relations','blog','monitoring','taxonomy','runtime_cache')),
		'indexes',(SELECT jsonb_agg(to_jsonb(i) ORDER BY schemaname,tablename,indexname) FROM pg_indexes i
		 WHERE schemaname IN ('identity','directory','content','operations','site_registry','site_review','site_relations','blog','monitoring','taxonomy','runtime_cache')),
		'grants',(SELECT jsonb_agg(to_jsonb(g) ORDER BY table_schema,table_name,grantee,privilege_type) FROM information_schema.table_privileges g
		 WHERE table_schema IN ('identity','directory','content','operations','site_registry','site_review','site_relations','blog','monitoring','taxonomy','runtime_cache')),
		'configs',(SELECT jsonb_agg(to_jsonb(c)-ARRAY['id','created_at'] ORDER BY purpose) FROM operations.request_configs c),
		'schedules',(SELECT jsonb_agg((to_jsonb(s)-ARRAY['id','created_at','request_config_id','configuration'])||
		 jsonb_build_object('configuration',configuration-'request_config_id') ORDER BY kind,builtin) FROM operations.schedules s),
		'bindings',(SELECT jsonb_agg(c.purpose ORDER BY s.id) FROM operations.task_settings s JOIN operations.request_configs c ON c.id=s.verification_config_id),
		'policy',(SELECT to_jsonb(p) FROM operations.signing_policy p),
		'backoff',(SELECT jsonb_agg(to_jsonb(b) ORDER BY platform) FROM operations.platform_backoff b),
		'protected',jsonb_build_array(
		 has_function_privilege('api_runtime','directory.backup_restore_begin(uuid)','EXECUTE'),
		 has_function_privilege('api_runtime','directory.backup_restore_begin_v8(uuid)','EXECUTE'),
		 has_function_privilege('api_runtime','directory.backup_restore_finish_v8()','EXECUTE'))
	)::text`).Scan(&snapshot))
	return snapshot
}

func TestTaskAndGraphUpgradeFrom39(t *testing.T) {
	ctx := t.Context()
	f := newAuditMigrationFixture(t)
	_, err := f.provider.UpTo(ctx, 39)
	require.NoError(t, err)
	// More than ten links in each direction must survive the new row estimates.
	_, err = f.pool.Exec(ctx, `
		WITH parent AS (INSERT INTO site_registry.sites(short_id,normalized_host,blog_status)
		SELECT 'Graph'||lpad(n::text,4,'0'),'graph-'||n||'.example.test','BLOG'
		FROM generate_series(0,11) n RETURNING id,short_id) INSERT INTO blog.blogs(id,name) SELECT id,short_id FROM parent;
		SELECT directory.upsert_registered_friend_link(s.id,'https://'||t.normalized_host||'/',t.normalized_host)
		FROM site_registry.sites s CROSS JOIN site_registry.sites t
		WHERE (s.short_id='Graph0000') <> (t.short_id='Graph0000');
		INSERT INTO operations.runs(kind,snapshot,source,scheduled_at)
		SELECT 'monitor',jsonb_build_object('site_ids',jsonb_agg(id),'concurrency',2),'manual',now()
		FROM site_registry.sites`)
	require.NoError(t, err)
	results, err := f.provider.Up(ctx)
	require.NoError(t, err)
	require.Len(t, results, 11)
	results, err = f.provider.Up(ctx)
	require.NoError(t, err)
	require.Empty(t, results)

	var indexed, estimates bool
	require.NoError(t, f.admin.QueryRow(ctx, `SELECT
		EXISTS(SELECT FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid
			JOIN pg_opclass o ON o.oid=i.indclass[0]
			WHERE i.indrelid='directory_graph."SiteRef"'::regclass AND i.indisvalid
			AND o.opcname='gin_agtype_ops' AND 'fastupdate=off'=ANY(c.reloptions)),
		(SELECT count(*)=2 FROM pg_proc WHERE prorows=10 AND oid IN
			('directory.list_recorded_friend_links(uuid)'::regprocedure,
			 'directory.list_recorded_incoming_links(text)'::regprocedure))`).Scan(&indexed, &estimates))
	require.True(t, indexed)
	require.True(t, estimates)
	var out, in, selected int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM directory.list_recorded_friend_links(s.id) WHERE is_reciprocal),
		(SELECT count(*) FROM directory.list_recorded_incoming_links(s.normalized_host)),
		(SELECT jsonb_array_length(snapshot->'site_ids') FROM operations.runs)
		FROM site_registry.sites s WHERE short_id='Graph0000'`).Scan(&out, &in, &selected))
	require.Equal(t, []int{11, 11, 12}, []int{out, in, selected})
	_, err = f.pool.Exec(ctx, `UPDATE site_registry.sites SET blog_status='NON_BLOG' WHERE short_id='Graph0000'`)
	require.NoError(t, err)
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT jsonb_array_length(non_blog_reference->'outgoing'),
		jsonb_array_length(non_blog_reference->'incoming') FROM site_registry.sites WHERE short_id='Graph0000'`).Scan(&out, &in))
	require.Equal(t, []int{11, 11}, []int{out, in})
}

func TestMonitorSeedDefaults(t *testing.T) {
	ctx := t.Context()
	f := newAuditMigrationFixture(t)
	_, err := f.provider.Up(ctx)
	require.NoError(t, err)
	var retries, timeout, allowance int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT (parameters->>'retries')::int,(parameters->>'timeout_seconds')::int,(parameters->>'transport_allowance_seconds')::int
 FROM operations.request_configs c JOIN operations.schedules s ON s.request_config_id=c.id WHERE s.builtin`).Scan(&retries, &timeout, &allowance))
	require.Equal(t, 1, retries)
	require.Equal(t, 8, timeout)
	require.Equal(t, 6, allowance)
}

func TestMonitorUpgradeKeepsConfiguredRetries(t *testing.T) {
	ctx := t.Context()
	f := newAuditMigrationFixture(t)
	_, err := f.provider.UpTo(ctx, 45)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=parameters||'{"retries":0}'::jsonb WHERE purpose='monitor';
 INSERT INTO operations.request_configs(name,purpose,parameters)
 SELECT 'Custom',purpose,parameters||'{"retries":2}'::jsonb FROM operations.request_configs WHERE purpose='monitor'`)
	require.NoError(t, err)
	_, err = f.provider.Up(ctx)
	require.NoError(t, err)
	var retries []int32
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT array_agg((parameters->>'retries')::int ORDER BY name='Custom') FROM operations.request_configs WHERE purpose='monitor'`).Scan(&retries))
	require.Equal(t, []int32{0, 2}, retries)
}
