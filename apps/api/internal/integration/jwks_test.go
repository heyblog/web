//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"

	"github.com/stretchr/testify/require"
)

func TestPublicJWKS(t *testing.T) {
	h := newTaskHarness(t, "monitor")
	ctx := t.Context()
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: h.repo, Signing: h.signing, WebToken: "web-token"})
	request := func(method, path, tag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("If-None-Match", tag)
		req.Header.Set("Accept", "application/jwk-set+json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	read := func(path string) []string {
		t.Helper()
		res := request("GET", path, "")
		require.Equal(t, 200, res.Code, res.Body.String())
		require.Equal(t, "application/jwk-set+json", res.Header().Get("Content-Type"))
		require.Equal(t, "public, max-age=300", res.Header().Get("Cache-Control"))
		tag := res.Header().Get("ETag")
		require.NotEmpty(t, tag)
		cached := request("GET", path, `"old", W/`+tag)
		require.Equal(t, 304, cached.Code)
		require.Empty(t, cached.Body.Bytes())
		require.Equal(t, tag, cached.Header().Get("ETag"))
		var set map[string][]map[string]string
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &set))
		require.Len(t, set, 1)
		var ids []string
		for _, k := range set["keys"] {
			require.Len(t, k, 7)
			require.Equal(t, "ES256", k["alg"])
			require.Equal(t, "EC", k["kty"])
			require.Equal(t, "P-256", k["crv"])
			require.Equal(t, "sig", k["use"])
			require.Len(t, k["x"], 43)
			require.Len(t, k["y"], 43)
			ids = append(ids, k["kid"])
		}
		return ids
	}
	const edge = "/.well-known/heyblog-edge-jwks.json"
	const proof = "/.well-known/heyblog-proof-jwks.json"
	for _, path := range []string{edge, proof} {
		for _, method := range []string{"POST", "HEAD", "PUT", "OPTIONS", "DELETE"} {
			require.Equal(t, 405, request(method, path, "").Code)
		}
	}
	keys, err := h.signing.Keys(ctx, true)
	require.NoError(t, err)
	old := keys[0].ID
	require.Equal(t, []string{old}, read(proof))
	connections, err := h.repo.EdgeConnections(ctx)
	require.NoError(t, err)
	ids := []string{connections[0].Active.JWK.KeyID, connections[1].Active.JWK.KeyID}
	require.ElementsMatch(t, ids, read(edge))
	previous := request("GET", edge, "").Header().Get("ETag")
	pending, err := h.repo.EdgeGenerate(ctx, h.actor, "CF", connections[0].Revision)
	require.NoError(t, err)
	require.Equal(t, 200, request("GET", edge, previous).Code)
	require.ElementsMatch(t, append(ids, pending.Pending.JWK.KeyID), read(edge))
	_, err = h.repo.EdgeActivate(ctx, h.actor, "CF", pending.Revision)
	require.Error(t, err)
	_, err = h.repo.EdgeDiscard(ctx, h.actor, "CF", pending.Revision)
	require.NoError(t, err)
	require.ElementsMatch(t, ids, read(edge))
	id, err := h.signing.Generate(ctx, h.actor)
	require.NoError(t, err)
	require.Equal(t, []string{old}, read(proof))
	for _, action := range []string{"publish", "activate"} {
		require.NoError(t, h.signing.Transition(ctx, h.actor, id, action))
		require.ElementsMatch(t, []string{old, id}, read(proof))
	}
	require.NoError(t, h.signing.Transition(ctx, h.actor, id, "revoke"))
	require.Equal(t, []string{old}, read(proof))
	h.now = h.now.Add(6 * time.Minute)
	require.Empty(t, read(proof))
}

