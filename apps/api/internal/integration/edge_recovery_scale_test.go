//go:build integration && scale

package integration_test

import (
	"context"
	"heyblog-api/internal/features/databasebackup"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"heyblog-api/internal/features/taskcenter"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func (s *scaleFixture) runSmall(t *testing.T) string {
	t.Helper()
	// Allow one retry so a mistaken retry of an ambiguous send is observable.
	_, err := s.fixture.pool.Exec(t.Context(), `UPDATE operations.request_configs SET parameters=parameters||'{"timeout_seconds":1,"retries":1}'::jsonb WHERE purpose='monitor'`)
	require.NoError(t, err)
	c := s.schedule.Configuration
	c.Scope, c.Concurrency, c.ForceDual, c.ExcludeSample = "all", 1, false, false
	id, err := s.repo.Create(t.Context(), taskAdministrator, taskcenter.ManualInput{Kind: "monitor", Configuration: c})
	require.NoError(t, err)
	return id
}

func (s *scaleFixture) completeSmall(t *testing.T, id string) {
	t.Helper()
	startFixture(t, exec.Command("go", "run", "../../../worker/testdata/scale", s.apiPort, s.edgePort))
	require.Eventually(t, func() bool {
		var done bool
		return s.fixture.pool.QueryRow(t.Context(), `SELECT finished_at IS NOT NULL FROM operations.runs WHERE id=$1`, id).Scan(&done) == nil && done
	}, 30*time.Second, 100*time.Millisecond)
}

func TestEdgeScaleMixed(t *testing.T) {
	s := startScale(t, 3, 1, true)
	_, err := s.fixture.pool.Exec(t.Context(), `UPDATE site_registry.sites SET base_path=CASE short_id WHEN 'Blog00001' THEN '/redirect' WHEN 'Blog00002' THEN '/timeout' ELSE '/retry' END`)
	require.NoError(t, err)
	id := s.runSmall(t)
	s.completeSmall(t, id)
	var targets, received, retries, redirects, timeouts, errors int
	require.NoError(t, s.fixture.pool.QueryRow(t.Context(), `SELECT
        (SELECT count(*) FROM operations.targets WHERE state='succeeded' AND usable),
        count(*) FILTER(WHERE accepted AND signed AND state='received'),
        count(*) FILTER(WHERE logical_retry=1 AND response_meta->>'outcome'='OK'),
        count(*) FILTER(WHERE hop=1 AND parent_id IS NOT NULL AND response_meta->>'outcome'='OK'),
        count(*) FILTER(WHERE response_meta->'evaluation'->>'reason'='target_timeout'),
        count(*) FILTER(WHERE response_meta->>'status'='502')
        FROM operations.request_attempts`).Scan(&targets, &received, &retries, &redirects, &timeouts, &errors))
	require.Equal(t, []int{3, 12, 4, 2, 2, 2}, []int{targets, received, retries, redirects, timeouts, errors})
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.timings["consume"], 12)
	require.Equal(t, 12, s.codes[204])
}

func TestEdgeScaleInterrupt(t *testing.T) {
	s := startScale(t, 1, 1, false)
	id := s.runSmall(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "run", "../../../worker/testdata/scale", s.apiPort, s.edgePort, "interrupt")
	input, err := cmd.StdinPipe()
	require.NoError(t, err)
	defer func() { _ = input.Close() }()
	require.NoError(t, cmd.Run())
	// Expedite lease expiry, retaining the actual persisted send and worker fence.
	tag, err := s.fixture.pool.Exec(t.Context(), `UPDATE operations.targets SET lease_until=now()-interval '1 second' WHERE state='running'`)
	require.NoError(t, err)
	require.EqualValues(t, 1, tag.RowsAffected())
	s.completeSmall(t, id)
	var recovered, attempts int
	require.NoError(t, s.fixture.pool.QueryRow(t.Context(), `SELECT
        count(*) FILTER(WHERE t.recoveries=1 AND t.worker_id<>a.worker_id AND t.lease_token<>a.lease_token
             AND t.state='failed' AND a.state='unknown' AND s.sent AND s.unknown),
        count(*) FROM operations.request_attempts a JOIN operations.targets t ON t.id=a.target_id
        JOIN operations.request_statistics s ON s.attempt_id=a.id`).Scan(&recovered, &attempts))
	require.Equal(t, []int{1, 1}, []int{recovered, attempts})
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.timings["consume"], 1)
	require.Equal(t, 1, s.codes[204])
}

// Drop only the first replay script. Redis remains live for rate limiting
// and for all subsequent requests, so the next target must recover.
type redisInterruption struct{ failed atomic.Bool }

func (*redisInterruption) DialHook(next redis.DialHook) redis.DialHook { return next }
func (*redisInterruption) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (f *redisInterruption) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "evalsha" && len(cmd.Args()) > 3 && cmd.Args()[2] == 2 && !f.failed.Swap(true) {
			return io.ErrUnexpectedEOF
		}
		return next(ctx, cmd)
	}
}

func TestEdgeScaleDependencies(t *testing.T) {
	s := startScale(t, 3, 1, false)
	outage := new(redisInterruption)
	s.cache.AddHook(outage)
	s.loseReceipt.Store(true)
	id := s.runSmall(t)
	s.completeSmall(t, id)
	require.True(t, outage.failed.Load())
	require.False(t, s.loseReceipt.Load())
	var attempts, platform, ok int
	require.NoError(t, s.fixture.pool.QueryRow(t.Context(), `SELECT count(*),
        count(*) FILTER(WHERE response_meta->>'platform_status'='503' AND response_meta->>'outcome'='UNKNOWN' AND response_meta->>'error_kind'='platform'),
        count(*) FILTER(WHERE response_meta->>'outcome'='OK') FROM operations.request_attempts`).Scan(&attempts, &platform, &ok))
	require.Equal(t, []int{3, 2, 1}, []int{attempts, platform, ok})
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.timings["consume"], 3)
	require.Equal(t, 2, s.codes[503])
	require.Equal(t, 1, s.codes[204])
}

