//go:build integration

package integration_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTaskDispatchIntervalPacesTargetsButNotPairedRoutes(t *testing.T) {
	// Given two paths sharing persisted run pacing.
	h := newTaskHarness(t, "monitor")
	insertBlogSite(t.Context(), t, h.fixture.pool, "PacedSite", "Paced site", "paced.example.test")
	configs, err := h.repo.Configurations(t.Context())
	require.NoError(t, err)
	for _, c := range configs {
		if c.Purpose == "monitor" {
			c.Parameters.IntervalMS = 200
			_, err = h.repo.SaveConfiguration(t.Context(), taskAdministrator, c.ID, c.RequestConfigInput)
			require.NoError(t, err)
		}
	}
	insertBlogSite(t.Context(), t, h.fixture.pool, "PacedNext", "Paced next", "next.example.test")
	w := h.start(t)
	first := h.authorization(w, "EO", 0)
	p, err := h.signing.Permit(t.Context(), w.ID, first)
	require.NoError(t, err)
	// When an authorization is retransmitted and another path requests permission.
	repeated, err := h.signing.Permit(t.Context(), w.ID, first)
	require.NoError(t, err)
	require.Equal(t, p.ID, repeated.ID)
	second, err := h.signing.Permit(t.Context(), w.ID, h.authorization(w, "CF", 0))
	require.NoError(t, err)
	// A pair can start together. The following target still observes the interval.
	require.NotEmpty(t, second.ID)
	other, err := h.repo.Claim(t.Context(), h.worker)
	require.NoError(t, err)
	require.NotNil(t, other)
	wait, err := h.signing.Permit(t.Context(), other.ID, h.authorization(other, "CF", 0))
	require.NoError(t, err)
	require.Empty(t, wait.ID)
	require.NotNil(t, wait.RetryAt)
	require.Equal(t, "request_interval", wait.Reason)
	h.now = h.now.Add(200 * time.Millisecond)
	next, err := h.signing.Permit(t.Context(), other.ID, h.authorization(other, "CF", 0))
	require.NoError(t, err)
	require.NotEmpty(t, next.ID)
	var count int
	require.NoError(t, h.fixture.pool.QueryRow(t.Context(), `SELECT count(*) FROM operations.request_attempts WHERE target_id=$1`, w.ID).Scan(&count))
	require.Equal(t, 2, count)
}
