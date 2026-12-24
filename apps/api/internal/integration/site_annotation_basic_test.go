//go:build integration

package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/siteaudit"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

func TestSiteAnnotationBasicCompletionUsesSavedFields(t *testing.T) {
	fixture := newCredentialFixture(t)
	ctx := t.Context()
	const shortID = "Basic0001"
	siteID := insertBlogSite(ctx, t, fixture.pool, shortID, "Basic info", "basic.example.test")
	edit := newBasicAnnotationEditor(t, fixture, shortID)
	edit.save(t, map[string]any{"summary": "A partially annotated site"})
	require.False(t, edit.detail.BasicAnnotated)
	edit.reject(t, map[string]any{"complete_stages": []string{"basic"}}, http.StatusUnprocessableEntity, "annotation_program_required")

	known, err := dbgen.New(fixture.pool).GetSoftwareComponentByNormalizedName(ctx, "其他")
	require.NoError(t, err)
	edit.save(t, map[string]any{"components": []siteaudit.AnnotationSelection{{ID: known.ID.String(), Role: "SITE_PROGRAM"}}})
	require.False(t, edit.detail.BasicAnnotated)

	// The existing cascade is retained during partial edits even if a catalog entry is disabled.
	_, err = fixture.pool.Exec(ctx, `UPDATE directory.tag_cascades SET is_enabled = false
		WHERE id = (SELECT tag_cascade_id FROM directory.sites WHERE id = $1)`, siteID)
	require.NoError(t, err)
	edit.save(t, map[string]any{"summary": "More partial work"})
	edit.reject(t, map[string]any{"complete_stages": []string{"basic"}}, http.StatusUnprocessableEntity, "annotation_classification_required")
	_, err = fixture.pool.Exec(ctx, `UPDATE directory.tag_cascades SET is_enabled = true
		WHERE id = (SELECT tag_cascade_id FROM directory.sites WHERE id = $1)`, siteID)
	require.NoError(t, err)

	edit.save(t, map[string]any{"complete_stages": []string{"basic"}})
	require.True(t, edit.detail.BasicAnnotated)
	edit.save(t, map[string]any{"program": []siteaudit.ComponentInput{}})
	require.Empty(t, edit.detail.Components)
	require.True(t, edit.detail.BasicAnnotated)
}

