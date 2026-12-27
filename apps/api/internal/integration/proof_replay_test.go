//go:build integration

package integration_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"heyblog.local/edgerequest/proof/examples"
)

func TestSiteProofRedis(t *testing.T) {
	ctx := t.Context()
	cache := newIntegrationRedis(t)
	command := func(ctx context.Context, args ...any) (any, error) {
		result, err := cache.Do(ctx, args...).Result()
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return result, err
	}
	expires := time.Now().Unix() + 60
	var wg sync.WaitGroup
	var successes atomic.Int32
	for range 2 {
		consume := examples.Redis(command, "site", "")
		wg.Go(func() {
			ok, err := consume(ctx, "same-id", expires, "random")
			if err != nil {
				t.Error(err)
			}
			if ok {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, successes.Load())
	require.Equal(t, expires, cache.Do(ctx, "EXPIRETIME", "heyblog:proof:{site}:same-id").Val())
	const key = "heyblog:proof:{site}:challenge:session"
	require.NoError(t, cache.Set(ctx, key, "expected", time.Minute).Err())
	check := examples.Redis(command, "site", "session")
	for _, step := range []struct {
		id, nonce string
		want      bool
	}{
		{"fresh", "wrong", false}, {"same-id", "expected", false}, {"fresh", "expected", true}, {"other", "expected", false},
	} {
		ok, err := check(ctx, step.id, expires, step.nonce)
		require.NoError(t, err)
		require.Equal(t, step.want, ok)
	}
	offline := redis.NewClient(cache.Options())
	require.NoError(t, offline.Close())
	ok, err := examples.Redis(func(ctx context.Context, args ...any) (any, error) { return offline.Do(ctx, args...).Result() }, "site", "")(ctx, "new", expires, "")
	require.Error(t, err)
	require.False(t, ok)
}
