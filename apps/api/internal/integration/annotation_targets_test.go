//go:build integration

package integration_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/siteaudit"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/httpapi"
)

func TestAnnotationFriendTargets(t *testing.T) {
	f := newCredentialFixture(t)
	ctx := t.Context()
	repo := siteaudit.NewRepository(f.pool)
	siteaudit.RegisterAnnotationRoutes(f.router.API, repo, f.auth, credentialWebToken)
	const root = "/api/web/management/site-annotations/Source001"
	source := insertBlogSite(ctx, t, f.pool, "Source001", "Source", "source.test")
	insertBlogSite(ctx, t, f.pool, "Target001", "Friendly blog", "target.test")
	insertBlogSite(ctx, t, f.pool, "Target002", "Another", "other.test")
	insertSite(ctx, t, f.pool, "Target003", "Not classified", "unknown.test")
	for i, status := range []string{"NON_BLOG", "HYBRID", "URL_INVALID", "REMOVED"} {
		host := []string{"excluded.test", "hybrid.test", "invalid.test", "removed.test"}[i]
		id := insertBlogSite(ctx, t, f.pool, []string{"Target004", "Target005", "Target006", "Target007"}[i], status, host)
		if status == "REMOVED" {
			_, err := f.pool.Exec(ctx, "UPDATE site_registry.sites SET visibility='REMOVED',visibility_reason='removed' WHERE id=$1", id)
			require.NoError(t, err)
		} else {
			_, err := f.pool.Exec(ctx, "UPDATE site_registry.sites SET blog_status=$2 WHERE id=$1", id, status)
			require.NoError(t, err)
		}
	}
	search := func(q string) string {
		t.Helper()
		res := f.request(http.MethodGet, root+"/friend-targets?q="+q, "")
		require.Equal(t, 200, res.Code, res.Body.String())
		require.Equal(t, "private, no-store", res.Header().Get("Cache-Control"))
		return res.Body.String()
	}
	require.Contains(t, search("Friendly"), "target.test")
	require.Contains(t, search("Target001"), "Friendly blog")
	require.Contains(t, search("source.test"), "\"self\"")
	require.Contains(t, search("New.Test/blog"), "https://new.test/blog")
	require.NotContains(t, search("http://TARGET.test/path"), "external_url")
	get := func() siteaudit.AnnotationDetail {
		t.Helper()
		res := f.request(http.MethodGet, root, "")
		require.Equal(t, 200, res.Code, res.Body.String())
		var detail siteaudit.AnnotationDetail
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &detail))
		return detail
	}
	save := func(status int, hosts ...string) string {
		t.Helper()
		detail := get()
		links := []siteaudit.AnnotationFriendInput{}
		for _, host := range hosts {
			links = append(links, siteaudit.AnnotationFriendInput{TargetURL: "https://" + host + "/", LinkStatus: "ACTIVE"})
		}
		data, err := json.Marshal(map[string]any{"expected_revision": detail.Revision, "friend_version": detail.FriendVersion, "outgoing": links})
		require.NoError(t, err)
		res := f.request(http.MethodPatch, root, string(data))
		require.Equal(t, status, res.Code, res.Body.String())
		return res.Body.String()
	}
	save(200, "target.test", "new.test", "second.test")
	audits := siteaudit.NewService(siteaudit.Dependencies{Repository: repo, NewShortID: site.NewShortID})
	for _, short := range []string{"Target001", "Target002"} {
		_, err := audits.Submit(ctx, siteaudit.ActionDelete, short, siteaudit.SubmissionInput{Reason: "Pending removal"})
		require.NoError(t, err)
	}
	require.Contains(t, search("target.test"), "pending_delete")
	save(200, "target.test", "new.test", "second.test", "third.test")
	var problem httpapi.Problem
	require.NoError(t, json.Unmarshal([]byte(save(422, "new.test", "other.test", "unknown.test", "excluded.test", "hybrid.test", "invalid.test", "removed.test", "source.test", "NEW.test", "127.0.0.1")), &problem))
	require.Equal(t, "friend_endpoint_excluded", problem.Code)
	reasons := []string{}
	for _, issue := range problem.InvalidParams {
		reasons = append(reasons, issue.Reason)
	}
	require.Equal(t, []string{"pending_delete", "unreviewed", "non_blog", "hybrid", "url_invalid", "removed", "self", "duplicate", "invalid_url"}, reasons)
	require.Equal(t, "outgoing[1].target_url", problem.InvalidParams[0].Name)
	require.Len(t, get().Outgoing, 4)
	save(200, "new.test")
	require.Contains(t, save(422, "target.test"), "pending_delete")
	save(200)
	rows, err := dbgen.New(f.pool).ListRecordedOutgoingLinks(ctx, source)
	require.NoError(t, err)
	require.Len(t, rows, 4)
	for _, row := range rows {
		require.Equal(t, "INACTIVE", row.LinkStatus)
	}

	_, err = f.pool.Exec(ctx, "UPDATE site_registry.sites SET blog_status='URL_INVALID' WHERE id=$1", source)
	require.NoError(t, err)
	ref := get().NonBlogReference
	require.NotNil(t, ref)
	require.Empty(t, ref.EligibleOutgoing)
	var found bool
	for _, link := range ref.Outgoing {
		if link.TargetHost == "target.test" {
			require.Equal(t, "pending_delete", link.RestoreBlocker)
			found = true
		}
	}
	require.True(t, found)
}
