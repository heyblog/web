package publicview

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/httpapi"
)

func (publicViewReaderStub) HomeRecentBlogs(context.Context) (HomeRecentBlogs, error) {
	return HomeRecentBlogs{RecentBlogs: []RecentBlog{}}, nil
}

func (stub queryStub) ListHomeRecentBlogs(ctx context.Context, limit int32) ([]dbgen.ListHomeRecentBlogsRow, error) {
	if stub.recentBlogs == nil {
		return nil, nil
	}
	return stub.recentBlogs(ctx, limit)
}

func TestHomeRecentBlogsRoute(t *testing.T) {
	t.Parallel()
	const path = "/api/web/public/home/recent-blogs"
	at := timestamp(time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC))
	metrics := &recordingMetrics{}
	calls := 0
	queries := queryStub{recentBlogs: func(ctx context.Context, limit int32) ([]dbgen.ListHomeRecentBlogsRow, error) {
		require.EqualValues(t, 10, limit)
		calls++
		if calls > 1 {
			return nil, errors.New("private database error")
		}
		return []dbgen.ListHomeRecentBlogsRow{
			{ShortID: "A1b2C3d4E", Name: "A", NormalizedHost: "a.example", ReviewedAt: at},
		}, nil
	}}
	router := newRouterWithViews(t, testHTTPConfig(), New(queries, metrics))
	request := func(handler http.Handler, method, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set(httpapi.WebTokenHeader, token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	require.Equal(t, 401, request(router.Web, http.MethodGet, "").Code)
	require.Equal(t, 405, request(router.Web, http.MethodPost, testWebToken).Code)
	require.Equal(t, 404, request(router.External, http.MethodGet, testWebToken).Code)
	require.Equal(t, 404, request(router.Internal.Ingress, http.MethodGet, testWebToken).Code)
	require.Zero(t, calls)
	response := request(router.Web, http.MethodGet, testWebToken)
	require.Equal(t, 200, response.Code)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.JSONEq(t, `{
        "recentBlogs":[{"shortId":"A1b2C3d4E","name":"A","host":"a.example","approvedAt":"2026-10-01T12:00:00Z"}]}`, response.Body.String())
	require.Empty(t, metrics.queries)
	require.Empty(t, metrics.responses)
	failure := request(router.Web, http.MethodGet, testWebToken)
	require.Equal(t, 500, failure.Code)
	require.NotContains(t, failure.Body.String(), "private database error")
}
