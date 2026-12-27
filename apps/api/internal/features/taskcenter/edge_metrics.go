package taskcenter

import (
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"heyblog-api/internal/platform/apperror"
)

type consumeSample struct {
	elapsed, wait, query, redis time.Duration
	replay                      bool
}

type consumeWindow struct {
	latencies                               []int64
	wait, query, redis                      time.Duration
	success, replays, limited, dependencies int
}

type consumeMetrics struct {
	mu     sync.Mutex
	window consumeWindow
	next   time.Time
}

// Emit disjoint, bounded windows. Never include request or token fields.
func (m *consumeMetrics) record(logger *slog.Logger, s consumeSample, err error) {
	if logger == nil {
		return
	}
	m.mu.Lock()
	w := &m.window
	w.latencies = append(w.latencies, s.elapsed.Microseconds())
	w.wait += s.wait
	w.query += s.query
	w.redis += s.redis
	if err == nil {
		w.success++
	} else if s.replay {
		w.replays++
	} else if cause, ok := errors.AsType[*apperror.Error](err); ok {
		switch cause.Kind() {
		case apperror.KindRateLimited:
			w.limited++
		case apperror.KindUnavailable:
			w.dependencies++
		}
	}
	n := len(w.latencies)
	if n < 1024 && time.Now().Before(m.next) {
		m.mu.Unlock()
		return
	}
	batch := *w
	m.window = consumeWindow{}
	m.next = time.Now().Add(time.Minute)
	m.mu.Unlock()
	slices.Sort(batch.latencies)
	percentile := func(p int) int64 { return batch.latencies[(p*n-1)/100] }
	logger.Info("Edge consume statistics", "event", "edge_consume", "requests", n, "success", batch.success,
		"success_rate", float64(batch.success)/float64(n), "replays", batch.replays, "limited", batch.limited, "dependency_errors", batch.dependencies,
		"p50_us", percentile(50), "p95_us", percentile(95), "p99_us", percentile(99),
		"postgres_wait_total_us", batch.wait.Microseconds(), "postgres_query_total_us", batch.query.Microseconds(), "redis_consume_total_us", batch.redis.Microseconds())
}
