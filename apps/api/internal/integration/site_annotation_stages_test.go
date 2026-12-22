//go:build integration

package integration_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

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
	if !detail.IsAIOperated || detail.QuickAnnotated || detail.BasicAnnotated || detail.FriendsAnnotated || detail.URLInvalid {
		t.Fatalf("AI flag changed annotation stages: %#v", detail.AnnotationSite)
	}
	revision := detail.Revision
	save(siteaudit.AnnotationPatch{IsAIOperated: &ai})
	if detail.Revision != revision {
		t.Fatal("unchanged flag created an annotation revision")
	}
	checkQueue("quick", "pending", true)
	invalid := true
	save(siteaudit.AnnotationPatch{URLInvalid: &invalid})
	if !detail.QuickAnnotated || !detail.URLInvalid || detail.BlogStatus != site.BlogUnreviewed {
		t.Fatalf("flag did not complete quick annotation independently: %#v", detail.AnnotationSite)
	}
	checkQueue("quick", "pending", false)
	checkQueue("quick", "done", true)

	blog := site.BlogConfirmed
	newURL := "https://stages-moved.example.test/"
	save(siteaudit.AnnotationPatch{BlogStatus: &blog, URL: &newURL})
	if detail.URLInvalid || detail.BasicAnnotated || detail.FriendsAnnotated {
		t.Fatalf("address edit should clear invalid flag without completing other stages: %#v", detail.AnnotationSite)
	}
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
	checkQueue("friends", "done", true)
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
	save(siteaudit.AnnotationPatch{IsAIOperated: &marked})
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
	checkReference(0)
}
