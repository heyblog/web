//go:build integration

package integration_test

import (
	"strings"
	"testing"
	"time"

	"heyblog-api/internal/features/apikey"
	dbgen "heyblog-api/internal/infrastructure/database/gen"

	"github.com/jackc/pgx/v5/pgtype"
)

func seedDatabaseBackup(t *testing.T, fixture auditMigrationFixture, actor string, siteID pgtype.UUID) apikey.Credential {
	t.Helper()
	ctx := t.Context()
	graphSiteID := insertBlogSite(ctx, t, fixture.pool, "GraphKeep", "Graph fixture", "graph-keep.example.test")
	queries := dbgen.New(fixture.pool)
	for _, link := range []dbgen.UpsertFriendLinkParams{
		{PSourceSiteID: siteID, PTargetHost: "archived.example.test", PTargetUrl: "https://archived.example.test/", PStatus: "ACTIVE"},
		{PSourceSiteID: graphSiteID, PTargetHost: "external.example.test", PTargetUrl: "https://external.example.test/", PStatus: "INACTIVE"},
	} {
		if err := queries.UpsertFriendLink(ctx, link); err != nil {
			t.Fatal(err)
		}
	}
	// Invalidation archives this inactive edge. Keep a separate live edge for graph round trips.
	if _, err := fixture.pool.Exec(ctx, `UPDATE site_registry.sites SET blog_status='URL_INVALID' WHERE id=$1`, graphSiteID); err != nil {
		t.Fatal(err)
	}
	live := insertBlogSite(ctx, t, fixture.pool, "GraphLive", "Live graph", "graph-live.example.test")
	if err := queries.UpsertFriendLink(ctx, dbgen.UpsertFriendLinkParams{PSourceSiteID: live, PTargetHost: "external.example.test", PTargetUrl: "https://external.example.test/", PStatus: "INACTIVE"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.admin.Exec(ctx, `LOAD 'age'; SET search_path=ag_catalog,public; SELECT * FROM ag_catalog.cypher('directory_graph',$$ CREATE (:SiteRef {normalized_host:'isolated.example.test'}) $$) AS (v agtype)`); err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`WITH parent AS (INSERT INTO site_registry.sites(short_id,normalized_host,blog_status,basic_annotated,friends_annotated) VALUES('BlogKeep1','blog-keep.example.test','BLOG',true,true) RETURNING id) INSERT INTO blog.blogs(id,name,is_ai_operated) SELECT id,'Current blog',true FROM parent`,
		`INSERT INTO site_review.site_changes(site_id,actor_id,kind,reason,site_revision,after_state) SELECT id,$1,'UPDATE','seed',revision,directory.site_change_state(id) FROM site_registry.sites WHERE id=$2`,
		`INSERT INTO taxonomy.tag_identity_aliases(alias_kind,alias_id,tag_id,snapshot) SELECT 'LABEL','11111111-1111-4111-8111-111111111111',id,jsonb_build_object('id','11111111-1111-4111-8111-111111111111','tag_id',id::text,'name','Historical computer') FROM taxonomy.tags WHERE name='计算机'`,
		`INSERT INTO identity.users(email,username,display_name,role,profile,profile_confirmation_status,username_changes_used) VALUES('other@example.test','other_admin','Other','ADMIN',jsonb_build_object('actor_id',$1::text),'CONFIRMED',1)`,
		`INSERT INTO identity.oauth_identities(user_id,provider,provider_user_id,provider_login) SELECT id,'GITHUB','synthetic-subject','synthetic-login' FROM identity.users WHERE role='ADMIN'`,
		`INSERT INTO identity.oauth_identities(user_id,provider,provider_user_id,provider_login,profile) SELECT id,'BLOGSCLUB','42','42','{"verified":1,"blog_url":"https://backup.example.test/"}'::jsonb FROM identity.users WHERE role='ADMIN'`,
		`INSERT INTO site_relations.site_claims(site_id,user_id,address,method) SELECT $2,id,'https://backup.example.test/','BLOGSCLUB' FROM identity.users WHERE role='ADMIN'`,
		`INSERT INTO identity.user_management_permissions(user_id,permission_key,granted_by) SELECT id,'site.manage',$1 FROM identity.users`,
		`INSERT INTO identity.email_verification_codes(user_id,email,code_hash,expires_at) SELECT id,email,'synthetic-code-hash',now()+interval '1 hour' FROM identity.users`,
		`INSERT INTO identity.password_reset_tokens(user_id,email,token_hash,expires_at) SELECT id,email,id::text,now()+interval '1 hour' FROM identity.users`,
		`INSERT INTO blog.site_icons(site_id,content,media_type,sha256) VALUES($2,decode('010203ff','hex'),'image/png',decode(repeat('ab',32),'hex'))`,
		`INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,is_default) VALUES($2,'Main','RELATIVE','/feed.xml','/feed.xml',true)`,
		`INSERT INTO operations.feed_documents(feed_id,etag) SELECT id,'feed-etag' FROM blog.site_feeds WHERE site_id=$2`,
		`INSERT INTO operations.feed_items(feed_id,item_key,title,url,published) SELECT id,repeat('a',64),'Historical article','https://backup.example.test/historical-article','2025-01-01' FROM blog.site_feeds WHERE site_id=$2`,
		`INSERT INTO monitoring.site_monitoring_rounds(site_id,generation,round_id,round_at,cn_outcome,gl_outcome) SELECT id,monitoring_generation,'before',now(),'OK','FAIL' FROM site_registry.sites WHERE id=$2`,
		`INSERT INTO blog.site_resources(site_id,kind,location_type,url_ref,url_key) VALUES($2,'SITEMAP','RELATIVE','/sitemap.xml','/sitemap.xml')`,
		`INSERT INTO blog.site_tags(site_id,tag_id,role,note) SELECT $2,id,'WARNING','Historical warning' FROM taxonomy.tags ORDER BY id LIMIT 1`,
		`INSERT INTO taxonomy.tag_assignment_archive(scope,object_id,snapshot,reason) VALUES('SITE',$2,jsonb_build_object('actor_id',$1::text,'note','Historical assignment'),'synthetic-archive')`,
		`INSERT INTO taxonomy.software_components(name,normalized_name) VALUES('Backup program','backup-program'),('Backup runtime','backup-runtime')`,
		`INSERT INTO taxonomy.software_component_dependencies(component_id,dependency_component_id,role) SELECT p.id,r.id,'RUNTIME' FROM taxonomy.software_components p CROSS JOIN taxonomy.software_components r WHERE p.normalized_name='backup-program' AND r.normalized_name='backup-runtime'`,
		`INSERT INTO blog.site_software_components(site_id,component_id,role,identified_by) SELECT $2,id,'SITE_PROGRAM',$1 FROM taxonomy.software_components WHERE normalized_name='backup-program'`,
		`INSERT INTO content.articles(site_id,location_type,url_ref,url_key,title,tag_cascade_id) SELECT $2,'RELATIVE','/historical-article','/historical-article','Historical article',id FROM taxonomy.tag_cascades WHERE scope='ARTICLE' AND is_enabled ORDER BY id LIMIT 1`,
		`INSERT INTO content.article_tags(article_id,tag_id,role,note) SELECT a.id,t.id,'WARNING','Historical article warning' FROM content.articles a CROSS JOIN (SELECT id FROM taxonomy.tags ORDER BY id LIMIT 1) t`,
		`INSERT INTO site_registry.site_metrics(site_id,click_count,query_count) VALUES($2,9007199254740991,1234)`,
		`INSERT INTO site_registry.site_metric_events(event_id,site_id,kind) VALUES(uuidv7(),$2,'CLICK')`,
		`INSERT INTO content.announcements(kind,title,status,starts_at,published_at,archived_at,created_by,updated_by,published_by,archived_by,row_version) VALUES('MAIN','Historical','ARCHIVED',now()-interval '2 days',now()-interval '2 days',now()-interval '1 day',$1,$1,$1,$1,9007199254740993)`,
		`INSERT INTO content.announcement_revisions(announcement_id,revision,kind,title,priority,action_type,starts_at,published_at,published_by,changed_by) SELECT id,9007199254740992,kind,'Original',0,'NONE',starts_at,published_at,$1,$1 FROM content.announcements`,
		`INSERT INTO site_review.site_audits(lookup_secret_hash,action,status,site_id,base_revision,base_snapshot,proposed_snapshot,final_snapshot,request_reason,reviewed_by,reviewed_at) VALUES(decode(repeat('cd',32),'hex'),'UPDATE','APPROVED',$2,1,jsonb_build_object('tags',jsonb_build_array(jsonb_build_object('id','22222222-2222-4222-8222-222222222222','label_id','11111111-1111-4111-8111-111111111111','name','Historical computer','role','WARNING')),'confirmed_by',$1::text,'origins',jsonb_build_array(jsonb_build_object('metadata',jsonb_build_object('owner_id',$1::text)))),jsonb_build_object('tags',jsonb_build_array(jsonb_build_object('id','22222222-2222-4222-8222-222222222222','label_id','11111111-1111-4111-8111-111111111111','name','Historical computer','role','WARNING')),'confirmed_by',$1::text,'origins',jsonb_build_array(jsonb_build_object('metadata',jsonb_build_object('owner_id',$1::text)))),jsonb_build_object('tags',jsonb_build_array(jsonb_build_object('id','22222222-2222-4222-8222-222222222222','label_id','11111111-1111-4111-8111-111111111111','name','Historical computer','role','WARNING')),'confirmed_by',$1::text,'origins',jsonb_build_array(jsonb_build_object('metadata',jsonb_build_object('owner_id',$1::text)))),'Historical',$1,now())`,
		`UPDATE site_registry.sites SET visibility='HIDDEN',visibility_reason='Historical',custom_id='backup-blog',blog_status='NON_BLOG' WHERE id=$2`,
		`INSERT INTO site_review.site_annotation_history(site_id,actor_id,site_revision,source,site_audit_id,reason,before_snapshot,after_snapshot,created_at)
SELECT $2,$1,9007199254740993,'AUDIT',id,'Historical classification','{"blog_status":"UNREVIEWED"}',
       jsonb_build_object('blog_status','BLOG','confirmed_by',$1::text,'metadata',jsonb_build_object('actor_id',$1::text)),'2024-01-05'
FROM site_review.site_audits WHERE lookup_secret_hash=decode(repeat('cd',32),'hex')`,
		`INSERT INTO site_review.site_annotation_history(site_id,actor_id,site_revision,source,reason,before_snapshot,after_snapshot,created_at)
VALUES($2,$1,9007199254740994,'ANNOTATION','Reviewed manually','{"blog_status":"BLOG"}','{"blog_status":"NON_BLOG"}','2024-01-06')`,
		`UPDATE taxonomy.tag_cascades SET is_enabled=false WHERE id=(SELECT (site_review.last_profile($2)->>'tag_cascade_id')::uuid)`,
	}
	for _, statement := range statements {
		// Session settings carry synthetic fixture identifiers into statements
		// without interpolating SQL literals.
		if _, err := fixture.admin.Exec(ctx, `SELECT set_config('backup.actor',$1,false),set_config('backup.site',$2,false)`, actor, integrationUUIDText(t, siteID)); err != nil {
			t.Fatal(err)
		}
		statement = strings.NewReplacer("$1", "current_setting('backup.actor')::uuid", "$2", "current_setting('backup.site')::uuid").Replace(statement)
		if strings.HasPrefix(statement, "UPDATE site_registry.sites SET visibility") {
			seedDatabaseBackupOwnership(t, fixture, actor, siteID)
		}
		if _, err := fixture.admin.Exec(ctx, statement); err != nil {
			t.Fatalf("seed backup: %v", err)
		}
	}
	keys := apikey.NewService(apikey.NewRepository(fixture.pool), time.Now)
	expires := time.Now().Add(24 * time.Hour)
	credential, err := keys.CreateClient(ctx, apikey.CreateClientRequest{Name: "Backup client", Audience: apikey.AudienceInternal, Scopes: []apikey.Scope{apikey.ScopeExampleCall}, ExpiresAt: &expires, CreatedBy: actor})
	if err != nil {
		t.Fatal(err)
	}
	return credential
}
