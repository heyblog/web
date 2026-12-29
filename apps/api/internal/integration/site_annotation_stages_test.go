//go:build integration

package integration_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/siteaudit"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

func TestSiteAnnotationStageQueues(t *testing.T) {
	fixture := newCredentialFixture(t)
	repo := siteaudit.NewRepository(fixture.pool)
	siteaudit.RegisterAnnotationRoutes(fixture.router.API, repo, fixture.auth, credentialWebToken)
	ctx := t.Context()
	const root = "/api/web/management/site-annotations"
	const shortID = "Stage0001"
	const path = root + "/" + shortID
	insertSite(ctx, t, fixture.pool, shortID, "Stage queues site", "stages.example.test")

	read := func(path string, target any) {
		t.Helper()
		res := fixture.request(http.MethodGet, path, "")
		if err := json.Unmarshal(res.Body.Bytes(), target); err != nil || res.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, res.Code, res.Body)
		}
	}
	checkQueue := func(mode, progress string, expected bool) {
		t.Helper()
		var page struct {
			Items []siteaudit.AnnotationSite `json:"items"`
			Total int                        `json:"total"`
		}
		read(root+"?q="+shortID+"&mode="+mode+"&progress="+progress, &page)
		if len(page.Items) != page.Total || (page.Total == 1 && page.Items[0].ShortID == shortID) != expected {
			t.Fatalf("%s %s: unexpected queue %#v", mode, progress, page)
		}
	}
	var detail siteaudit.AnnotationDetail
	read(path, &detail)
	save := func(patch siteaudit.AnnotationPatch) {
		t.Helper()
		patch.ExpectedRevision, patch.FriendVersion = detail.Revision, detail.FriendVersion
		body, err := json.Marshal(patch)
		if err != nil {
			t.Fatal(err)
		}
		res := fixture.request(http.MethodPatch, path, string(body))
		if err := json.Unmarshal(res.Body.Bytes(), &detail); err != nil || res.Code != http.StatusOK {
			t.Fatalf("PATCH %s = %d %s", path, res.Code, res.Body)
		}
	}

	checkQueue("quick", "pending", true)
	checkQueue("friends", "all", false)
	ai := true
	save(siteaudit.AnnotationPatch{IsAIOperated: &ai})
	if !detail.IsAIOperated || detail.QuickAnnotated || detail.BasicAnnotated || detail.FriendsAnnotated {
		t.Fatalf("AI flag changed annotation stages: %#v", detail.AnnotationSite)
	}
	revision := detail.Revision
	save(siteaudit.AnnotationPatch{IsAIOperated: &ai})
	if detail.Revision != revision {
		t.Fatal("unchanged flag created an annotation revision")
	}
	checkQueue("quick", "pending", true)
	invalid := site.BlogURLInvalid
	save(siteaudit.AnnotationPatch{BlogStatus: &invalid})
	if !detail.QuickAnnotated || detail.BlogStatus != invalid {
		t.Fatalf("invalid URL did not complete quick annotation: %#v", detail.AnnotationSite)
	}
	checkQueue("quick", "pending", false)
	checkQueue("quick", "done", true)
	checkQueue("basic", "all", false)
	checkQueue("friends", "all", false)
	var stats siteaudit.AnnotationStats
	read(root+"/stats", &stats)
	require.EqualValues(t, 1, stats.InvalidURLCount)
	require.Equal(t, stats.Annotated, stats.Stages.Quick.Completed)
	require.Equal(t, stats.Total, stats.Unreviewed+stats.Blog+stats.Hybrid+stats.NonBlog+stats.InvalidURLCount)
	var matches struct {
		Items []siteaudit.AnnotationSite
		Total int
	}
	read(root+"?status=URL_INVALID&q="+shortID, &matches)
	require.Equal(t, 1, matches.Total)
	require.Len(t, matches.Items, 1)
	require.Equal(t, invalid, matches.Items[0].BlogStatus)
	read(root+"?status=UNREVIEWED&q="+shortID, &matches)
	require.Zero(t, matches.Total)
	require.Empty(t, matches.Items)

	blog := site.BlogConfirmed
	newURL := "https://stages-moved.example.test/blog/"
	save(siteaudit.AnnotationPatch{BlogStatus: &blog, URL: &newURL})
	if detail.BlogStatus != blog || detail.BasicAnnotated || detail.FriendsAnnotated {
		t.Fatalf("explicit reclassification should update status without completing other stages: %#v", detail.AnnotationSite)
	}
	read(root+"?status=BLOG&q=https://STAGES-moved.example.test/blog/", &matches)
	require.Equal(t, 1, matches.Total)
	require.Len(t, matches.Items, 1)
	checkQueue("friends", "pending", true)
	checkQueue("basic", "pending", true)
	var next siteaudit.AnnotationNext
	read(root+"/next?mode=basic", &next)
	if next.ShortID != shortID {
		t.Fatalf("next pending basic = %q", next.ShortID)
	}

	if !detail.IsAIOperated {
		t.Fatal("classification change cleared AI flag")
	}
	ai = false
	save(siteaudit.AnnotationPatch{IsAIOperated: &ai, Resources: []siteaudit.ResourceInput{{Kind: "LINK_PAGE", URL: newURL}}})
	if detail.IsAIOperated || len(detail.Resources) != 1 || detail.Resources[0].URL != detail.URL || detail.FriendsAnnotated {
		t.Fatalf("unexpected link page or AI annotation: %#v", detail.AnnotationSite)
	}
	save(siteaudit.AnnotationPatch{CompleteStages: []string{"friends"}})
	checkQueue("friends", "done", true)
	checkQueue("basic", "pending", true)
	next = siteaudit.AnnotationNext{}
	read(root+"/next?mode=basic&exclude="+shortID, &next)
	if next.ShortID != "" {
		t.Fatalf("next returned the excluded site: %q", next.ShortID)
	}
	program, err := dbgen.New(fixture.pool).GetSoftwareComponentByNormalizedName(ctx, "其他")
	if err != nil {
		t.Fatal(err)
	}
	save(siteaudit.AnnotationPatch{
		CompleteStages: []string{"basic"}, Program: []siteaudit.ComponentInput{{ID: program.ID.String(), Role: "SITE_PROGRAM"}},
	})
	checkQueue("basic", "done", true)

	hybrid := site.BlogHybrid
	save(siteaudit.AnnotationPatch{BlogStatus: &hybrid})
	checkQueue("basic", "all", false)
	checkQueue("friends", "all", false)
	unreviewed := site.BlogUnreviewed
	save(siteaudit.AnnotationPatch{BlogStatus: &unreviewed})
	if detail.QuickAnnotated || detail.BasicAnnotated || detail.FriendsAnnotated {
		t.Fatalf("unreviewed site retained a completion: %#v", detail.AnnotationSite)
	}
}

