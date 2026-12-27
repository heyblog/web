package examples

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"heyblog.local/edgerequest/proof"
)

func TestProcessCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		consume := Memory(1)
		exp := time.Now().Unix() + 1
		ok, err := consume(t.Context(), "first", exp, "")
		require.NoError(t, err)
		require.True(t, ok)
		ok, err = consume(t.Context(), "first", exp, "")
		require.NoError(t, err)
		require.False(t, ok)
		_, err = consume(t.Context(), "second", exp+1, "")
		require.Error(t, err)
		time.Sleep(time.Second)
		ok, err = consume(t.Context(), "second", exp+1, "")
		require.NoError(t, err)
		require.True(t, ok)
	})
}

func TestOrdinaryVisitors(t *testing.T) {
	v, err := proof.NewVerifier("https://api.example.test"+proof.JWKSPath, Memory(1))
	require.NoError(t, err)
	normal := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	special := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected exception") })
	handler := Middleware(v, "example.test", "monitor", proof.Cloudflare, normal, special)
	for _, token := range []string{"", "invalid"} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = "example.test"
		if token != "" {
			req.Header.Set("X-HeyBlog-Proof", token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusAccepted, rec.Code)
	}
}
