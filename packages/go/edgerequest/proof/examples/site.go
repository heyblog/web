// Package examples shows how a site can recognize HeyBlog requests locally.
package examples

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"heyblog.local/edgerequest/proof"
)

// Memory returns a single-process store. Never evict live IDs to free space.
func Memory(capacity int) proof.Consume {
	var mu sync.Mutex
	used := make(map[string]int64)
	return func(ctx context.Context, id string, exp int64, _ string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		now := time.Now().Unix()
		for k, until := range used {
			if until <= now {
				delete(used, k)
			}
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if exp <= now || used[id] > now {
			return false, nil
		}
		if len(used) >= capacity {
			return false, errors.New("replay store full")
		}
		used[id] = exp
		return true, nil
	}
}

// Command executes a single Redis command. Map a nil SET reply to (nil,nil).
type Command func(ctx context.Context, args ...any) (any, error)

const challengeScript = `
if redis.call('GET',KEYS[2]) ~= ARGV[2] then return 0 end
if not redis.call('SET',KEYS[1],'1','NX','EXAT',ARGV[1]) then return 0 end
redis.call('DEL',KEYS[2])
return 1`

var identifier = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

// Redis shares one hash slot per site. A nonempty challengeID identifies a
// previously stored site/session/request challenge, never an untrusted nonce.
func Redis(command Command, site, challengeID string) proof.Consume {
	return func(ctx context.Context, id string, exp int64, nonce string) (bool, error) {
		if !identifier.MatchString(site) || command == nil || exp <= time.Now().Unix() {
			return false, errors.New("invalid replay configuration or expiry")
		}
		prefix := "heyblog:proof:{" + site + "}:"
		expires := strconv.FormatInt(exp, 10)
		if challengeID == "" {
			reply, err := command(ctx, "SET", prefix+id, "1", "NX", "EXAT", expires)
			return reply == "OK", err
		}
		if !identifier.MatchString(challengeID) || nonce == "" {
			return false, nil
		}
		reply, err := command(ctx, "EVAL", challengeScript, 2, prefix+id, prefix+"challenge:"+challengeID, expires, nonce)
		return reply == int64(1), err
	}
}

// Middleware uses a fixed public HTTPS host and a local route policy.
// Attach only to public paths eligible for the specified exception.
func Middleware(v *proof.Verifier, host, purpose string, platform proof.Platform, normal, special http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokens := r.Header.Values("X-HeyBlog-Proof")
		if len(tokens) == 1 && r.Host == host && !r.URL.IsAbs() && (purpose == "monitor" || purpose == "rss") {
			_, err := v.Verify(r.Context(), tokens[0], proof.Request{
				Purpose: purpose, Platform: platform, Method: r.Method, URL: "https://" + host + r.URL.RequestURI(),
			})
			if err == nil {
				special.ServeHTTP(w, r)
				return
			}
		}
		normal.ServeHTTP(w, r)
	})
}
