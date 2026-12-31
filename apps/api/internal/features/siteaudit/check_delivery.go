package siteaudit

import (
	"context"
	"errors"
	"time"

	"heyblog-api/internal/features/apikey"

	"github.com/redis/go-redis/v9"
	"heyblog.local/taskprotocol/retry"
)

// A check client can only throttle its own inspections. A target cooldown
// must identify the host through the last consumed grant, never user input.
func checkScope(ctx context.Context) string {
	return "site-check:client:" + checkDigest(apikey.CurrentPrincipal(ctx).ClientID) + ":"
}

const checkReceiptPrefix = "heyblog:edge:v1:received:"

type deliveryQuery struct {
	Attempt string `query:"attempt" required:"true" format:"uuid"`
}
type deliveryResult struct {
	Consumed bool `json:"consumed"`
}

func (r checkRoutes) delivery(ctx context.Context, in *deliveryQuery) (deliveryResult, error) {
	count, err := r.cache.Exists(ctx, checkScope(ctx)+"owner:"+in.Attempt, checkReceiptPrefix+in.Attempt).Result()
	return deliveryResult{Consumed: count == 2}, err
}

type cooldownInput struct {
	Attempt        string `json:"attempt" format:"uuid"`
	PlatformStatus int    `json:"platformStatus"`
	Status         int    `json:"status"`
	Retry          int    `json:"retry" minimum:"0" maximum:"5"`
	RetryAfter     string `json:"retryAfter" maxLength:"128"`
}
type cooldownResult struct {
	RetryAt time.Time `json:"retryAt"`
}

var extendCooldown = redis.NewScript(`
local saved=redis.call('GET',KEYS[2])
if saved then return saved end
local prior=redis.call('GET',KEYS[1])
local at=ARGV[1]
if prior and tonumber(prior)>=tonumber(at) then at=prior
else redis.call('SET',KEYS[1],at,'PXAT',at) end
redis.call('SET',KEYS[2],at,'EX',300)
return at`)

func (r checkRoutes) cooldown(ctx context.Context, input *checkInput[cooldownInput]) (cooldownResult, error) {
	in := input.Body
	var out cooldownResult
	scope := checkScope(ctx)
	platform, err := r.cache.Get(ctx, scope+"owner:"+in.Attempt).Result()
	if errors.Is(err, redis.Nil) {
		return out, checkConflict()
	}
	if err != nil {
		return out, err
	}
	key, status := "platform:"+platform, in.PlatformStatus
	if in.Status != 0 {
		if status != 200 && status != 0 {
			return out, checkInvalid()
		}
		digest, e := r.cache.Get(ctx, checkReceiptPrefix+in.Attempt).Result()
		if errors.Is(e, redis.Nil) {
			return out, checkConflict()
		}
		if e != nil {
			return out, e
		}
		if len(digest) != 64 {
			return out, checkConflict()
		}
		key, status = "host:"+digest, in.Status
	}
	now := time.Now()
	wait := retry.Cooldown(status, in.RetryAfter, now, in.Retry+1)
	if wait == 0 {
		return out, checkInvalid()
	}
	at, err := extendCooldown.Run(ctx, r.cache, []string{scope + key, scope + "reported:" + in.Attempt}, now.Add(wait).UnixMilli()+1).Int64()
	out.RetryAt = time.UnixMilli(at).UTC()
	return out, err
}
