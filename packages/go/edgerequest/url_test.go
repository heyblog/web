package edgerequest

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExecute_when_TargetNeedsEquivalentURLNormalization(t *testing.T) {
	cases := []struct{ input, expected string }{
		{"https://example.com", "https://example.com/"},
		{"https://EXAMPLE.com:443/feed", "https://example.com/feed"},
		{"http://EXAMPLE.com:80", "http://example.com/"},
		{"http://example.com:443/feed", "http://example.com:443/feed"},
		{"https://example.com/feed?q='中文'&next=%2Fhome+page", "https://example.com/feed?q=%27%E4%B8%AD%E6%96%87%27&next=%2Fhome+page"},
		{"https://example.com/a%20b?x=%2f", "https://example.com/a%20b?x=%2f"},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			// Given a valid URL whose wire identity must match native Fetch.
			var sent wireRequest
			client, _ := wireClient(t, func(w http.ResponseWriter, r *http.Request) {
				require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
				require.NoError(t, json.NewEncoder(w).Encode(wireResponse{Status: 200}))
			})
			request := probe()
			request.URL = tc.input
			// When the client validates, authorizes and dispatches the target.
			result, err := client.Execute(t.Context(), request)
			// Then both the proof and the wire use the same canonical URL.
			require.NoError(t, err)
			require.Equal(t, tc.expected, sent.URL)
			require.Equal(t, "fresh-1-"+tc.expected, sent.Headers["X-Heyblog-Proof"])
			require.Equal(t, tc.expected, result.FinalURL)
		})
	}
}

func TestExecute_when_RedirectUsesEquivalentOriginSpelling(t *testing.T) {
	// Given an absolute redirect spelling the same origin with a default port.
	var sent []wireRequest
	client, _ := wireClient(t, func(w http.ResponseWriter, r *http.Request) {
		var request wireRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		sent = append(sent, request)
		response := chainResponse("https://EXAMPLE.com:443", "https://example.com/", 200)
		require.NoError(t, json.NewEncoder(w).Encode(response))
	})
	// When the same-origin request follows that redirect.
	result, err := client.Execute(t.Context(), probe())
	// Then its newly authorized hop remains same-origin and Fetch-compatible.
	require.NoError(t, err)
	require.Len(t, sent, 1)
	require.Equal(t, []string{"https://example.com/"}, result.Redirects)
}

func TestExecute_when_PathWouldChangeUnderFetch(t *testing.T) {
	for _, address := range []string{
		"https://example.com/a/%2e%2e/secret",
		"https://example.com/a/../secret",
		`https://example.com/a\secret`,
	} {
		t.Run(address, func(t *testing.T) {
			// Given an ambiguous path which must not be normalized into another resource.
			client, auth := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
				require.NoError(t, json.NewEncoder(w).Encode(wireResponse{Status: 200}))
			})
			request := probe()
			request.URL = address
			// When the client prepares the request.
			result, err := client.Execute(t.Context(), request)
			// Then rejection precedes signing, quota reservation and transport.
			var failure *Error
			require.ErrorAs(t, err, &failure)
			require.Equal(t, Security, failure.Kind)
			require.Zero(t, result.Requests)
			require.Zero(t, auth.calls.Load())
		})
	}
}

func TestTrailingSlashOnly(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		want     bool
	}{
		{"https://a.example", "https://a.example/", true},
		{"https://a.example/blog", "https://A.example:443/blog/", true},
		{"https://a.example/blog/?x=1", "https://a.example/blog?x=1", true},
		{"https://a.example/blog", "https://a.example/blog", false},
		{"https://a.example/blog", "https://a.example/blog//", false},
		{"https://a.example/blog/", "https://a.example/blog//", false},
		{"https://a.example/blog", "https://b.example/blog/", false},
		{"https://a.example/blog", "http://a.example/blog/", false},
		{"https://a.example/blog", "https://a.example:80/blog/", false},
		{"https://a.example/blog", "https://a.example/Blog/", false},
		{"https://a.example/blog%2F", "https://a.example/blog/", false},
		{"https://a.example/blog", "https://a.example/blog/?", false},
		{"https://a.example/blog?a=1&b=2", "https://a.example/blog/?b=2&a=1", false},
		{"https://a.example/blog?q='", "https://a.example/blog/?q=%27", false},
		{"https://a.example/blog", "https://a.example/other/../blog/", false},
	} {
		require.Equal(t, tc.want, TrailingSlashOnly(tc.from, tc.to), tc.from, tc.to)
		require.Equal(t, tc.want, TrailingSlashOnly(tc.to, tc.from), tc.to, tc.from)
	}
}
