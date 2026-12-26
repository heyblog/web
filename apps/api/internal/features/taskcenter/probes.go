package taskcenter

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"heyblog-api/internal/platform/apperror"

	"heyblog.local/taskprotocol"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	probePrefix    = "tasks:probe:"
	probeLifetime  = 2 * time.Minute
	probeRetention = 30 * time.Minute
)

type Probes struct {
	repo    *Repository
	signing *Signing
	client  *redis.Client
}

func NewProbes(repo *Repository, signing *Signing, client *redis.Client) *Probes {
	if repo == nil || signing == nil || client == nil {
		return nil
	}
	return &Probes{repo, signing, client}
}

// Only a live route contains the full target. Claims are never requeued after
// an uncertain send, and only sanitized summaries survive the dispatch window.
type probeRoute struct {
	Work                  taskprotocol.ProbeWork
	ConfigID              string
	Revision              int
	ShortID, Original     string
	InstanceID, AttemptID string
	Path                  taskprotocol.PathResult
}

func probeQueue(platform string) string { return probePrefix + "queue:" + platform }

func (p *Probes) create(ctx context.Context, owner Actor, key string, input probeInput) (accepted, error) {
	if len(key) < 1 || len(key) > 120 || strings.ContainsAny(key, "\r\n\t") {
		return accepted{}, invalid(errors.New("Idempotency-Key is required"))
	}
	digest, err := payloadDigest(input)
	if err != nil {
		return accepted{}, err
	}
	receipt := probePrefix + "receipt:" + owner.ID + ":" + key
	rate := probePrefix + "limit:" + owner.ID
	id := uuid.NewString()
	for range 4 {
		err = p.client.Watch(ctx, func(tx *redis.Tx) error {
			prev, err := tx.Get(ctx, receipt).Result()
			if err == nil {
				previous, existing, _ := strings.Cut(prev, ":")
				if previous != digest {
					return conflict()
				}
				id = existing
				return nil
			}
			if !errors.Is(err, redis.Nil) {
				return err
			}
			count, err := tx.Get(ctx, rate).Int()
			if err != nil && !errors.Is(err, redis.Nil) {
				return err
			}
			if count >= 10 {
				return apperror.New(apperror.KindRateLimited, apperror.CodeRateLimited, "wait a minute before starting more probes")
			}
			routes, err := p.prepare(ctx, owner, id, input)
			if err != nil {
				return err
			}
			_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				pipe.Incr(ctx, rate)
				pipe.ExpireNX(ctx, rate, time.Minute)
				pipe.Set(ctx, receipt, digest+":"+id, probeRetention)
				result := probePrefix + id
				pipe.HSet(ctx, result, "owner", owner.ID, "deadline", routes[0].Work.Deadline.UnixMilli())
				for _, route := range routes {
					platform := route.Work.Platform
					if route.Path.Outcome != "" {
						data, err := json.Marshal(route.Path)
						if err != nil {
							return err
						}
						pipe.HSet(ctx, result, platform, data)
						continue
					}
					data, err := json.Marshal(route)
					if err != nil {
						return err
					}
					pipe.HSet(ctx, result, platform, "queued")
					pipe.Set(ctx, result+":"+platform, data, probeLifetime)
					queue := probeQueue(platform)
					pipe.ZRemRangeByScore(ctx, queue, "-inf", strconv.FormatInt(p.repo.now().UnixMilli(), 10))
					pipe.ZAdd(ctx, queue, redis.Z{Score: float64(route.Work.Deadline.UnixMilli()), Member: id})
					pipe.Expire(ctx, queue, probeLifetime)
				}
				pipe.Expire(ctx, result, probeRetention)
				return nil
			})
			return err
		}, rate, receipt)
		if !errors.Is(err, redis.TxFailedErr) {
			return accepted{id}, err
		}
	}
	return accepted{}, conflict()
}

