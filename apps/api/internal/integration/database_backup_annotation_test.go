//go:build integration

package integration_test

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"heyblog-api/internal/features/databasebackup"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestDatabaseBackupRestoresSchemaNineAnnotationStagesAndArchive(t *testing.T) {
	ctx := t.Context()
	source := newAuditMigrationFixture(t)
	_, err := source.provider.UpTo(ctx, 24)
	require.NoError(t, err)

	var admin string
	require.NoError(t, source.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
		VALUES('legacy-n9@example.test','legacy_n9_admin','Legacy Nine','SYS_ADMIN') RETURNING id::text`).Scan(&admin))
	_, err = source.pool.Exec(ctx, `
		INSERT INTO directory.sites(short_id,name,normalized_host,blog_status,updated_at)
		VALUES ('AnnLegacy','Legacy Excluded','excluded.example.test','NON_BLOG','2024-05-06T07:08:09Z'),
		       ('AnnHybrid','Legacy Hybrid','hybrid.example.test','HYBRID','2024-05-06T07:08:09Z'),
		       ('AnnReview','Legacy Approved','approved.example.test','BLOG','2024-05-06T07:08:09Z');
		INSERT INTO directory.site_audits(
			lookup_secret_hash,action,status,site_id,proposed_snapshot,final_snapshot,request_reason,reviewed_by,reviewed_at
		)
		SELECT decode(repeat('ac',32),'hex'),'CREATE','APPROVED',site.id,'{}','{}','Legacy review',admin.id,'2024-05-06'
		  FROM directory.sites AS site CROSS JOIN identity.users AS admin
		 WHERE site.short_id='AnnReview' AND admin.role='SYS_ADMIN';
		SELECT directory.upsert_friend_link(id,'https://hybrid.example.test/','hybrid.example.test','ACTIVE')
		  FROM directory.sites WHERE short_id='AnnLegacy';
		SELECT directory.upsert_friend_link(id,'https://excluded.example.test/','excluded.example.test','INACTIVE')
		  FROM directory.sites WHERE short_id='AnnHybrid';
		SELECT directory.upsert_friend_link(id,'https://hybrid.example.test/','hybrid.example.test','ACTIVE')
		  FROM directory.sites WHERE short_id='AnnReview';
	`)
	require.NoError(t, err)

	archive := deployedAnnotationArchive(t, source, admin, 9)
	target := newAuditMigrationFixture(t)
	_, err = target.provider.Up(ctx)
	require.NoError(t, err)
	var retained string
	require.NoError(t, target.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
		VALUES('target-n9@example.test','target_n9_admin','Target Nine','SYS_ADMIN') RETURNING id::text`).Scan(&retained))
	service := databasebackup.New(target.pool)
	t.Run("current version rejects excluded edges atomically", func(t *testing.T) {
		_, err := source.provider.Up(t.Context())
		require.NoError(t, err)
		exported, err := databasebackup.New(source.pool).Export(t.Context())
		require.NoError(t, err)
		t.Cleanup(func() { _ = exported.Close(); _ = os.Remove(exported.Name()) })
		var current legacyBudgetTransfer
		decoder := json.NewDecoder(exported)
		decoder.UseNumber()
		require.NoError(t, decoder.Decode(&current))
		current.Graph = archive.Graph
		file := current.file(t)
		preview, err := service.Inspect(t.Context(), file, retained)
		require.NoError(t, err)
		require.True(t, preview.CanRestore)
		_, err = service.Restore(t.Context(), file, retained, preview.SHA256, preview.SourceAdmins[0].ID)
		var pgError *pgconn.PgError
		require.ErrorAs(t, err, &pgError)
		require.Equal(t, "23514", pgError.Code)
		// The successful legacy restore into the same target below requires a complete rollback.
	})
	file := archive.file(t)
	preview, err := service.Inspect(ctx, file, retained)
	require.NoError(t, err)
	require.Equal(t, 9, preview.SchemaVersion)
	require.EqualValues(t, 3, preview.Graph.Edges)
	_, err = service.Restore(ctx, file, retained, preview.SHA256, preview.SourceAdmins[0].ID)
	require.NoError(t, err)

	var actual []string
	require.NoError(t, target.pool.QueryRow(ctx, `
		SELECT array_agg(concat_ws('|',short_id,blog_status,basic_annotated,friends_annotated,revision) ORDER BY short_id)
		  FROM site_registry.sites
	`).Scan(&actual))
	require.Equal(t, []string{
		"AnnHybrid|HYBRID|f|f|1",
		"AnnLegacy|NON_BLOG|f|f|1",
		"AnnReview|BLOG|t|f|1",
	}, actual)

	var name, outgoing, incoming string
	var updatedAt time.Time
	require.NoError(t, target.pool.QueryRow(ctx, `
		SELECT non_blog_reference #>> '{site,name}', non_blog_reference #>> '{outgoing,0,target_url}',
		       non_blog_reference #>> '{incoming,0,source_url}', updated_at
		  FROM site_registry.sites WHERE short_id='AnnLegacy'
	`).Scan(&name, &outgoing, &incoming, &updatedAt))
	require.Equal(t, "Legacy Excluded", name)
	require.Equal(t, "https://hybrid.example.test/", outgoing)
	require.Equal(t, "https://hybrid.example.test/", incoming)
	require.WithinDuration(t, time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC), updatedAt, 0)

	var complete bool
	require.NoError(t, target.pool.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(
		profile #>> '{recovery,outgoing,0,created_at_ms}' IS NOT NULL AND
		profile #>> '{recovery,incoming,0,updated_at_ms}' IS NOT NULL)
		FROM site_review.profile_snapshots`).Scan(&complete))
	require.True(t, complete)

	var liveEdges []string
	require.NoError(t, target.pool.QueryRow(ctx, `
		SELECT array_agg((value->>'source_host') || ':' || (value->>'target_host'))
		  FROM directory.backup_graph_rows('edges') AS value
	`).Scan(&liveEdges))
	require.Empty(t, liveEdges)
}

func TestDatabaseBackupUpgradesSchemaTenAnnotations(t *testing.T) {
	ctx := t.Context()
	source := newAuditMigrationFixture(t)
	_, err := source.provider.UpTo(ctx, 27)
	require.NoError(t, err)
	var admin string
	require.NoError(t, source.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
        VALUES('source-n10@example.test','source_n10_admin','Source Ten','SYS_ADMIN') RETURNING id::text`).Scan(&admin))
	_, err = source.pool.Exec(ctx, `
        INSERT INTO directory.sites(short_id,name,normalized_host,blog_status,url_invalid,basic_annotated,friends_annotated)
        VALUES ('AnnTenOne','Reviewed','reviewed.example.test','BLOG',true,true,true),
               ('AnnTenTwo','Archived','archived.example.test','BLOG',false,false,false),
               ('AnnTenTri','Valid','valid.example.test','BLOG',false,true,true);
        UPDATE directory.sites SET blog_status='NON_BLOG' WHERE short_id='AnnTenTwo';
        UPDATE directory.sites SET visibility='REMOVED',visibility_reason='Archived' WHERE short_id='AnnTenTri';
        INSERT INTO directory.site_audits(lookup_secret_hash,action,site_id,base_revision,base_snapshot,proposed_snapshot,request_reason)
        SELECT decode(repeat('ba',32),'hex'),'RESTORE',id,revision,to_jsonb(s),'{}','Relist' FROM directory.sites s WHERE short_id='AnnTenTri';
    `)
	require.NoError(t, err)
	archive := deployedAnnotationArchive(t, source, admin, 10)

	target := newAuditMigrationFixture(t)
	_, err = target.provider.Up(ctx)
	require.NoError(t, err)
	var retained string
	require.NoError(t, target.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
        VALUES('target-n10@example.test','target_n10_admin','Target Ten','SYS_ADMIN') RETURNING id::text`).Scan(&retained))
	service := databasebackup.New(target.pool)
	file := archive.file(t)
	preview, err := service.Inspect(ctx, file, retained)
	require.NoError(t, err)
	require.True(t, preview.CanRestore)
	_, err = service.Restore(ctx, file, retained, preview.SHA256, preview.SourceAdmins[0].ID)
	require.NoError(t, err)

	var preserved bool
	require.NoError(t, target.pool.QueryRow(ctx, `
        SELECT EXISTS(SELECT FROM site_review.site_audits a JOIN site_registry.sites s ON s.id=a.site_id
                       WHERE s.short_id='AnnTenTri' AND a.status='PENDING' AND a.removal_cycle=s.removal_cycle) AND
               bool_and(NOT (site_review.last_profile(id)->>'is_ai_operated')::boolean) AND
               bool_or(short_id = 'AnnTenOne' AND blog_status='URL_INVALID' AND NOT basic_annotated AND NOT friends_annotated) AND
               bool_or(short_id = 'AnnTenTri' AND blog_status='BLOG' AND basic_annotated AND friends_annotated) AND
               bool_or(short_id = 'AnnTenTwo' AND non_blog_reference #>> '{site,name}' = 'Archived'
                       AND NOT (non_blog_reference->'site' ? 'url_invalid'))
          FROM site_registry.sites
    `).Scan(&preserved))
	require.True(t, preserved)
}

func TestDatabaseBackupUpgradesSchemaThirteenAnnotationHistory(t *testing.T) {
	ctx := t.Context()
	source := newAuditMigrationFixture(t)
	_, err := source.provider.UpTo(ctx, 31)
	require.NoError(t, err)
	var admin string
	require.NoError(t, source.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
		VALUES('source-n13@example.test','source_n13_admin','Source Thirteen','SYS_ADMIN') RETURNING id::text`).Scan(&admin))
	_, err = source.pool.Exec(ctx, `
		INSERT INTO directory.sites(short_id,name,normalized_host,blog_status,url_invalid,friends_annotated,revision)
		VALUES ('AnnOldUrl','Old URL','old-url.example.test','HYBRID',true,true,2);
		INSERT INTO directory.site_annotation_history(site_id,actor_id,site_revision,source,before_snapshot,after_snapshot)
		SELECT s.id,u.id,2,'ANNOTATION','{"url_invalid":false}','{"url_invalid":true}'
		  FROM directory.sites s CROSS JOIN identity.users u WHERE s.short_id='AnnOldUrl' AND u.role='SYS_ADMIN';
		INSERT INTO directory.site_changes(site_id,actor_id,kind,reason,site_revision,before_state,after_state)
		SELECT s.id,u.id,'ANNOTATION','Classified',2,
		       jsonb_set(directory.site_change_state(s.id),'{profile,url_invalid}','false'),directory.site_change_state(s.id)
		  FROM directory.sites s CROSS JOIN identity.users u WHERE s.short_id='AnnOldUrl' AND u.role='SYS_ADMIN';
	`)
	require.NoError(t, err)
	archive := deployedAnnotationArchive(t, source, admin, 13)
	target := newAuditMigrationFixture(t)
	_, err = target.provider.Up(ctx)
	require.NoError(t, err)
	var retained string
	require.NoError(t, target.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
		VALUES('target-n13@example.test','target_n13_admin','Target Thirteen','SYS_ADMIN') RETURNING id::text`).Scan(&retained))
	service := databasebackup.New(target.pool)
	file := archive.file(t)
	preview, err := service.Inspect(ctx, file, retained)
	require.NoError(t, err)
	require.True(t, preview.CanRestore)
	_, err = service.Restore(ctx, file, retained, preview.SHA256, preview.SourceAdmins[0].ID)
	require.NoError(t, err)

	var upgraded bool
	require.NoError(t, target.pool.QueryRow(ctx, `
		SELECT s.blog_status='URL_INVALID' AND NOT s.friends_annotated AND s.revision=2
		   AND h.before_snapshot->>'blog_status'='HYBRID' AND h.after_snapshot->>'blog_status'='URL_INVALID'
		   AND NOT (h.before_snapshot ? 'url_invalid' OR h.after_snapshot ? 'url_invalid')
		   AND c.before_state #>> '{profile,blog_status}'='HYBRID' AND NOT (c.before_state->'profile' ? 'url_invalid')
		   AND (c.after_state #- '{profile,non_blog_reference}')=(directory.site_change_state(s.id) #- '{profile,non_blog_reference}')
		   AND s.non_blog_reference #>> '{site,name}'='Old URL'
		  FROM site_registry.sites s JOIN site_review.site_annotation_history h ON h.site_id=s.id
		  JOIN site_review.site_changes c ON c.site_id=s.id AND c.site_revision=h.site_revision
		 WHERE s.short_id='AnnOldUrl'
	`).Scan(&upgraded))
	require.True(t, upgraded)
}

func deployedAnnotationArchive(t *testing.T, fixture auditMigrationFixture, actor string, version int) legacyBudgetTransfer {
	t.Helper()
	ctx := t.Context()
	archive := legacyBudgetTransfer{Metadata: databasebackup.Header{Format: databasebackup.Format, Version: 1,
		SchemaVersion: version, GeneratedAt: time.Now().UTC(), ExcludedSystemAdminID: actor},
		Tables: map[string][]map[string]any{}, Graph: map[string][]map[string]any{}}
	var names []string
	require.NoError(t, fixture.pool.QueryRow(ctx, `SELECT array_agg(DISTINCT dataset) FROM directory.backup_columns()`).Scan(&names))
	for _, name := range names {
		rows, err := fixture.pool.Query(ctx, `SELECT directory.backup_table_rows($1,$2::uuid)`, name, actor)
		require.NoError(t, err)
		archive.Tables[name] = deployedBackupRows(t, rows)
	}
	for _, kind := range []string{"vertices", "edges"} {
		rows, err := fixture.pool.Query(ctx, `SELECT directory.backup_graph_rows($1)`, kind)
		require.NoError(t, err)
		archive.Graph[kind] = deployedBackupRows(t, rows)
	}
	return archive
}

func TestDatabaseBackupPreservesSchemaThirteenHybridEvidence(t *testing.T) {
	source := newAuditMigrationFixture(t)
	_, err := source.provider.UpTo(t.Context(), 31)
	require.NoError(t, err)
	var admin string
	require.NoError(t, source.pool.QueryRow(t.Context(), `INSERT INTO identity.users(email,username,display_name,role)
 VALUES('hybrid-source@example.test','hybrid_source','Source','SYS_ADMIN') RETURNING id::text`).Scan(&admin))
	_, err = source.pool.Exec(t.Context(), `INSERT INTO directory.sites(short_id,name,normalized_host,blog_status,friends_annotated,revision)
 VALUES('Hybrid013','Reviewed hybrid','hybrid13.example.test','HYBRID',true,9007199254740993)`)
	require.NoError(t, err)
	archive := deployedAnnotationArchive(t, source, admin, 13)
	target := newAuditMigrationFixture(t)
	_, err = target.provider.Up(t.Context())
	require.NoError(t, err)
	var retained string
	require.NoError(t, target.pool.QueryRow(t.Context(), `INSERT INTO identity.users(email,username,display_name,role)
 VALUES('hybrid-target@example.test','hybrid_target','Target','SYS_ADMIN') RETURNING id::text`).Scan(&retained))
	service := databasebackup.New(target.pool)
	file := archive.file(t)
	preview, err := service.Inspect(t.Context(), file, retained)
	require.NoError(t, err)
	require.True(t, preview.CanRestore)
	_, err = service.Restore(t.Context(), file, retained, preview.SHA256, preview.SourceAdmins[0].ID)
	require.NoError(t, err)
	var preserved, eligible bool
	var revision string
	require.NoError(t, target.pool.QueryRow(t.Context(), `SELECT friends_annotated,revision::text,
 EXISTS(SELECT FROM site_review.profile_snapshots p WHERE p.site_id=s.id AND p.profile->>'friends_annotated'='true'
 AND p.profile->>'revision'='9007199254740993') FROM site_registry.sites s WHERE short_id='Hybrid013'`).Scan(&eligible, &revision, &preserved))
	require.False(t, eligible)
	require.True(t, preserved)
	require.Equal(t, "9007199254740993", revision)
}

func TestDatabaseBackupArchivesSchemaFourteenInvalidURLLinks(t *testing.T) {
	ctx := t.Context()
	source := newAuditMigrationFixture(t)
	_, err := source.provider.UpTo(ctx, 32)
	require.NoError(t, err)
	var admin, id string
	require.NoError(t, source.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
		VALUES('source-n14@example.test','source_n14_admin','Source Fourteen','SYS_ADMIN') RETURNING id::text`).Scan(&admin))
	_, err = source.pool.Exec(ctx, `
		INSERT INTO directory.sites(short_id,name,normalized_host,blog_status)
		VALUES ('Invalid14','Invalid site','invalid14.example.test','BLOG'),
		       ('Valid0014','Valid site','valid14.example.test','BLOG');
		SELECT directory.upsert_friend_link(id,'https://valid14.example.test/','valid14.example.test','ACTIVE')
		  FROM directory.sites WHERE short_id='Invalid14';
		SELECT directory.upsert_friend_link(id,'https://invalid14.example.test/','invalid14.example.test','ACTIVE')
		  FROM directory.sites WHERE short_id='Valid0014';
	`)
	require.NoError(t, err)
	require.NoError(t, source.pool.QueryRow(ctx, `UPDATE directory.sites SET blog_status='URL_INVALID'
		WHERE short_id='Invalid14' RETURNING id::text`).Scan(&id))
	archive := deployedAnnotationArchive(t, source, admin, 14)
	target := newAuditMigrationFixture(t)
	_, err = target.provider.Up(ctx)
	require.NoError(t, err)
	var retained string
	require.NoError(t, target.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
		VALUES('target-n14@example.test','target_n14_admin','Target Fourteen','SYS_ADMIN') RETURNING id::text`).Scan(&retained))
	service := databasebackup.New(target.pool)
	file := archive.file(t)
	preview, err := service.Inspect(ctx, file, retained)
	require.NoError(t, err)
	require.True(t, preview.CanRestore, "%+v", preview.Issues)
	_, err = service.Restore(ctx, file, retained, preview.SHA256, preview.SourceAdmins[0].ID)
	require.NoError(t, err)
	var preserved bool
	require.NoError(t, target.pool.QueryRow(ctx, `
		SELECT blog_status='URL_INVALID' AND site_review.last_profile(s.id)->>'name'='Invalid site' AND non_blog_reference #>> '{site,name}'='Invalid site'
		   AND non_blog_reference #>> '{outgoing,0,target_host}'='valid14.example.test'
		   AND non_blog_reference #>> '{incoming,0,source_short_id}'='Valid0014'
		   AND NOT EXISTS(SELECT FROM blog.blogs WHERE id=s.id)
		   AND NOT EXISTS(SELECT FROM directory.annotation_outgoing_links(s.id))
		   AND NOT EXISTS(SELECT FROM directory.annotation_incoming_links(s.normalized_host))
		  FROM site_registry.sites s WHERE id=$1 AND short_id='Invalid14'`, id).Scan(&preserved))
	require.True(t, preserved)
	_, err = target.pool.Exec(ctx, `UPDATE site_registry.sites SET blog_status='HYBRID' WHERE id=$1`, id)
	require.NoError(t, err)
	var archived bool
	require.NoError(t, target.pool.QueryRow(ctx, `
		SELECT jsonb_array_length(non_blog_reference->'outgoing')=1
		   AND jsonb_array_length(non_blog_reference->'incoming')=1
		   AND NOT EXISTS(SELECT FROM directory.backup_graph_rows('edges'))
		  FROM site_registry.sites WHERE id=$1`, id).Scan(&archived))
	require.True(t, archived)
}

func TestInvalidFriendsUpgradeAndRestore(t *testing.T) {
	ctx := t.Context()
	source := newAuditMigrationFixture(t)
	_, err := source.provider.UpTo(ctx, 42)
	require.NoError(t, err)
	var admin string
	require.NoError(t, source.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
		VALUES('old-admin@example.test','old_admin','Old admin','SYS_ADMIN') RETURNING id::text`).Scan(&admin))
	insertBlogSite(ctx, t, source.pool, "Mutual001", "Source", "first.example.test")
	insertBlogSite(ctx, t, source.pool, "Mutual002", "Peer", "second.example.test")
	_, err = source.pool.Exec(ctx, `
		INSERT INTO blog.site_resources(site_id,kind,location_type,url_ref,url_key)
		    SELECT id,'LINK_PAGE','RELATIVE','/friends','/friends' FROM site_registry.sites;
		SELECT directory.upsert_friend_link(id,'https://second.example.test/','second.example.test','ACTIVE')
		    FROM site_registry.sites WHERE short_id='Mutual001';
		SELECT directory.upsert_friend_link(id,'https://first.example.test/','first.example.test','INACTIVE')
		    FROM site_registry.sites WHERE short_id='Mutual002';
		UPDATE site_registry.sites SET blog_status='URL_INVALID';
		UPDATE site_registry.sites SET base_path='/moved' WHERE short_id='Mutual002';
	`)
	require.NoError(t, err)
	file, err := databasebackup.New(source.pool).Export(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close(); _ = os.Remove(file.Name()) })

	verifyArchive := func(f auditMigrationFixture) {
		t.Helper()
		var archived bool
		require.NoError(t, f.pool.QueryRow(ctx, `
			SELECT count(*)=2 AND bool_and(
				non_blog_reference #>> '{site,resources,0,kind}'='LINK_PAGE'
				AND non_blog_reference #>> '{outgoing,0,created_at_ms}' IS NOT NULL
				AND non_blog_reference #>> '{incoming,0,updated_at_ms}' IS NOT NULL
				AND CASE short_id
				    WHEN 'Mutual001' THEN non_blog_reference #>> '{outgoing,0,target_url}'='https://second.example.test/moved'
				                      AND non_blog_reference #>> '{incoming,0,link_status}'='INACTIVE'
				    ELSE non_blog_reference #>> '{incoming,0,link_status}'='ACTIVE'
				         AND non_blog_reference #>> '{outgoing,0,link_status}'='INACTIVE'
				END)
				AND NOT EXISTS(SELECT FROM directory.backup_graph_rows('edges'))
				AND EXISTS(SELECT FROM site_review.profile_snapshots p
				    WHERE p.profile #>> '{recovery,outgoing,0,target_url}'='https://second.example.test/')
			FROM site_registry.sites`).Scan(&archived))
		require.True(t, archived)
	}

	_, err = source.provider.Up(ctx)
	require.NoError(t, err)
	verifyArchive(source)

	target := newAuditMigrationFixture(t)
	_, err = target.provider.Up(ctx)
	require.NoError(t, err)
	var retained string
	require.NoError(t, target.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
		VALUES('new-admin@example.test','new_admin','New admin','SYS_ADMIN') RETURNING id::text`).Scan(&retained))
	service := databasebackup.New(target.pool)
	preview, err := service.Inspect(ctx, file, retained)
	require.NoError(t, err)
	require.True(t, preview.CanRestore)
	_, err = service.Restore(ctx, file, retained, preview.SHA256, admin)
	require.NoError(t, err)
	verifyArchive(target)
}