// Run across a real JWKS freshness boundary, even on hosts fast enough to
// finish both large batches within five minutes.
func TestEdgeScaleLong(t *testing.T) {
	const size = 65
	s := startScale(t, size, 1, true)
	_, err := s.fixture.pool.Exec(t.Context(), `UPDATE operations.request_configs SET parameters=jsonb_set(parameters,'{interval_ms}','4900') WHERE purpose='monitor'`)
	require.NoError(t, err)
	started := time.Now()
	c := s.schedule.Configuration
	c.Scope, c.Concurrency, c.ForceDual, c.ExcludeSample, c.RunTimeoutSeconds = "all", 1, true, false, 900
	id, err := s.repo.Create(t.Context(), taskAdministrator, taskcenter.ManualInput{Kind: "monitor", Configuration: c})
	require.NoError(t, err)
	startFixture(t, exec.Command("go", "run", "../../../worker/testdata/scale", s.apiPort, s.edgePort))
	s.wait(t, id, 1, started)
	s.check(t, id, started, size, 2*size, 1)
	var span float64
	require.NoError(t, s.fixture.pool.QueryRow(t.Context(), `SELECT EXTRACT(EPOCH FROM max(created_at)-min(created_at)) FROM operations.request_attempts`).Scan(&span))
	require.Greater(t, span, 300.0)
	s.mu.Lock()
	defer s.mu.Unlock()
	require.GreaterOrEqual(t, s.codes[304], 3) // both executors and the site verifier
}

type platformPairing struct {
	localPairing
	platform string
}

func (p platformPairing) RoundTrip(req *http.Request) (*http.Response, error) {
	local := req.Clone(req.Context())
	local.Header.Set("X-Fixture-Platform", p.platform)
	return p.localPairing.RoundTrip(local)
}

func TestEdgeScaleLiveWorkerRecoversAfterOverwriteAndInitialization(t *testing.T) {
	ctx := t.Context()
	s := startScale(t, 1, 1, false)
	startFixture(t, exec.Command("go", "run", "../../../worker/testdata/scale", s.apiPort, s.edgePort))
	var workerID string
	waitForWorker := func() {
		t.Helper()
		var current string
		require.Eventually(t, func() bool {
			return s.fixture.pool.QueryRow(ctx, `SELECT w.id::text FROM operations.workers w
    JOIN runtime_cache.worker_platforms p ON p.worker_id=w.id
    WHERE w.version='scale' AND NOT w.draining`).Scan(&current) == nil
		}, 40*time.Second, 100*time.Millisecond)
		if workerID != "" {
			require.Equal(t, workerID, current)
		}
		workerID = current
	}
	waitForWorker()
	svc := databasebackup.New(s.fixture.pool)
	file, err := svc.Export(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close(); _ = os.Remove(file.Name()) })
	preview, err := svc.Inspect(ctx, file, s.actor)
	require.NoError(t, err)
	_, err = svc.Restore(ctx, file, s.actor, preview.SHA256, s.actor)
	require.NoError(t, err)
	waitForWorker()
	job, err := svc.CommittedJob(ctx, s.actor)
	require.NoError(t, err)
	require.NoError(t, svc.InitializeTasks(ctx, s.actor, job.ID))
	waitForWorker()
	// Re-establish both paths using the local Edge adapters and real challenge consumption.
	for _, platform := range []string{"CF", "EO"} {
		repo := s.repo.WithEdgeTransport(platformPairing{localPairing(s.edgePort), platform})
		pending, err := repo.EdgeGenerate(ctx, s.actor, platform, 1)
		require.NoError(t, err)
		paired, err := repo.EdgeVerify(ctx, s.cache, s.actor, platform, pending.Revision, "https://edge.example.test/v1/execute")
		require.NoError(t, err)
		require.NotNil(t, paired.ActivationNotBefore)
		time.Sleep(time.Until(*paired.ActivationNotBefore))
		enabled, err := repo.EdgeActivate(ctx, s.actor, platform, paired.Revision)
		require.NoError(t, err)
		require.True(t, enabled.Enabled)
		require.Equal(t, pending.Pending.JWK.KeyID, enabled.Active.JWK.KeyID)
	}
	key, err := s.signing.Generate(ctx, s.actor)
	require.NoError(t, err)
	for _, action := range []string{"publish", "activate"} {
		require.NoError(t, s.signing.Transition(ctx, s.actor, key, action))
	}
	configs, err := s.repo.Configurations(ctx)
	require.NoError(t, err)
	for _, c := range configs {
		if c.Purpose == "monitor" {
			c.Enabled = true
			_, err = s.repo.SaveConfiguration(ctx, taskAdministrator, c.ID, c.RequestConfigInput)
			require.NoError(t, err)
			s.schedule.Configuration.RequestConfigID = c.ID
		}
	}
	run := s.runSmall(t)
	require.Eventually(t, func() bool {
		var complete bool
		return s.fixture.pool.QueryRow(ctx, `SELECT count(*)>0 AND bool_and(a.worker_id=$2 AND t.state='succeeded')
    FROM operations.targets t JOIN operations.request_attempts a ON a.target_id=t.id WHERE t.run_id=$1`, run, workerID).Scan(&complete) == nil && complete
	}, 35*time.Second, 100*time.Millisecond)
}
