//go:build integration && scale

package integration_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/infrastructure/database"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"heyblog.local/taskprotocol"
)

// From the repository root with Docker running and workspace packages installed:
// mise exec -- go test -timeout=90m -count=1 -v -tags=integration,scale ./apps/api/internal/integration -run '^TestEdgeScale$'
func TestEdgeScale(t *testing.T) {
	for _, sample := range []struct {
		name                    string
		size, parallel, workers int
		dual                    bool
	}{
		{"one", 32, 1, 1, false}, {"four", 64, 4, 2, true}, {"eight", 96, 8, 2, true}, {"sixteen", 128, 16, 4, true},
		// Each dual target occupies two parallel worker sessions.
		{"rotation", 1000, 8, 2, true}, {"single", 10000, 16, 2, false}, {"dual", 10000, 8, 2, true},
	} {
		t.Run(sample.name, func(t *testing.T) {
			bench := startScale(t, sample.size, sample.workers, sample.dual)
			started := time.Now()
			input := bench.schedule.Configuration
			input.Scope, input.Concurrency, input.RunTimeoutSeconds = "all", sample.parallel, 7200
			input.ExcludeSample, input.ForceDual = false, sample.dual
			id, err := bench.repo.Create(t.Context(), taskAdministrator, taskcenter.ManualInput{Kind: "monitor", Configuration: input})
			require.NoError(t, err)
			for range sample.workers {
				startFixture(t, exec.Command("go", "run", "../../../worker/testdata/scale", bench.apiPort, bench.edgePort))
			}
			bench.wait(t, id, sample.parallel, started)
			executions := sample.size
			if sample.dual {
				executions *= 2
			}
			bench.check(t, id, started, sample.size, executions, sample.workers)
		})
	}
}

type scaleFixture struct {
	*taskHarness
	apiPort, edgePort string
	mu                sync.Mutex
	timings           map[string][]time.Duration
	codes             map[int]int
	peakHeap          uint64
	peakRunning       int
	cache             *redis.Client
	rotated           bool
	loseReceipt       atomic.Bool
}

func startScale(t *testing.T, size, workers int, dual bool) *scaleFixture {
	t.Helper()
	h := newTaskHarness(t, "monitor")
	// Mirror production pool settings, including disabled PostgreSQL JIT.
	pool, err := database.OpenPool(t.Context(), config.DatabaseConfig{
		URL: h.fixture.pool.Config().ConnString(), MaxConnections: 20, MinConnections: 2,
		MaxConnectionLifetime: 30 * time.Minute, MaxConnectionIdleTime: 5 * time.Minute, HealthCheckPeriod: time.Minute,
	})
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	h.fixture.pool = pool
	h.repo = taskcenter.NewRepository(h.fixture.pool, time.Now).WithRuntime(make([]byte, 32), true)
	h.signing = taskcenter.NewSigning(h.repo, make([]byte, 32))
	h.execution = taskcenter.NewExecution(h.repo)
	// The Edge adapters use in-memory DNS answers for these simulated sites without external
	// queries. The local adapter verifies the Proof and synthesizes the reply.
	_, err = h.fixture.pool.Exec(t.Context(), `WITH parent AS (INSERT INTO site_registry.sites(short_id,normalized_host,blog_status,access_scope)
        SELECT 'Blog'||lpad(n::text,5,'0'),
        'blog-'||n||'.example.test', 'BLOG', CASE WHEN $2 THEN 'ALL' ELSE 'GL' END
        FROM generate_series(1,$1::integer) n RETURNING id,short_id) INSERT INTO blog.blogs(id,name) SELECT id,short_id FROM parent`, size, dual)
	require.NoError(t, err)
	cache := newIntegrationRedis(t)
	router, err := httpapi.NewRouter(httpapi.Options{Mode: config.ModeProduction, WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 2 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: h.repo, Signing: h.signing, Execution: h.execution, Probes: taskcenter.NewProbes(h.repo, h.signing, cache), Redis: cache, WebToken: "web-token", WorkerToken: "worker-token"})
	bench := &scaleFixture{taskHarness: h, cache: cache, timings: map[string][]time.Duration{}, codes: map[int]int{}}
	// Give each process one initial lease before letting any one worker
	// fill every slot. Subsequent claims race normally.
	first := make(map[string]bool)
	ready := make(chan struct{})
	var started atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Base(r.URL.Path)
		initial := false
		if r.URL.Path == "/api/internal/v1/tasks/claim" && int(started.Load()) < workers {
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var worker taskprotocol.WorkerInput
			if json.Unmarshal(raw, &worker) == nil {
				bench.mu.Lock()
				initial = !first[worker.InstanceID]
				first[worker.InstanceID] = true
				bench.mu.Unlock()
			}
			if !initial {
				select {
				case <-ready:
				case <-r.Context().Done():
					return
				}
			}
		}
		start := time.Now()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, r)
		if name == "consume" && rec.Code == 204 && bench.loseReceipt.Swap(false) {
			// Simulate an upstream API failure after Redis accepted the ID.
			rec = httptest.NewRecorder()
			rec.WriteHeader(503)
		}
		if initial && int(started.Add(1)) == workers {
			close(ready)
		}
		elapsed := time.Since(start)
		bench.mu.Lock()
		bench.timings[name] = append(bench.timings[name], elapsed)
		bench.codes[rec.Code]++
		bench.mu.Unlock()
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(api.Close)
	_, bench.apiPort, err = net.SplitHostPort(api.Listener.Addr().String())
	require.NoError(t, err)
	edge := exec.Command("node", "testdata/edge.mjs", bench.apiPort)
	stdout, err := edge.StdoutPipe()
	require.NoError(t, err)
	startFixture(t, edge)
	scanner := bufio.NewScanner(stdout)
	require.True(t, scanner.Scan(), "local Edge failed to start")
	bench.edgePort = scanner.Text()
	_, err = strconv.ParseUint(bench.edgePort, 10, 16)
	require.NoError(t, err)
	return bench
}

