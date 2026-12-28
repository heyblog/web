//go:build integration

package integration_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"heyblog-api/internal/domain/proof"
	"heyblog-api/internal/features/taskcenter"

	edgeclient "heyblog.local/edgerequest"
	"heyblog.local/taskprotocol"

	"github.com/stretchr/testify/require"
)

func TestRequestSigningCurrentPolicyRotationAndConcurrentRequests(t *testing.T) {
	// Given active signing material, without a request quota.
	h := newTaskHarness(t, "monitor")
	actor := h.actor
	key, err := h.signing.Generate(t.Context(), actor)
	require.NoError(t, err)
	require.Error(t, h.signing.Transition(t.Context(), actor, key, "activate"))
	for _, action := range []string{"publish", "activate"} {
		require.NoError(t, h.signing.Transition(t.Context(), actor, key, action))
	}
	for i := range 8 {
		insertBlogSite(t.Context(), t, h.fixture.pool, fmt.Sprintf("Sign%05d", i), "Signing", fmt.Sprintf("sign-%d.example.test", i))
	}
	_, err = h.fixture.pool.Exec(t.Context(), `UPDATE operations.schedules SET configuration=jsonb_set(configuration,'{concurrency}','8') WHERE id=$1`, h.schedule.ID)
	require.NoError(t, err)
	first := h.start(t)
	work := []*taskprotocol.Work{first}
	for range 7 {
		w, err := h.repo.Claim(t.Context(), h.worker)
		require.NoError(t, err)
		require.NotNil(t, w)
		work = append(work, w)
	}
	var wg sync.WaitGroup
	tokens := make(chan string, 8)
	// When concurrent authorized requests use the current live key.
	for _, w := range work {
		wg.Go(func() {
			permit, err := h.signing.Permit(t.Context(), w.ID, h.authorization(w, "CF", 0))
			if err != nil {
				t.Error(err)
				return
			}
			token := string(permit.Headers["X-Heyblog-Proof"])
			if token == "" || !strings.HasSuffix(string(permit.Headers["User-Agent"]), " HeyBlog-Proof/"+token) {
				t.Error("UA and proof header mismatch")
			}
			tokens <- token
		})
	}
	wg.Wait()
	require.Len(t, tokens, 8)
	token := <-tokens
	check, err := h.signing.Verify(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, "valid", check.Status)
	require.Equal(t, key, check.KeyID)
	require.Equal(t, "monitor", check.Claims.Purpose)
	other, err := h.signing.Permit(t.Context(), first.ID, h.authorization(first, "EO", 0))
	require.NoError(t, err)
	eo, err := h.signing.Verify(t.Context(), string(other.Headers["User-Agent"]))
	require.NoError(t, err)
	require.Equal(t, key, eo.KeyID)
	require.Equal(t, proof.EdgeOne, eo.Claims.Platform)
	require.NotEqual(t, check.Claims.ID, eo.Claims.ID)
	status, err := h.signing.Status(t.Context())
	require.NoError(t, err)
	require.Len(t, status.Previews, 8)
	var total int64
	for _, stat := range status.Stats {
		total += stat.Issued
	}
	require.Equal(t, int64(9), total)
	next, err := h.signing.Generate(t.Context(), actor)
	require.NoError(t, err)
	for _, action := range []string{"publish", "activate"} {
		require.NoError(t, h.signing.Transition(t.Context(), actor, next, action))
	}
	check, err = h.signing.Verify(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, "valid", check.Status)
	require.NoError(t, h.signing.Transition(t.Context(), actor, key, "revoke"))
	check, err = h.signing.Verify(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, "revoked", check.Status)
	// Then disabling signing fails closed, rather than downgrading existing signed configurations.
	p, err := h.signing.Policy(t.Context())
	require.NoError(t, err)
	p.Enabled = false
	require.NoError(t, h.signing.SetPolicy(t.Context(), actor, p))
	_, err = h.signing.Permit(t.Context(), first.ID, h.authorization(first, "CF", 0))
	var failure *edgeclient.Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, edgeclient.Signature, failure.Kind)
}