func TestSiteAnnotationBasicCatalogPermissionAndRollback(t *testing.T) {
	fixture := newCredentialFixture(t)
	ctx := t.Context()
	const shortID = "Basic0002"
	insertBlogSite(ctx, t, fixture.pool, shortID, "Catalog annotation", "basic-catalog.example.test")
	insertBlogSite(ctx, t, fixture.pool, "Basic0003", "Available neighbor", "other-basic.example.test")
	_, err := fixture.pool.Exec(ctx, "UPDATE identity.users SET role='ADMIN' WHERE id=$1", fixture.actor)
	require.NoError(t, err)
	_, err = fixture.pool.Exec(ctx, "INSERT INTO identity.user_management_permissions(user_id,permission_key) VALUES($1,'site_annotation.manage')", fixture.actor)
	require.NoError(t, err)
	_, tokens, err := fixture.auth.Login(ctx, "credential_admin", "correct-password", allowLoginAttempt)
	require.NoError(t, err)
	fixture.access = tokens[0]
	edit := newBasicAnnotationEditor(t, fixture, shortID)
	q := dbgen.New(fixture.pool)
	known, err := q.GetSoftwareComponentByNormalizedName(ctx, "其他")
	require.NoError(t, err)
	open := true
	program := siteaudit.ComponentInput{SuggestedName: "Annotation engine", Role: "SITE_PROGRAM", HomepageURL: "https://engine.example.test/", IsOpenSource: &open}
	dependency := siteaudit.ComponentInput{SuggestedName: "Annotation library", Role: "FRAMEWORK", RepositoryURL: "https://library.example.test/", IsOpenSource: &open}
	newTag := siteaudit.AnnotationTagInput{Role: "TERTIARY", Name: "Annotation topic", Description: "An independently curated topic"}
	fields := map[string]any{
		"tags":                 []siteaudit.AnnotationTagInput{newTag},
		"program":              []siteaudit.ComponentInput{program},
		"program_dependencies": []siteaudit.ComponentInput{dependency},
		"additional_components": []siteaudit.AnnotationSelection{
			{ID: known.ID.String(), Role: "OTHER"},
		},
		"complete_stages": []string{"basic"},
	}
	fields["url"] = "https://other-basic.example.test/"
	edit.reject(t, fields, http.StatusConflict, "site_address_conflict")
	_, err = q.GetTagByNormalizedName(ctx, newTag.Name)
	require.ErrorIs(t, err, pgx.ErrNoRows)
	delete(fields, "url")
	// The URL purpose collision is detected after new catalog associations have been written.
	fields["resources"] = []siteaudit.ResourceInput{{Kind: "SITEMAP", URL: "/"}}
	edit.reject(t, fields, http.StatusUnprocessableEntity, "site_url_purpose_conflict")
	_, err = q.GetTagByNormalizedName(ctx, newTag.Name)
	require.ErrorIs(t, err, pgx.ErrNoRows)
	for _, input := range []siteaudit.ComponentInput{program, dependency} {
		_, err = q.GetSoftwareComponentByNormalizedName(ctx, strings.ToLower(input.SuggestedName))
		require.ErrorIs(t, err, pgx.ErrNoRows)
	}
	fields["resources"] = []siteaudit.ResourceInput{{Kind: "SITEMAP", URL: "/sitemap.xml"}}
	fields["feeds"] = []siteaudit.AnnotationFeed{{FeedInput: siteaudit.FeedInput{Name: "Feed", URL: "/feed.xml", Format: "RSS", IsDefault: true}, IsEnabled: true}}
	edit.save(t, fields)
	require.True(t, edit.detail.BasicAnnotated)
	require.Len(t, edit.detail.Program, 1)
	require.Equal(t, program.SuggestedName, edit.detail.Program[0].Name)
	programID := edit.detail.Program[0].ID
	require.Len(t, edit.detail.ProgramDependencies, 1)
	require.Equal(t, dependency.SuggestedName, edit.detail.ProgramDependencies[0].Name)
	require.Equal(t, dependency.RepositoryURL, edit.detail.ProgramDependencies[0].RepositoryURL)
	require.Contains(t, edit.detail.Components, siteaudit.AnnotationComponent{
		AnnotationSelection: siteaudit.AnnotationSelection{ID: known.ID.String(), Role: "OTHER"}, Name: known.Name,
	})
	require.Equal(t, "https://basic-catalog.example.test/sitemap.xml", edit.detail.Resources[0].URL)
	require.Equal(t, "https://basic-catalog.example.test/feed.xml", edit.detail.Feeds[0].URL)
	createdTag, err := q.GetTagByNormalizedName(ctx, newTag.Name)
	require.NoError(t, err)
	require.Equal(t, newTag.Description, createdTag.Description)
	_, err = fixture.pool.Exec(ctx, "UPDATE directory.tags SET is_enabled=false WHERE id=$1", createdTag.ID)
	require.NoError(t, err)
	edit.reject(t, map[string]any{"tags": []siteaudit.AnnotationTagInput{newTag}}, http.StatusUnprocessableEntity, "annotation_invalid_tags")
	stillDisabled, err := q.GetTagByNormalizedName(ctx, newTag.Name)
	require.NoError(t, err)
	require.False(t, stillDisabled.IsEnabled)

	edit.reject(t, map[string]any{
		"program": []siteaudit.ComponentInput{program}, "program_dependencies": []siteaudit.ComponentInput{dependency},
	}, http.StatusUnprocessableEntity, "annotation_program_already_exists")
	edit.reject(t, map[string]any{
		"program": []siteaudit.ComponentInput{}, "components": []siteaudit.AnnotationSelection{},
	}, http.StatusUnprocessableEntity, "annotation_invalid_components")
	edit.save(t, map[string]any{"program": []siteaudit.ComponentInput{{ID: known.ID.String(), Role: "SITE_PROGRAM"}}})
	require.Len(t, edit.detail.Components, 2)
	require.Empty(t, edit.detail.ProgramDependencies)
	edit.save(t, map[string]any{"program": []siteaudit.ComponentInput{{ID: programID, Role: "SITE_PROGRAM"}}})
	require.Len(t, edit.detail.Components, 2)
	require.Len(t, edit.detail.ProgramDependencies, 1)
	require.Equal(t, dependency.SuggestedName, edit.detail.ProgramDependencies[0].Name)
	require.Contains(t, edit.detail.Tags, siteaudit.AnnotationTag{
		AnnotationSelection: siteaudit.AnnotationSelection{ID: createdTag.ID.String(), Role: "TERTIARY"},
		Name:                newTag.Name, Description: newTag.Description, Level: 3,
	})
}

type basicAnnotationEditor struct {
	fixture credentialFixture
	path    string
	detail  siteaudit.AnnotationDetail
}

func newBasicAnnotationEditor(t *testing.T, fixture credentialFixture, shortID string) *basicAnnotationEditor {
	t.Helper()
	siteaudit.RegisterAnnotationRoutes(fixture.router.API, siteaudit.NewRepository(fixture.pool), fixture.auth, credentialWebToken)
	edit := &basicAnnotationEditor{fixture: fixture, path: "/api/web/management/site-annotations/" + shortID}
	res := fixture.request(http.MethodGet, edit.path, "")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &edit.detail))
	return edit
}

func (edit *basicAnnotationEditor) patch(t *testing.T, fields map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload := map[string]any{"expected_revision": edit.detail.Revision, "friend_version": edit.detail.FriendVersion}
	for key, value := range fields {
		payload[key] = value
	}
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	return edit.fixture.request(http.MethodPatch, edit.path, string(body))
}

func (edit *basicAnnotationEditor) save(t *testing.T, fields map[string]any) {
	t.Helper()
	res := edit.patch(t, fields)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &edit.detail))
}

func (edit *basicAnnotationEditor) reject(t *testing.T, fields map[string]any, status int, code string) {
	t.Helper()
	res := edit.patch(t, fields)
	require.Equal(t, status, res.Code, res.Body.String())
	var problem struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &problem))
	require.Equal(t, code, problem.Code)
}