func TestEdgeSharedReplay(t *testing.T) {
	h := newTaskHarness(t, "monitor")
	cache := newIntegrationRedis(t)
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: h.repo, Signing: h.signing, Redis: cache, WebToken: "web-token"})
	insertBlogSite(t.Context(), t, h.fixture.pool, "JWKS00001", "Proof", "proof.example.test")
	work := h.start(t)
	permit, err := h.signing.Permit(t.Context(), work.ID, h.authorization(work, "CF", 0))
	require.NoError(t, err)
	post := func(path string, body map[string]string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/edge/"+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	challenge := post("challenge", map[string]string{"platform": "CF", "aud": permit.EdgeURL})
	require.Equal(t, 200, challenge.Code)
	var ch struct{ Challenge string }
	require.NoError(t, json.Unmarshal(challenge.Body.Bytes(), &ch))
	require.Len(t, ch.Challenge, 43)
	require.Equal(t, 401, post("consume", map[string]string{"token": string(permit.Headers["X-Heyblog-Proof"])}).Code)
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Go(func() { codes[i] = post("consume", map[string]string{"token": permit.EdgeToken}).Code })
	}
	wg.Wait()
	require.ElementsMatch(t, []int{204, 401, 401, 401, 401, 401, 401, 401}, codes)

	// The test executor calls the same API from a separate request during pairing.
	// Its response alone cannot authorize a key change.
	connections, err := h.repo.EdgeConnections(t.Context())
	require.NoError(t, err)
	pending, err := h.repo.EdgeGenerate(t.Context(), h.actor, "CF", connections[0].Revision)
	require.NoError(t, err)
	pairID := pending.Pending.JWK.KeyID
	var mode atomic.Int32
	var delay atomic.Int32
	entered := make(chan struct{}, 1)
	var challengeValue atomic.Value
	executor := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		aud := "https://" + req.Host + "/v1/execute"
		switch req.URL.Path {
		case "/v1/pair/challenge":
			if d := delay.Load(); d != 0 {
				if d < 0 {
					entered <- struct{}{}
					<-req.Context().Done()
					return
				}
				select {
				case <-time.After(time.Duration(d) * time.Second):
				case <-req.Context().Done():
					return
				}
			}
			res := post("challenge", map[string]string{"platform": "CF", "aud": aud})
			var v struct{ Challenge string }
			if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &v) != nil {
				w.WriteHeader(502)
				return
			}
			challengeValue.Store(v.Challenge)
			_ = json.NewEncoder(w).Encode(map[string]any{"platform": "CF", "challenge": v.Challenge})
		case "/v1/pair/verify":
			token := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
			if mode.Load() != 0 {
				if post("consume", map[string]string{"token": token}).Code != 204 || post("consume", map[string]string{"token": token}).Code != 401 {
					w.WriteHeader(401)
					return
				}
			}
			keys := httptest.NewRecorder()
			router.ServeHTTP(keys, httptest.NewRequest("GET", "/.well-known/heyblog-edge-jwks.json", nil))
			etag := keys.Header().Get("ETag")
			if mode.Load() == 1 {
				etag = "wrong"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"challenge": challengeValue.Load(), "platform": "CF", "kid": pairID,
				"jwks": map[string]any{"refreshed_at": time.Now(), "cache": "revalidated", "etag": etag}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer executor.Close()
	repo := h.repo.WithEdgeTransport(executor.Client().Transport)
	for i := range int32(3) {
		mode.Store(i)
		result, err := repo.EdgeVerify(t.Context(), cache, h.actor, "CF", pending.Revision, executor.URL+"/v1/execute")
		if i < 2 {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, "revalidated", result.Refresh.Cache)
		activated := activateAfterPublication(t, h, result)
		require.Equal(t, pending.Pending.JWK.KeyID, activated.Active.JWK.KeyID)
		require.Equal(t, executor.URL+"/v1/execute", activated.URL)
		require.Nil(t, activated.Retired) // different audience
		pending = activated
	}
	ctx := t.Context()
	for _, seconds := range []int32{9, 11, 13} {
		delay.Store(seconds)
		before := time.Now()
		verified, err := repo.EdgeVerify(ctx, cache, h.actor, "CF", pending.Revision, pending.URL)
		if seconds < 12 {
			require.NoError(t, err)
			require.True(t, verified.LastJWKSCheckOK)
			require.Equal(t, pending.Active.JWK.KeyID, verified.Refresh.KeyID)
			pending = verified
		} else {
			require.Error(t, err)
			require.WithinDuration(t, before.Add(12*time.Second), time.Now(), time.Second)
		}
	}
	persisted, err := taskcenter.NewRepository(h.fixture.pool, time.Now).EdgeConnections(ctx)
	require.NoError(t, err)
	require.Equal(t, pending.Refresh, persisted[0].Refresh)
	require.Equal(t, "timeout", persisted[0].LastJWKSError)
	require.False(t, persisted[0].LastJWKSCheckOK)
	require.True(t, persisted[0].Enabled)
	require.Equal(t, pending.Active, persisted[0].Active)

	delay.Store(-1)
	slow, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := repo.EdgeVerify(slow, cache, h.actor, "CF", pending.Revision, pending.URL)
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("pair did not start")
	}
	// A management mutation must be able to commit during the network wait.
	change, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	_, err = repo.EdgeDisable(change, h.actor, "CF", pending.Revision)
	require.NoError(t, err)
	cancel()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(time.Second):
		t.Fatal("pair cancellation ignored")
	}
	persisted, err = repo.EdgeConnections(ctx)
	require.NoError(t, err)
	require.False(t, persisted[0].Enabled)

}

