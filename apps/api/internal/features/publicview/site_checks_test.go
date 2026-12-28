package publicview

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/httpapi"
)

func (stub queryStub) ListPublicSiteChecks(context.Context, dbgen.ListPublicSiteChecksParams) ([]dbgen.ListPublicSiteChecksRow, error) {
	return stub.checks, nil
}

func (publicViewReaderStub) SiteChecksByIdentifier(context.Context, SiteIdentifier) (SiteChecks, error) {
	return SiteChecks{Rounds: []SiteCheck{}}, nil
}

func TestSiteChecksRoute(t *testing.T) {
	t.Parallel()
	row := testSite("A1b2C3d4E")
	hidden, removed, other := row, row, row
	hidden.Visibility, removed.Visibility, other.BlogStatus = "HIDDEN", "REMOVED", "UNKNOWN"
	at := timestamp(time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC))
	for _, tc := range []struct {
		name, identifier, token string
		queries                 queryStub
		status                  int
		body                    string
	}{
		{"dual", row.ShortID, testWebToken, queryStub{byShortID: row, checks: []dbgen.ListPublicSiteChecksRow{
			{RoundAt: at, CnOutcome: "OK", GlOutcome: "UNKNOWN"},
		}}, 200, `{"rounds":[{"roundAt":"2026-10-01T12:00:00Z","edgeOne":"OK","cloudflare":"UNKNOWN"}]}`},
		{"hidden direct link", row.ShortID, testWebToken, queryStub{byShortID: hidden, checks: []dbgen.ListPublicSiteChecksRow{
			{RoundAt: at, CnOutcome: "UNKNOWN", GlOutcome: "FAIL", SinglePlatform: "CF"},
			{RoundAt: at, CnOutcome: "UNKNOWN", GlOutcome: "UNKNOWN", SinglePlatform: "EO"},
		}}, 200, `{"rounds":[{"roundAt":"2026-10-01T12:00:00Z","edgeOne":"SKIPPED","cloudflare":"FAIL"},
			{"roundAt":"2026-10-01T12:00:00Z","edgeOne":"UNKNOWN","cloudflare":"SKIPPED"}]}`},
		{"empty", row.ID.String(), testWebToken, queryStub{byID: row}, 200, `{"rounds":[]}`},
		{"removed", row.ShortID, testWebToken, queryStub{byShortID: removed}, 404, ""},
		{"not a blog", row.ShortID, testWebToken, queryStub{byShortID: other}, 404, ""},
		{"missing", row.ShortID, testWebToken, queryStub{byShortIDErr: pgx.ErrNoRows}, 404, ""},
		{"invalid", "bad", testWebToken, queryStub{}, 400, ""},
		{"unauthorized", row.ShortID, "", queryStub{}, 401, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metrics := &recordingMetrics{}
			router := newRouterWithViews(t, testHTTPConfig(), New(tc.queries, metrics))
			request := httptest.NewRequest(http.MethodGet, "/api/web/public/sites/id/"+tc.identifier+"/checks", nil)
			request.Header.Set(httpapi.WebTokenHeader, tc.token)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			require.Equal(t, tc.status, response.Code)
			require.Empty(t, metrics.queries)
			require.Empty(t, metrics.responses)
			if tc.status == http.StatusOK {
				require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
				require.JSONEq(t, tc.body, response.Body.String())
			}
		})
	}
}