func TestSigningRejectsOversizedFinalHeadersBeforeAuthorization(t *testing.T) {
	// Given a long path that makes the signed headers exceed the header limit.
	h := newTaskHarness(t, "monitor")
	insertBlogSite(t.Context(), t, h.fixture.pool, "LongHdr01", "Long headers", "headers.example.test")
	_, err := h.fixture.pool.Exec(t.Context(), `UPDATE site_registry.sites SET base_path=$1 WHERE short_id='LongHdr01'`, "/"+strings.Repeat("a", 5800))
	require.NoError(t, err)
	w := h.start(t)
	// When final proof-bearing headers exceed the bound.
	_, err = h.signing.Permit(t.Context(), w.ID, h.authorization(w, "CF", 0))
	// Then rejection precedes ledger and statistics writes.
	var failure *edgeclient.Error
	if !errors.As(err, &failure) || failure.Kind != edgeclient.Security {
		t.Fatalf("invalid final headers accepted: %v", err)
	}
	var count int
	require.NoError(t, h.fixture.pool.QueryRow(t.Context(), `SELECT count(*) FROM operations.request_attempts`).Scan(&count))
	require.Zero(t, count)
}

func TestSharedSigningMaintenanceAndActivationSafety(t *testing.T) {
	h := newTaskHarness(t, "monitor")
	ctx := t.Context()
	keys, err := h.signing.Keys(ctx, true)
	require.NoError(t, err)
	require.Len(t, keys, 1)
	original := keys[0]
	require.Equal(t, "active", original.State)
	require.NotNil(t, original.ActivatedAt)
	p, err := h.signing.Policy(ctx)
	require.NoError(t, err)
	require.Equal(t, 90, p.RotationDays)
	require.Equal(t, 300, p.TTLSeconds)
	// The new key is readable only under a different master, so it must not retire a working key.
	wrong := taskcenter.NewSigning(h.repo, bytes.Repeat([]byte{1}, 32))
	candidate, err := wrong.Generate(ctx, h.actor)
	require.NoError(t, err)
	require.NoError(t, wrong.Transition(ctx, h.actor, candidate, "publish"))
	require.Error(t, h.signing.Transition(ctx, h.actor, candidate, "activate"))
	h.now = original.ActivatedAt.Add(90 * 24 * time.Hour)
	require.NoError(t, wrong.Maintain(ctx))
	status, err := wrong.Status(ctx)
	require.NoError(t, err)
	require.Equal(t, "signing_key_invalid", status.RotationError)
	require.Contains(t, status.Reasons, "signing_key_invalid")
	var active string
	require.NoError(t, h.fixture.pool.QueryRow(ctx, "SELECT id::text FROM operations.signing_keys WHERE state='active'").Scan(&active))
	require.Equal(t, original.ID, active)
	// Multiple API processes can observe a due rotation; exactly one replacement is created.
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if err := h.signing.Maintain(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	keys, err = h.signing.Keys(ctx, true)
	require.NoError(t, err)
	require.Len(t, keys, 3)
	require.Equal(t, "active", keys[0].State)
	require.NotEqual(t, original.ID, keys[0].ID)
	status, err = h.signing.Status(ctx)
	require.NoError(t, err)
	require.Empty(t, status.RotationError)
	require.Empty(t, status.Reasons)
	require.NotNil(t, status.NextRotationAt)
	require.True(t, status.NextRotationAt.Equal(h.now.Add(90*24*time.Hour)))
	// Emergency revocation cannot be undone by startup or scheduled maintenance.
	require.NoError(t, h.signing.Transition(ctx, h.actor, keys[0].ID, "revoke"))
	require.NoError(t, h.signing.Maintain(ctx))
	reasons, err := h.signing.Readiness(ctx)
	require.NoError(t, err)
	require.Contains(t, reasons, "signing_revoked")
	public, err := h.signing.JWKS(ctx)
	require.NoError(t, err)
	for _, k := range public.Keys {
		require.NotEqual(t, keys[0].ID, k.KeyID)
	}
}