func activateAfterPublication(t *testing.T, h *taskHarness, paired taskcenter.EdgeConnection) taskcenter.EdgeConnection {
	t.Helper()
	ctx := t.Context()
	require.NotNil(t, paired.ActivationNotBefore)
	require.Equal(t, paired.LastCheckAt.UTC().Add(5*time.Second), *paired.ActivationNotBefore)

	// Simulate an API restart between pairing and the administrator's confirmation.
	repo := taskcenter.NewRepository(h.fixture.pool, func() time.Time { return h.now })
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: repo, WebToken: "web-token",
		Auth: taskRouteActor{auth.User{ID: h.actor, Role: auth.RoleSysAdmin}}})
	activate := func() *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"revision":%d}`, paired.Revision)
		req := httptest.NewRequest("POST", "/api/web/management/tasks/edge/CF/activate", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(httpapi.WebTokenHeader, "web-token")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	for _, elapsed := range []time.Duration{0, 4999 * time.Millisecond} {
		h.now = paired.LastCheckAt.Add(elapsed)
		res := activate()
		require.Equal(t, 409, res.Code)
		var problem struct{ Code string }
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &problem))
		require.Equal(t, "edge_activation_pending", problem.Code)
		rows, err := repo.EdgeConnections(ctx)
		require.NoError(t, err)
		require.Equal(t, paired, rows[0])
		var receipts int
		require.NoError(t, h.fixture.pool.QueryRow(ctx, `SELECT count(*) FROM operations.task_idempotency WHERE scope=$1`, h.actor+":edge:activate:CF").Scan(&receipts))
		require.Zero(t, receipts)
	}
	h.now = *paired.ActivationNotBefore
	res := activate()
	require.Equal(t, 200, res.Code)
	require.Contains(t, res.Body.String(), `"activation_not_before":null`)
	var active taskcenter.EdgeConnection
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &active))
	require.Equal(t, paired.Revision+1, active.Revision)
	require.JSONEq(t, res.Body.String(), activate().Body.String())
	return active
}

func TestJWKSManagementCheck(t *testing.T) {
	h := newTaskHarness(t, "monitor")
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	var calls atomic.Int32
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		if req.URL.Path == "/.well-known/heyblog-edge-jwks.json" {
			http.Redirect(w, req, "/.well-known/heyblog-proof-jwks.json", http.StatusFound)
			return
		}
		router.ServeHTTP(w, req)
	}))
	defer origin.Close()
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{
		Repository: h.repo.WithEdgeTransport(origin.Client().Transport), PublicOrigin: origin.URL,
		Auth: taskRouteActor{auth.User{ID: h.actor, Role: auth.RoleSysAdmin}}, WebToken: "web-token",
	})
	req := httptest.NewRequest("GET", "/api/web/public/request-signing/config", nil)
	req.Header.Set(httpapi.WebTokenHeader, "web-token")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	require.Equal(t, 200, res.Code)
	var public map[string]any
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &public))
	require.Len(t, public, 5)
	require.Equal(t, origin.URL+"/.well-known/heyblog-proof-jwks.json", public["jwks_url"])
	require.Equal(t, "ES256", public["algorithm"])
	require.Equal(t, 300.0, public["max_age_seconds"])
	require.Equal(t, "public, max-age=300", public["cache_control"])
	require.Len(t, public["keys"], 1)
	require.NotContains(t, res.Body.String(), "edge")
	require.NotContains(t, res.Body.String(), `"d":`)
	for _, query := range []string{"", "?live=true"} {
		req := httptest.NewRequest("GET", "/api/web/management/tasks/edge/jwks"+query, nil)
		req.Header.Set(httpapi.WebTokenHeader, "web-token")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, 200, res.Code)
		require.Equal(t, "private, no-store", res.Header().Get("Cache-Control"))
		var checks []struct {
			URL       string
			Available bool
			CheckedAt *time.Time `json:"checked_at"`
			KeyIDs    []string   `json:"key_ids"`
		}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &checks))
		require.Len(t, checks, 2)
		require.Equal(t, origin.URL+"/.well-known/heyblog-proof-jwks.json", checks[0].URL)
		require.Len(t, checks[0].KeyIDs, 1)
		require.Len(t, checks[1].KeyIDs, 2)
		if query == "" {
			require.Zero(t, calls.Load())
			require.Nil(t, checks[0].CheckedAt)
		} else {
			require.Equal(t, int32(2), calls.Load())
			require.NotNil(t, checks[0].CheckedAt)
			require.True(t, checks[0].Available)
			require.False(t, checks[1].Available)
		}
	}
}

func TestProofVerificationRateLimits(t *testing.T) {
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Signing: taskcenter.NewSigning(nil, nil), Redis: newIntegrationRedis(t), WebToken: "web-token"})
	verify := func(session string) int {
		req := httptest.NewRequest("POST", "/api/web/public/request-signing/verify", strings.NewReader(`{"token":"invalid"}`))
		req.Header.Set(httpapi.WebTokenHeader, "web-token")
		req.Header.Set("Content-Type", "application/json")
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "heyblog_access_token", Value: session})
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res.Code
	}
	for _, session := range []string{"session", ""} {
		require.Equal(t, 200, verify(session))
		var status int
		for range 150 {
			status = verify(session)
			if status != 200 {
				break
			}
		}
		require.Equal(t, 429, status)
	}
}

func TestEdgePublicationControls(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	h.now = h.now.Truncate(time.Microsecond)
	rows, err := h.repo.EdgeConnections(ctx)
	require.NoError(t, err)
	prepare := func(c taskcenter.EdgeConnection) taskcenter.EdgeConnection {
		t.Helper()
		pending, err := h.repo.EdgeGenerate(ctx, h.actor, "CF", c.Revision)
		require.NoError(t, err)
		require.Nil(t, pending.ActivationNotBefore)
		_, err = h.fixture.pool.Exec(ctx, `UPDATE operations.edge_connections SET verified_url='https://edge.example.test/v1/execute',
			verified_key_id=pending_key_id,last_check_at=$1,last_check_ok=true,verified_until=$1::timestamptz+interval '5 minutes' WHERE platform='CF'`, h.now)
		require.NoError(t, err)
		rows, err := h.repo.EdgeConnections(ctx)
		require.NoError(t, err)
		require.NotNil(t, rows[0].ActivationNotBefore)
		return rows[0]
	}
	paired := prepare(rows[0])
	discarded, err := h.repo.EdgeDiscard(ctx, h.actor, "CF", paired.Revision)
	require.NoError(t, err)
	require.Nil(t, discarded.Pending)
	require.Nil(t, discarded.ActivationNotBefore)
	require.True(t, discarded.Enabled)
	require.Equal(t, paired.Active, discarded.Active)

	paired = prepare(discarded)
	disabled, err := h.repo.EdgeDisable(ctx, h.actor, "CF", paired.Revision)
	require.NoError(t, err)
	require.False(t, disabled.Enabled)
	require.Nil(t, disabled.ActivationNotBefore)
	discarded, err = h.repo.EdgeDiscard(ctx, h.actor, "CF", disabled.Revision)
	require.NoError(t, err)
	paired = prepare(discarded)
	revoked, err := h.repo.EdgeRevoke(ctx, h.actor, "CF", paired.Revision)
	require.NoError(t, err)
	require.Nil(t, revoked.Active)
	require.Nil(t, revoked.Pending)
	require.Nil(t, revoked.ActivationNotBefore)

	first := prepare(revoked)
	require.Nil(t, first.Active)
	active := activateAfterPublication(t, h, first)
	require.Equal(t, first.Pending, active.Active)
	expiring := prepare(active)
	h.now = *expiring.VerifiedUntil
	rows, err = h.repo.EdgeConnections(ctx)
	require.NoError(t, err)
	require.Nil(t, rows[0].ActivationNotBefore)
	_, err = h.repo.EdgeActivate(ctx, h.actor, "CF", expiring.Revision)
	require.Error(t, err)
}

func TestEdgeRotationAndEmergencyRevoke(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	cache := newIntegrationRedis(t)
	routerFor := func(role auth.Role) http.Handler {
		router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
		require.NoError(t, err)
		taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: h.repo, Signing: h.signing, Redis: cache, WebToken: "web-token", Auth: taskRouteActor{auth.User{ID: h.actor, Role: role}}})
		return router
	}
	admin := routerFor(auth.RoleSysAdmin)
	post := func(handler http.Handler, path string, body any) int {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest("POST", path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(httpapi.WebTokenHeader, "web-token")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res.Code
	}
	consume := func(token string) int { return post(admin, "/api/edge/consume", map[string]string{"token": token}) }
	const targets = 10
	for n := range targets {
		insertBlogSite(ctx, t, h.fixture.pool, fmt.Sprintf("TEST%05d", n), "Proof", fmt.Sprintf("site%d.example.test", n))
	}
	h.now = time.Now().UTC().Add(time.Second)
	cfg := h.schedule.Configuration
	cfg.Scope, cfg.Concurrency, cfg.ForceDual = "all", targets, true
	_, err := h.repo.Create(ctx, taskAdministrator, taskcenter.ManualInput{Kind: "monitor", Configuration: cfg})
	require.NoError(t, err)
	issue := func(platform string) string {
		work, err := h.repo.Claim(ctx, h.worker)
		require.NoError(t, err)
		require.NotNil(t, work)
		permit, err := h.signing.Permit(ctx, work.ID, h.authorization(work, platform, 0))
		require.NoError(t, err)
		require.NotEmpty(t, permit.EdgeToken)
		return permit.EdgeToken
	}
	first, expired := issue("CF"), issue("CF")
	eo := issue("EO")
	connections, err := h.repo.EdgeConnections(ctx)
	require.NoError(t, err)
	rotate := func(rev int) taskcenter.EdgeConnection {
		pending, err := h.repo.EdgeGenerate(ctx, h.actor, "CF", rev)
		require.NoError(t, err)
		_, err = h.fixture.pool.Exec(ctx, `UPDATE operations.edge_connections SET verified_url=url,verified_key_id=pending_key_id,
			last_check_at=$1,last_check_ok=true,verified_until=$1::timestamptz+interval '5 minutes' WHERE platform='CF'`, h.now)
		require.NoError(t, err)
		require.Equal(t, 204, consume(issue("CF")))
		h.now = h.now.Add(5 * time.Second)
		active, err := h.repo.EdgeActivate(ctx, h.actor, "CF", pending.Revision)
		require.NoError(t, err)
		require.Equal(t, pending.Pending, active.Active)
		require.NotNil(t, active.Retired)
		require.Equal(t, 65*time.Second, active.RetiredUntil.Sub(*active.RetiredAt))
		return active
	}
	active := rotate(connections[0].Revision)
	require.Equal(t, connections[0].Active, active.Retired)
	_, err = h.repo.EdgeGenerate(ctx, h.actor, "CF", active.Revision)
	require.Error(t, err)
	published := func() string {
		res := httptest.NewRecorder()
		admin.ServeHTTP(res, httptest.NewRequest("GET", "/.well-known/heyblog-edge-jwks.json", nil))
		require.Equal(t, 200, res.Code)
		return res.Body.String()
	}
	require.Contains(t, published(), active.Retired.JWK.KeyID)
	require.Equal(t, 204, consume(first))
	require.Equal(t, 401, consume(first))
	require.Equal(t, 204, consume(issue("CF")))
	require.Equal(t, 204, consume(eo))
	h.now = h.now.Add(60 * time.Second)
	require.Equal(t, 401, consume(expired))
	h.now = h.now.Add(5 * time.Second)
	require.NotContains(t, published(), active.Retired.JWK.KeyID)
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	old := issue("CF")
	active = rotate(active.Revision)
	fresh := issue("CF")
	other := issue("EO")
	const path = "/api/web/management/tasks/edge/CF/revoke"
	body := map[string]int{"revision": active.Revision}
	require.Equal(t, 403, post(routerFor(auth.RoleAdmin), path, body))
	require.Equal(t, 409, post(admin, path, map[string]int{"revision": 1}))
	require.Equal(t, 200, post(admin, path, body))
	require.Equal(t, 200, post(admin, path, body))
	require.Equal(t, 401, consume(old))
	require.Equal(t, 401, consume(fresh))
	require.Equal(t, 204, consume(other))
	after, err := h.repo.EdgeConnections(ctx)
	require.NoError(t, err)
	require.Equal(t, connections[1], after[1])
	require.NotNil(t, after[0].RevokedAt)
	require.False(t, after[0].Enabled)
	require.Nil(t, after[0].Active)
	require.Nil(t, after[0].Retired)
	require.Nil(t, after[0].Refresh)
	require.Empty(t, after[0].URL)
	events, err := h.repo.EdgeEvents(ctx, "CF")
	require.NoError(t, err)
	count := 0
	for _, event := range events {
		if event.Action == "revoke" && event.Success && event.ActorID == h.actor {
			count++
		}
	}
	require.Equal(t, 1, count)
}
