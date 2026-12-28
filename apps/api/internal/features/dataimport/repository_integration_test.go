//go:build integration

package dataimport

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"heyblog-api/internal/infrastructure/database"
	"heyblog-api/internal/platform/config"
)

func TestRepositoryImportsDirectoryAtomicallyOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	container, err := postgres.Run(
		ctx,
		"apache/age:release_PG18_1.7.0",
		postgres.WithDatabase("heyblog"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres-secret"),
		postgres.BasicWaitStrategies(),
		testcontainers.WithCmdArgs("-c", "max_locks_per_transaction=512"),
	)
	if err != nil {
		t.Fatalf("start PostgreSQL/AGE container: %v", err)
	}
	t.Cleanup(func() {
		if err := testcontainers.TerminateContainer(container); err != nil {
			t.Errorf("terminate PostgreSQL/AGE container: %v", err)
		}
	})

	adminURL, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("get PostgreSQL connection string: %v", err)
	}
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect as PostgreSQL administrator: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	bootstrapImportTestRoles(ctx, t, admin)
	migrationURL := importTestRoleURL(t, adminURL, "migrator", "migrator-secret")
	if err := database.Migrate(ctx, migrationURL); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	runtimeURL := importTestRoleURL(t, adminURL, "api_runtime", "runtime-secret")
	pool, err := database.OpenPool(ctx, config.DatabaseConfig{
		URL: runtimeURL, MaxConnections: 4, MinConnections: 0,
		MaxConnectionLifetime: time.Minute, MaxConnectionIdleTime: time.Minute,
		HealthCheckPeriod: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("open runtime pool: %v", err)
	}
	t.Cleanup(pool.Close)

	repository := NewRepository(pool)
	bundles := repositoryTestBundles("rollback")
	plan, err := BuildPlan(bundles, sequenceShortIDGenerator("Rollback1", "Rollback2"))
	if err != nil {
		t.Fatalf("build rollback plan: %v", err)
	}
	plan.FriendLinks[0].TargetHost = "mismatched.invalid"
	if _, err := repository.Import(ctx, plan); err == nil {
		t.Fatal("Import() error = nil, want late friend-link failure")
	}
	assertDirectorySiteCount(ctx, t, pool, 0)

	bundles = repositoryTestBundles("locked")
	plan, err = BuildPlan(bundles, sequenceShortIDGenerator("Locked001", "Locked002"))
	if err != nil {
		t.Fatalf("build lock plan: %v", err)
	}
	lockTransaction, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin advisory lock transaction: %v", err)
	}
	if _, err := lockTransaction.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", importLockName); err != nil {
		t.Fatalf("acquire import advisory lock: %v", err)
	}
	if _, err := repository.Import(ctx, plan); !errors.Is(err, ErrImportRunning) {
		t.Fatalf("locked Import() error = %v, want ErrImportRunning", err)
	}
	if err := lockTransaction.Rollback(ctx); err != nil {
		t.Fatalf("release import advisory lock: %v", err)
	}
	assertDirectorySiteCount(ctx, t, pool, 0)

	bundles = repositoryTestBundles("success")
	service := NewService(repository, sequenceShortIDGenerator("Success01", "Success02"))
	counts, err := service.Import(ctx, bundles)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	wantCounts := Counts{Sites: 2, Feeds: 1, Resources: 2, Tags: 2, SiteTags: 0, SoftwareComponents: 2, Dependencies: 1, SiteComponents: 1, Sources: 3, Origins: 3, FriendLinks: 1}
	if counts != wantCounts {
		t.Fatalf("Import() counts = %#v, want %#v", counts, wantCounts)
	}
	assertDirectorySiteCount(ctx, t, pool, 2)
	var unreviewedCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM site_registry.sites WHERE blog_status = 'UNREVIEWED'").Scan(&unreviewedCount); err != nil || unreviewedCount != 2 {
		t.Fatalf("unreviewed imported sites = %d, want 2: %v", unreviewedCount, err)
	}
	var feedFormat string
	var isDefault bool
	if err := pool.QueryRow(ctx, "SELECT format, is_default FROM blog.site_feeds").Scan(&feedFormat, &isDefault); err != nil {
		t.Fatalf("query imported feed: %v", err)
	}
	if feedFormat != "UNKNOWN" || !isDefault {
		t.Fatalf("feed = (%q, %t), want UNKNOWN default", feedFormat, isDefault)
	}
	var sourceCount, originCount, dependencyCount int
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM site_registry.site_sources),
		       (SELECT count(*) FROM site_registry.site_origins),
		       (SELECT count(*) FROM taxonomy.software_component_dependencies)
	`).Scan(&sourceCount, &originCount, &dependencyCount); err != nil {
		t.Fatalf("query imported relations: %v", err)
	}
	if sourceCount != 3 || originCount != 3 || dependencyCount != 1 {
		t.Fatalf("relations = sources:%d origins:%d dependencies:%d, want 3/3/1", sourceCount, originCount, dependencyCount)
	}
	var hiddenVisibility string
	var hiddenReason *string
	if err := pool.QueryRow(ctx, "SELECT visibility, visibility_reason FROM site_registry.sites WHERE id = $1::uuid", bundles.Blogs.Blogs[1].ID).Scan(&hiddenVisibility, &hiddenReason); err != nil {
		t.Fatalf("query hidden site: %v", err)
	}
	if hiddenVisibility != "HIDDEN" || hiddenReason == nil || *hiddenReason != "HEYBLOG_OLD_CLASSIFICATION_PENDING_REVIEW" {
		t.Fatalf("hidden state = (%q, %v), want review reason", hiddenVisibility, hiddenReason)
	}
	var metadataOrigins int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM site_registry.site_origins WHERE jsonb_array_length(metadata->'input_kinds') > 0").Scan(&metadataOrigins); err != nil {
		t.Fatalf("query origin metadata: %v", err)
	}
	if metadataOrigins != 3 {
		t.Fatalf("origins with metadata = %d, want 3", metadataOrigins)
	}
	var storedGraphEdges int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM directory_graph."FRIEND_LINK"`).Scan(&storedGraphEdges); err != nil {
		t.Fatalf("query stored graph edges: %v", err)
	}
	if storedGraphEdges != 0 {
		t.Fatalf("stored graph edges = %d, want 0", storedGraphEdges)
	}
	var archivedLinks int
	if err := pool.QueryRow(ctx, `SELECT jsonb_array_length(non_blog_reference->'outgoing') FROM site_registry.sites WHERE id=$1::uuid`, bundles.Blogs.Blogs[0].ID).Scan(&archivedLinks); err != nil || archivedLinks != 1 {
		t.Fatalf("archived imported links = %d, want 1: %v", archivedLinks, err)
	}
	var registeredLinks, externalLinks int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE target_site_id IS NOT NULL),
		       count(*) FILTER (WHERE target_site_id IS NULL)
		  FROM directory.list_friend_links($1::uuid, false)
	`, bundles.Blogs.Blogs[0].ID).Scan(&registeredLinks, &externalLinks); err != nil {
		t.Fatalf("query imported friend links: %v", err)
	}
	if registeredLinks != 0 || externalLinks != 0 {
		t.Fatalf("visible friend links = registered:%d external:%d, want unreviewed endpoints to produce 0/0", registeredLinks, externalLinks)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE site_registry.sites
		   SET visibility = 'VISIBLE', visibility_reason = NULL
		 WHERE id = $1::uuid
	`, bundles.Blogs.Blogs[1].ID); err != nil {
		t.Fatalf("make imported graph target visible: %v", err)
	}
	var publicLinks int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM directory.list_friend_links($1::uuid, false)", bundles.Blogs.Blogs[0].ID).Scan(&publicLinks); err != nil || publicLinks != 0 {
		t.Fatalf("visible but unreviewed friend links = %d, want 0: %v", publicLinks, err)
	}
	if _, err := pool.Exec(ctx, "WITH parent AS (UPDATE site_registry.sites SET blog_status = 'BLOG' RETURNING id,blog_status) INSERT INTO blog.blogs(id,name,summary,tag_cascade_id,is_ai_operated) SELECT p.id,b.name,b.summary,b.tag_cascade_id,b.is_ai_operated FROM parent p CROSS JOIN LATERAL jsonb_populate_record(NULL::blog.blogs,site_review.last_profile(p.id)) b WHERE p.blog_status='BLOG'"); err != nil {
		t.Fatalf("classify imported sites as blogs: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM directory.list_friend_links($1::uuid, false) WHERE target_site_id = $2::uuid",
		bundles.Blogs.Blogs[0].ID, bundles.Blogs.Blogs[1].ID).Scan(&publicLinks); err != nil || publicLinks != 0 {
		t.Fatalf("unreviewed archived link became public = %d, want 0: %v", publicLinks, err)
	}
	if _, err := service.Import(ctx, bundles); !errors.Is(err, ErrDirectoryNotEmpty) {
		t.Fatalf("second Import() error = %v, want ErrDirectoryNotEmpty", err)
	}
}