func startFixture(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	input, err := cmd.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = input.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("%s fixture failed: %v", path.Base(cmd.Path), err)
		}
	})
}

func (s *scaleFixture) wait(t *testing.T, id string, parallel int, started time.Time) {
	t.Helper()
	lastProgress := started
	lastCount := 0
	for {
		var running, finished, failed int
		var done bool
		err := s.fixture.pool.QueryRow(t.Context(), `SELECT count(*) FILTER(WHERE state='running'),
           count(finished_at),count(*) FILTER(WHERE finished_at IS NOT NULL AND state<>'succeeded'),
           (SELECT finished_at IS NOT NULL FROM operations.runs WHERE id=$1) FROM operations.targets WHERE run_id=$1`, id).Scan(&running, &finished, &failed, &done)
		require.NoError(t, err)
		s.peakRunning = max(s.peakRunning, running)
		require.LessOrEqual(t, running, parallel)
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		s.peakHeap = max(s.peakHeap, mem.HeapAlloc)
		if failed > 0 || time.Since(lastProgress) > 45*time.Second {
			var failure string
			_ = s.fixture.pool.QueryRow(t.Context(), `SELECT reason FROM operations.targets WHERE run_id=$1 AND finished_at IS NOT NULL AND state<>'succeeded' LIMIT 1`, id).Scan(&failure)
			s.mu.Lock()
			defer s.mu.Unlock()
			t.Fatalf("finished=%d failed=%d first_reason=%s HTTP=%v timings=%s", finished, failed, failure, s.codes, s.summary())
		}
		if !s.rotated && finished >= 500 && !done {
			s.rotate(t)
		}
		if done {
			return
		}
		if finished != lastCount {
			if finished/500 != lastCount/500 || lastCount == 0 {
				t.Logf("finished=%d active=%d elapsed=%s", finished, running, time.Since(started).Round(time.Millisecond))
			}
			lastProgress, lastCount = time.Now(), finished
		}
		time.Sleep(time.Second / 5)
	}
}