func TestSiteAnnotationRepeatedExclusion(t *testing.T) {
	fixture := newCredentialFixture(t)
	repo := siteaudit.NewRepository(fixture.pool)
	siteaudit.RegisterAnnotationRoutes(fixture.router.API, repo, fixture.auth, credentialWebToken)
	ctx := t.Context()
	const path = "/api/web/management/site-annotations/Archive01"
	const host = "archive.example.test"
	const friendHost = "archive-friend.example.test"
	id := insertBlogSite(ctx, t, fixture.pool, "Archive01", "Archive source", host)
	friendID := insertBlogSite(ctx, t, fixture.pool, "Archive02", "Archive friend", friendHost)
	q := dbgen.New(fixture.pool)
	edge := dbgen.UpsertFriendLinkParams{PSourceSiteID: id, PTargetUrl: "https://" + friendHost + "/", PTargetHost: friendHost, PStatus: "ACTIVE"}
	if err := q.UpsertFriendLink(ctx, edge); err != nil {
		t.Fatal(err)
	}
	var detail siteaudit.AnnotationDetail
	res := fixture.request(http.MethodGet, path, "")
	if err := json.Unmarshal(res.Body.Bytes(), &detail); err != nil || res.Code != http.StatusOK ||
		len(detail.Outgoing) != 1 || detail.Outgoing[0].TargetSite == nil || detail.Outgoing[0].TargetSite.Name != "Archive friend" {
		t.Fatalf("initial outgoing friend profile = %d %s", res.Code, res.Body)
	}
	save := func(patch siteaudit.AnnotationPatch) {
		t.Helper()
		patch.ExpectedRevision, patch.FriendVersion = detail.Revision, detail.FriendVersion
		body, err := json.Marshal(patch)
		if err != nil {
			t.Fatal(err)
		}
		res := fixture.request(http.MethodPatch, path, string(body))
		if err := json.Unmarshal(res.Body.Bytes(), &detail); err != nil || res.Code != http.StatusOK {
			t.Fatalf("PATCH %s = %d %s", path, res.Code, res.Body)
		}
	}
	checkReference := func(expected int) {
		t.Helper()
		if len(detail.Outgoing) != 0 || len(detail.Incoming) != 0 ||
			detail.NonBlogReference == nil || len(detail.NonBlogReference.Outgoing) != expected {
			t.Fatalf("excluded reference = %#v, live outgoing = %#v, live incoming = %#v", detail.NonBlogReference, detail.Outgoing, detail.Incoming)
		}
	}
	excluded, blog := site.BlogExcluded, site.BlogConfirmed
	marked := true
	require.NoError(t, q.UpsertFriendLink(ctx, dbgen.UpsertFriendLinkParams{PSourceSiteID: friendID, PTargetUrl: "https://" + host + "/", PTargetHost: host, PStatus: "ACTIVE"}))
	save(siteaudit.AnnotationPatch{IsAIOperated: &marked})
	invalid := site.BlogURLInvalid
	save(siteaudit.AnnotationPatch{BlogStatus: &invalid})
	checkReference(1)
	require.Len(t, detail.NonBlogReference.Incoming, 1)
	require.Equal(t, friendHost, detail.NonBlogReference.Outgoing[0].TargetHost)
	require.Equal(t, "Archive02", detail.NonBlogReference.Incoming[0].SourceShortID)
	_, err := q.ClaimSite(ctx, detail.ShortID)
	require.ErrorIs(t, err, pgx.ErrNoRows)
	save(siteaudit.AnnotationPatch{BlogStatus: &blog})
	checkReference(1)
	require.Len(t, detail.NonBlogReference.Incoming, 1)
	require.Len(t, detail.NonBlogReference.EligibleOutgoing, 1)
	save(siteaudit.AnnotationPatch{Outgoing: []siteaudit.AnnotationFriendInput{detail.NonBlogReference.EligibleOutgoing[0].AnnotationFriendInput}})
	require.Len(t, detail.Outgoing, 1)
	require.Empty(t, detail.Incoming)
	_, err = q.ClaimSite(ctx, detail.ShortID)
	require.NoError(t, err)
	save(siteaudit.AnnotationPatch{BlogStatus: &excluded})
	checkReference(1)
	var archived struct {
		IsAIOperated bool `json:"is_ai_operated"`
	}
	if err := json.Unmarshal(detail.NonBlogReference.Site, &archived); err != nil || !archived.IsAIOperated {
		t.Fatalf("archived profile lost the AI flag: %v", err)
	}
	for _, link := range []dbgen.UpsertFriendLinkParams{
		edge,
		{PSourceSiteID: friendID, PTargetUrl: "https://" + host + "/", PTargetHost: host, PStatus: "INACTIVE"},
	} {
		var dbErr *pgconn.PgError
		if err := q.UpsertFriendLink(ctx, link); !errors.As(err, &dbErr) || dbErr.ConstraintName != "friend_endpoint_excluded" {
			t.Fatalf("recreated link to/from excluded endpoint: %v", err)
		}
	}
	save(siteaudit.AnnotationPatch{BlogStatus: &blog})
	checkReference(1)
	save(siteaudit.AnnotationPatch{BlogStatus: &excluded})
	checkReference(1)
	save(siteaudit.AnnotationPatch{BlogStatus: &blog, CompleteStages: []string{"friends"}})
	checkReference(1)
	save(siteaudit.AnnotationPatch{BlogStatus: &excluded})
	checkReference(1)
}