func (p *Probes) read(ctx context.Context, actor, id string) (probeResult, error) {
	out := probeResult{ID: id, State: "queued", Paths: []taskprotocol.PathResult{}}
	data, err := p.client.HGetAll(ctx, probePrefix+id).Result()
	if err != nil {
		return out, err
	}
	if data["owner"] == "" || data["owner"] != actor {
		return out, apperror.New(apperror.KindNotFound, apperror.CodeNotFound, "probe not found or expired")
	}
	deadline, err := strconv.ParseInt(data["deadline"], 10, 64)
	if err != nil {
		return out, err
	}
	now := p.repo.now()
	pending, succeeded := false, 0
	for _, platform := range []string{"CF", "EO"} {
		value, exists := data[platform]
		if !exists {
			continue
		}
		path := taskprotocol.PathResult{Platform: platform}
		if value == "queued" || value == "running" {
			if now.UnixMilli() < deadline {
				pending = true
				if value == "running" {
					out.State = "running"
				}
				continue
			}
			path.Outcome, path.ErrorKind = "UNKNOWN", "probe_timeout"
		} else if err := json.Unmarshal([]byte(value), &path); err != nil {
			return out, err
		}
		if path.Outcome == "OK" {
			succeeded++
		}
		out.Paths = append(out.Paths, path)
	}
	switch {
	case pending:
		if len(out.Paths) > 0 {
			out.State = "running"
		}
	case succeeded == 0:
		out.State = "failed"
	case succeeded < len(out.Paths):
		out.State = "partial_failed"
	default:
		out.State = "succeeded"
	}
	return out, nil
}

// A route and its one-use permit are changed atomically. Never return a
// signature if another claim, report or expiration won the race.
func (p *Probes) update(ctx context.Context, id, platform string, change func(*probeRoute) error) error {
	result := probePrefix + id
	key := result + ":" + platform
	err := p.client.Watch(ctx, func(tx *redis.Tx) error {
		data, err := tx.Get(ctx, key).Bytes()
		if errors.Is(err, redis.Nil) {
			return conflict()
		}
		if err != nil {
			return err
		}
		var route probeRoute
		if err := json.Unmarshal(data, &route); err != nil {
			return err
		}
		if !p.repo.now().Before(route.Work.Deadline) {
			return conflict()
		}
		if err := change(&route); err != nil {
			return err
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			if route.Path.Outcome != "" {
				path, err := json.Marshal(route.Path)
				if err != nil {
					return err
				}
				pipe.Del(ctx, key)
				pipe.HSet(ctx, result, platform, path)
			} else {
				updated, err := json.Marshal(route)
				if err != nil {
					return err
				}
				pipe.Set(ctx, key, updated, redis.KeepTTL)
				pipe.HSet(ctx, result, platform, "running")
			}
			return nil
		})
		return err
	}, key)
	if errors.Is(err, redis.TxFailedErr) {
		return conflict()
	}
	return err
}

func (p *Probes) claim(ctx context.Context, in taskprotocol.WorkerInput) (*taskprotocol.ProbeWork, error) {
	if err := p.repo.worker(ctx, in, true); err != nil {
		return nil, err
	}
	for _, platform := range in.Platforms {
		if platform != "CF" && platform != "EO" {
			continue
		}
		queue := probeQueue(platform)
		if err := p.client.ZRemRangeByScore(ctx, queue, "-inf", strconv.FormatInt(p.repo.now().UnixMilli(), 10)).Err(); err != nil {
			return nil, err
		}
		items, err := p.client.ZPopMin(ctx, queue).Result()
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			continue
		}
		var work taskprotocol.ProbeWork
		id, ok := items[0].Member.(string)
		if !ok {
			return nil, conflict()
		}
		err = p.update(ctx, id, platform, func(route *probeRoute) error {
			if route.InstanceID != "" {
				return conflict()
			}
			route.InstanceID = in.InstanceID
			route.Work.Token = uuid.NewString()
			work = route.Work
			return nil
		})
		if err != nil {
			return nil, err
		}
		return &work, nil
	}
	return nil, nil
}

func (r *probeRoute) valid(f taskprotocol.Fence) bool {
	return f.Protocol == taskprotocol.ProtocolVersion && r.InstanceID == f.InstanceID && r.Work.Token != "" && r.Work.Token == f.Token && slices.Contains(f.Platforms, r.Work.Platform)
}