func (s *scaleFixture) summary() string {
	var summary string
	for _, name := range []string{"claim", "authorize", "sent", "consume", "report", "finish", "heyblog-edge-jwks.json", "heyblog-proof-jwks.json"} {
		samples := slices.Clone(s.timings[name])
		if n := len(samples); n > 0 {
			slices.Sort(samples)
			summary += fmt.Sprintf(" %s n=%d p50/p95/p99=%s/%s/%s", name, n, samples[(n*50-1)/100].Round(time.Microsecond), samples[(n*95-1)/100].Round(time.Microsecond), samples[(n*99-1)/100].Round(time.Microsecond))
		}
	}
	return summary
}

func (s *scaleFixture) check(t *testing.T, id string, started time.Time, size, executions, workers int) {
	t.Helper()
	elapsed := time.Since(started)
	var targets, rounds, attempts, distinct, accepted, instances int
	require.NoError(t, s.fixture.pool.QueryRow(t.Context(), `SELECT
        (SELECT count(*) FROM operations.targets WHERE run_id=$1 AND state='succeeded' AND usable),
        (SELECT count(*) FROM monitoring.site_monitoring_rounds),
        count(*),count(DISTINCT (a.platform,a.target_id)),
        count(*) FILTER(WHERE a.accepted AND a.signed AND a.state='received' AND a.response_meta->>'outcome'='OK'
            AND s.authorized AND s.sent AND s.received AND s.succeeded AND NOT s.unknown),count(DISTINCT a.worker_id)
        FROM operations.request_attempts a JOIN operations.targets t ON t.id=a.target_id
        JOIN operations.request_statistics s ON s.attempt_id=a.id WHERE t.run_id=$1`, id).Scan(&targets, &rounds, &attempts, &distinct, &accepted, &instances))
	s.mu.Lock()
	defer s.mu.Unlock()
	t.Logf("%s/%s CPUs=%d workers=%d active_workers=%d peak_targets=%d peak_API_heap_MiB=%.1f targets=%d executions=%d accepted=%d elapsed=%s executions/s=%.1f HTTP=%v%s", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), workers, instances, s.peakRunning, float64(s.peakHeap)/(1<<20), targets, attempts, accepted, elapsed.Round(time.Millisecond), float64(attempts)/elapsed.Seconds(), s.codes, s.summary())
	require.Equal(t, []int{size, size, executions, executions, executions}, []int{targets, rounds, attempts, distinct, accepted})
	if size >= 1000 {
		require.True(t, s.rotated)
		executions++ // pairing challenge
		if elapsed > 310*time.Second {
			require.Greater(t, s.codes[304], 0)
		}
	}
	require.Equal(t, executions, s.codes[204])
	require.Zero(t, s.codes[429])
	require.Equal(t, workers, instances)
	samples := s.timings["consume"]
	require.Len(t, samples, executions)
	slices.Sort(samples)
	require.LessOrEqual(t, samples[(len(samples)*95-1)/100], 100*time.Millisecond)
	require.LessOrEqual(t, samples[(len(samples)*99-1)/100], 300*time.Millisecond)
}

type localPairing string

func (e localPairing) RoundTrip(req *http.Request) (*http.Response, error) {
	local := req.Clone(req.Context())
	local.URL.Scheme = "http"
	local.URL.Host = "127.0.0.1:" + string(e)
	return (&http.Transport{DisableKeepAlives: true}).RoundTrip(local)
}

func (s *scaleFixture) rotate(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	repo := s.repo.WithEdgeTransport(localPairing(s.edgePort))
	connections, err := repo.EdgeConnections(ctx)
	require.NoError(t, err)
	pending, err := repo.EdgeGenerate(ctx, s.actor, "CF", connections[0].Revision)
	require.NoError(t, err)
	paired, err := repo.EdgeVerify(ctx, s.cache, s.actor, "CF", pending.Revision, connections[0].URL)
	require.NoError(t, err)
	require.NotNil(t, paired.ActivationNotBefore)
	// Workers continue executing with the active key while the new key is published.
	time.Sleep(time.Until(*paired.ActivationNotBefore))
	active, err := repo.EdgeActivate(ctx, s.actor, "CF", paired.Revision)
	require.NoError(t, err)
	require.Equal(t, pending.Pending.JWK.KeyID, active.Active.JWK.KeyID)
	s.rotated = true
}