func TestURLInvalidClassificationMigration(t *testing.T) {
	ctx := t.Context()
	f := newAuditMigrationFixture(t)
	_, err := f.provider.UpTo(ctx, 31)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `
    INSERT INTO identity.users(email,username,display_name,role)
      VALUES ('annotation-migration@example.test','annotation_migration','Migration Admin','SYS_ADMIN');
    INSERT INTO directory.sites(short_id,name,normalized_host,blog_status,url_invalid,basic_annotated,friends_annotated,revision,updated_at)
      SELECT 'Legacy00'||n, 'Legacy site', n||'.example.test', kind, invalid,
             kind='BLOG',kind IN ('BLOG','HYBRID'),3,'2025-07-01'
      FROM (VALUES (1,'UNREVIEWED',true),(2,'BLOG',true),(3,'HYBRID',true),(4,'NON_BLOG',true),
                   (5,'UNREVIEWED',false),(6,'BLOG',false),(7,'HYBRID',false),(8,'NON_BLOG',false)) v(n,kind,invalid);
    SELECT directory.upsert_friend_link(id,'https://6.example.test/','6.example.test','ACTIVE') FROM directory.sites WHERE short_id='Legacy002';
    SELECT directory.upsert_friend_link(id,'https://2.example.test/','2.example.test','ACTIVE') FROM directory.sites WHERE short_id='Legacy006';
    INSERT INTO directory.site_annotation_history(site_id,actor_id,site_revision,source,before_snapshot,after_snapshot,created_at)
      SELECT s.id,u.id,3,'ANNOTATION','{"url_invalid":false}','{"url_invalid":true}','2025-07-01'
      FROM directory.sites s CROSS JOIN identity.users u WHERE s.url_invalid AND u.role='SYS_ADMIN';
    INSERT INTO directory.site_changes(site_id,actor_id,kind,reason,site_revision,before_state,after_state)
      SELECT s.id,u.id,'ANNOTATION','Invalid URL',3,
             jsonb_set(directory.site_change_state(s.id),'{profile,url_invalid}','false'),directory.site_change_state(s.id)
      FROM directory.sites s CROSS JOIN identity.users u WHERE s.short_id='Legacy002' AND u.role='SYS_ADMIN';
    `)
	require.NoError(t, err)
	_, err = f.provider.UpTo(ctx, 42)
	require.NoError(t, err)
	// Verify the legacy classification conversion without consuming the
	// relationships that the subsequent upgrade needs to archive.
	tx, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `SELECT directory.revert_site_state(id,actor_id) FROM site_review.site_changes WHERE kind='ANNOTATION'`)
	require.NoError(t, err)
	restored, err := dbgen.New(tx).GetSiteByShortID(ctx, "Legacy002")
	require.NoError(t, err)
	require.Equal(t, "BLOG", restored.BlogStatus)
	require.True(t, restored.BasicAnnotated && restored.FriendsAnnotated)
	require.NoError(t, tx.Rollback(ctx))
	_, err = f.provider.Up(ctx)
	require.NoError(t, err)
	var statuses, prior []string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT array_agg(blog_status ORDER BY short_id) FROM site_registry.sites WHERE revision=3 AND updated_at='2025-07-01'`).Scan(&statuses))
	require.Equal(t, []string{"URL_INVALID", "URL_INVALID", "URL_INVALID", "URL_INVALID", "UNREVIEWED", "BLOG", "HYBRID", "NON_BLOG"}, statuses)
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT array_agg(before_snapshot->>'blog_status' ORDER BY s.short_id)
        FROM site_review.site_annotation_history h JOIN site_registry.sites s ON s.id=h.site_id
        JOIN identity.users u ON u.id=h.actor_id WHERE h.site_revision=3 AND h.created_at='2025-07-01'
        AND h.after_snapshot='{"blog_status":"URL_INVALID"}' AND u.username='annotation_migration'`).Scan(&prior))
	require.Equal(t, []string{"UNREVIEWED", "BLOG", "HYBRID", "NON_BLOG"}, prior)
	var preserved bool
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT NOT basic_annotated AND NOT friends_annotated
       AND NOT EXISTS(SELECT FROM directory.annotation_outgoing_links(id))
       AND NOT EXISTS(SELECT FROM directory.annotation_incoming_links(normalized_host))
       AND non_blog_reference #>> '{outgoing,0,target_host}'='6.example.test'
       AND non_blog_reference #>> '{incoming,0,source_short_id}'='Legacy006'
       FROM site_registry.sites WHERE short_id='Legacy002'`).Scan(&preserved))
	require.True(t, preserved)
	_, err = f.pool.Exec(ctx, `SELECT directory.revert_site_state(id,actor_id) FROM site_review.site_changes WHERE kind='ANNOTATION'`)
	var dbErr *pgconn.PgError
	require.ErrorAs(t, err, &dbErr)
	require.Equal(t, "site_revert_conflict", dbErr.ConstraintName)
}
