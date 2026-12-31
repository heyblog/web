package taskcenter

import (
	"strings"
	"testing"
	"time"

	"heyblog-api/internal/domain/proof"

	"github.com/stretchr/testify/require"
	"heyblog.local/taskprotocol"
)

func TestEdgeTokenBindsRequestAndUsesRawSignature(t *testing.T) {
	key, err := proof.GenerateKey()
	require.NoError(t, err)
	now := time.Unix(1700000000, 0)
	token, err := edgeToken(key, "019f033c-2111-7000-9000-000000000001", "https://edge.example/v1/execute", "CF", "execute", edgeBinding("GET", "https://target.example/", "proof"), "019f033c-2111-7000-9000-000000000002", now)
	require.NoError(t, err)
	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)
	require.NotEmpty(t, parts[2])
}

func TestValidEdgeURLRequiresCanonicalExecutePath(t *testing.T) {
	for _, value := range []string{"https://edge.example/v1/execute", "https://edge.example/v1/execute/", "https://edge.example/v1/execute?x=1", "http://edge.example/v1/execute"} {
		if value == "https://edge.example/v1/execute" {
			require.True(t, validEdgeURL(value))
		} else {
			require.False(t, validEdgeURL(value))
		}
	}
}

func TestRedirectWaitKeepsActiveEdgeGrant(t *testing.T) {
	now := time.Unix(1700000000, 0)
	later := now.Add(10 * time.Second)
	permit := taskprotocol.Permit{RetryAt: &later}
	err := waitForDispatch(t.Context(), nil, Lease{}, taskprotocol.Authorization{Hop: 1}, &permit, now)
	require.NoError(t, err)
	require.Equal(t, "request_interval", permit.Reason)
	require.Equal(t, later, *permit.RetryAt)
}

func TestProbeSlashHopStillConsumesRedirectBudget(t *testing.T) {
	r := probeRoute{Work: taskprotocol.ProbeWork{URL: "https://blog.example/blog", MaxRedirects: 1, SameOrigin: true}}
	r.redirect("/blog/")
	require.Equal(t, "https://blog.example/blog/", r.Work.URL)
	require.Equal(t, []int{0}, r.Path.IgnoredRedirects)
	require.Equal(t, []string{"https://blog.example"}, r.Path.Redirects)
	r.redirect("/blog")
	require.Equal(t, "incomplete_redirect", r.Path.ErrorKind)
	require.Equal(t, "FAIL", r.Path.Outcome)
}