func repositoryTestBundles(_ string) Bundles {
	blogs, graph := testBundleJSON()
	bundles, err := DecodeBundles(blogs, graph)
	if err != nil {
		panic(err)
	}
	return bundles
}

func sequenceShortIDGenerator(values ...string) func() (string, error) {
	index := 0
	return func() (string, error) {
		value := values[index%len(values)]
		index++
		return value, nil
	}
}

func bootstrapImportTestRoles(ctx context.Context, t *testing.T, connection *pgx.Conn) {
	t.Helper()
	if _, err := connection.Exec(ctx, `
		CREATE EXTENSION IF NOT EXISTS age;
		CREATE ROLE migrator LOGIN PASSWORD 'migrator-secret' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
		CREATE ROLE api_runtime LOGIN PASSWORD 'runtime-secret' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
		ALTER ROLE migrator SET session_preload_libraries = 'age';
		ALTER ROLE api_runtime SET session_preload_libraries = 'age';
		REVOKE ALL ON DATABASE heyblog FROM PUBLIC;
		GRANT CONNECT, CREATE, TEMPORARY ON DATABASE heyblog TO migrator;
		GRANT CONNECT ON DATABASE heyblog TO api_runtime;
		GRANT USAGE ON SCHEMA ag_catalog TO migrator;
		CREATE SCHEMA migration AUTHORIZATION migrator;
	`); err != nil {
		t.Fatalf("bootstrap database roles: %v", err)
	}
}

func importTestRoleURL(t *testing.T, raw, username, password string) string {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse PostgreSQL URL: %v", err)
	}
	parsed.User = url.UserPassword(username, password)
	return parsed.String()
}

func assertDirectorySiteCount(ctx context.Context, t *testing.T, pool *pgxpool.Pool, want int) {
	t.Helper()
	var got int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM site_registry.sites").Scan(&got); err != nil {
		t.Fatalf("count directory sites: %v", err)
	}
	if got != want {
		t.Fatalf("directory site count = %d, want %d", got, want)
	}
}
