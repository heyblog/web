//go:build integration

package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/siteaudit"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

func TestAnnotationFriendAdmission(t *testing.T) {
	ctx := t.Context()
	f := newCredentialFixture(t)
	repo := siteaudit.NewRepository(f.pool)
	siteaudit.RegisterAnnotationRoutes(f.router.API, repo, f.auth, credentialWebToken)
	const shortID = "AnnotPost"
	const path = "/api/web/management/site-annotations/" + shortID + "/friend-targets"
	source := insertBlogSite(ctx, t, f.pool, shortID, "Source", "annot-source.example.test")
	q := dbgen.New(f.pool)
	cascades, err := q.ListEnabledSiteTagCascades(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, cascades)
	program, err := q.GetSoftwareComponentByNormalizedName(ctx, "其他")
	require.NoError(t, err)
	input := siteauditConflictSubmission("https://Annot-Target.example.test", siteauditConflictTaxonomy{
		Level1ID: cascades[0].Level1ID.String(), Level2ID: cascades[0].Level2ID.String(),
	}, program.ID.String()).Site
	input.Resources = []siteaudit.ResourceInput{{Kind: "LINK_PAGE", URL: "/friends"}}
	input.Feeds = []siteaudit.FeedInput{{URL: "/feed.xml", Name: "RSS", Format: "RSS", IsDefault: true}}
	input.ProgramDependencies = []siteaudit.ComponentInput{}
	login := func() {
		t.Helper()
		_, tokens, loginErr := f.auth.Login(ctx, "credential_admin", "correct-password", allowLoginAttempt)
		require.NoError(t, loginErr)
		f.access = tokens[0]
	}
	reject := func(in siteaudit.SiteInput, status int, code string) {
		t.Helper()
		body, encodeErr := json.Marshal(in)
		require.NoError(t, encodeErr)
		res := f.request(http.MethodPost, path, string(body))
		require.Equal(t, status, res.Code, res.Body.String())
		var problem struct{ Code string }
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &problem))
		require.Equal(t, code, problem.Code)
	}
	_, err = f.pool.Exec(ctx, "UPDATE identity.users SET role='ADMIN' WHERE id=$1", f.actor)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, "INSERT INTO identity.user_management_permissions(user_id,permission_key) VALUES($1,'site_audit.review')", f.actor)
	require.NoError(t, err)
	login()
	reject(input, http.StatusForbidden, "forbidden")
	_, err = f.pool.Exec(ctx, "UPDATE identity.user_management_permissions SET permission_key='site_annotation.manage' WHERE user_id=$1", f.actor)
	require.NoError(t, err)
	login()

	// Approval fails after the administrative audit was inserted. No pending work may leak.
	custom := input
	custom.Tags = append(custom.Tags, siteaudit.TagInput{SuggestedName: "Unapproved new tag", Role: "TERTIARY"})
	reject(custom, http.StatusForbidden, "taxonomy_permission_required")
	var count int
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FROM site_review.site_audits").Scan(&count))
	require.Zero(t, count)

	same := input
	same.URL = "http://annot-source.example.test/another"
	reject(same, http.StatusUnprocessableEntity, "friend_link_self")
	pending := input
	pending.URL = "https://annot-pending.example.test/"
	service := siteaudit.NewService(siteaudit.Dependencies{Repository: repo, NewShortID: site.NewShortID})
	application, err := service.Submit(ctx, siteaudit.ActionCreate, "", siteaudit.SubmissionInput{Site: pending})
	require.NoError(t, err)
	reject(pending, http.StatusConflict, "friend_submission_pending")
	search := f.request(http.MethodGet, path+"?q=annot-pending.example.test", "")
	require.Equal(t, http.StatusOK, search.Code)
	require.Contains(t, search.Body.String(), `"pending_create":true`)
	require.Contains(t, search.Body.String(), `"external_url"`)
	assertSiteAuditStatus(t, ctx, f.pool, application.AuditID, siteaudit.StatusPending)

	body, err := json.Marshal(input)
	require.NoError(t, err)
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- f.request(http.MethodPost, path, string(body)) }()
	}
	success, duplicate := <-results, <-results
	if success.Code != http.StatusOK {
		success, duplicate = duplicate, success
	}
	require.Equal(t, http.StatusOK, success.Code, success.Body.String())
	require.Equal(t, "private, no-store", success.Header().Get("Cache-Control"))
	require.Equal(t, http.StatusConflict, duplicate.Code, duplicate.Body.String())
	require.Contains(t, duplicate.Body.String(), "site_address_conflict")
	var target siteaudit.AnnotationFriendSite
	require.NoError(t, json.Unmarshal(success.Body.Bytes(), &target))
	require.NotEmpty(t, target.ShortID)
	require.Equal(t, "https://annot-target.example.test/", target.URL)
	require.Equal(t, site.BlogConfirmed, target.BlogStatus)
	require.Equal(t, input.Name, target.Name)
	var recorded bool
	require.NoError(t, f.pool.QueryRow(ctx, `
		SELECT s.blog_status='BLOG' AND s.visibility='VISIBLE' AND s.basic_annotated AND NOT s.friends_annotated
		   AND a.action='CREATE' AND a.status='APPROVED' AND a.source_channel='FRIEND_ANNOTATION'
		   AND a.source_site_id=$2 AND a.reviewed_by=$3 AND a.submitter_user_id IS NULL
		   AND a.final_snapshot->>'short_id'=s.short_id AND src.source_key=a.source_channel
		   AND c.kind='AUDIT_CREATE' AND c.actor_id=$3 AND h.actor_id=$3
		   AND EXISTS(SELECT FROM blog.site_resources WHERE site_id=s.id AND kind='LINK_PAGE')
		   AND EXISTS(SELECT FROM blog.site_feeds WHERE site_id=s.id AND is_default)
		   AND NOT EXISTS(SELECT FROM directory.annotation_outgoing_links($2))
		FROM site_registry.sites s
		JOIN site_review.site_audits a ON a.site_id=s.id
		JOIN site_review.site_changes c ON c.audit_id=a.id
		JOIN site_review.site_annotation_history h ON h.site_audit_id=a.id
		JOIN site_registry.site_origins o ON o.site_id=s.id
		JOIN site_registry.site_sources src ON src.id=o.source_id
		WHERE s.short_id=$1`, target.ShortID, source, f.actor).Scan(&recorded))
	require.True(t, recorded)

	_, err = f.pool.Exec(ctx, "UPDATE site_registry.sites SET blog_status='NON_BLOG' WHERE short_id=$1", target.ShortID)
	require.NoError(t, err)
	reject(input, http.StatusConflict, "site_address_conflict")
	_, err = f.pool.Exec(ctx, "UPDATE site_registry.sites SET blog_status='NON_BLOG' WHERE id=$1", source)
	require.NoError(t, err)
	reject(input, http.StatusConflict, "site_not_blog")
}
