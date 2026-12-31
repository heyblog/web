package taskcenter

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
	"heyblog.local/edgerequest/proof"
)

const (
	proofPath   = proof.JWKSPath
	edgePath    = "/.well-known/heyblog-edge-jwks.json"
	keySetMedia = "application/jwk-set+json"
	keyCache    = "public, max-age=300"
)

type machineKeySet struct {
	Keys []proof.JWK `json:"keys"`
}

// A retired key is needed only until the last proof issued before activation
// expires. The immutable activation event records exactly which key it replaced.
const proofKeysSQL = `SELECT id::text, public_key FROM operations.signing_keys k
 WHERE published_at IS NOT NULL AND revoked_at IS NULL AND
 (state IN ('published','active') OR (state='retired' AND EXISTS (
 SELECT 1 FROM operations.signing_events e WHERE e.action='activate'
 AND e.details->>'retired_id'=k.id::text AND e.created_at > $1)))
 ORDER BY id`

const edgeKeysSQL = `SELECT k.id::text,k.jwk FROM operations.edge_connections c
 CROSS JOIN LATERAL (VALUES (c.active_key_id,c.active_public_key),
 (c.pending_key_id,c.pending_public_key),
 (CASE WHEN c.enabled AND c.retired_until > $1 THEN c.retired_key_id END, c.retired_public_key)) AS k(id,jwk)
 WHERE c.platform IN ('CF','EO') AND k.id IS NOT NULL AND k.jwk IS NOT NULL ORDER BY k.id`

func (r *Repository) keySet(ctx context.Context, path string) (machineKeySet, error) {
	set := machineKeySet{Keys: []proof.JWK{}}
	var query string
	var args []any
	switch path {
	case edgePath:
		query = edgeKeysSQL
		args = append(args, r.now())
	case proofPath:
		query = proofKeysSQL
		args = append(args, r.now().Add(-5*time.Minute))
	default:
		return set, fmt.Errorf("unknown key set")
	}
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return set, err
	}
	defer rows.Close()
	for rows.Next() {
		var key proof.JWK
		var id string
		if err = rows.Scan(&id, &key); err != nil {
			return set, err
		}
		if _, err = proof.ParsePublicKey(key); err != nil || id != key.KeyID {
			continue
		}
		set.Keys = append(set.Keys, key)
	}
	return set, rows.Err()
}

type keySetResponse struct {
	Status       int
	ContentType  string `header:"Content-Type"`
	CacheControl string `header:"Cache-Control"`
	ETag         string `header:"ETag"`
	Body         []byte
}

func (s machineKeySet) response(condition string) (*keySetResponse, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	tag := fmt.Sprintf(`"%x"`, sha256.Sum256(data))
	out := &keySetResponse{Status: 200, ContentType: keySetMedia, CacheControl: keyCache, ETag: tag, Body: data}
	for part := range strings.SplitSeq(condition, ",") {
		tagValue := strings.TrimSpace(part)
		if tagValue == "*" || strings.TrimPrefix(tagValue, "W/") == tag {
			out.Status = http.StatusNotModified
			out.Body = nil
			break
		}
	}
	return out, nil
}

func registerKeySets(api huma.API, r Routes) {
	for _, route := range []struct{ path, id string }{{proofPath, "proof"}, {edgePath, "edge"}} {
		op := huma.Operation{OperationID: "get-" + route.id + "-jwks", Method: http.MethodGet, Path: route.path, Tags: []string{"public keys"}, Parameters: []*huma.Param{{Name: "If-None-Match", In: "header", Schema: &huma.Schema{Type: "string"}}}, Errors: []int{500},
			Responses: map[string]*huma.Response{
				"200": {Description: "Published ES256 verification keys", Content: map[string]*huma.MediaType{keySetMedia: {Schema: huma.SchemaFromType(api.OpenAPI().Components.Schemas, reflect.TypeFor[machineKeySet]())}}},
				"304": {Description: "The key set is unchanged"},
			}}
		register := httpapi.RegisterExternal[emptyInput, keySetResponse]
		if route.path == edgePath {
			register = httpapi.RegisterInternal[emptyInput, keySetResponse]
		}
		register(api, op, func(ctx context.Context, _ *emptyInput) (*keySetResponse, error) {
			ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			set, err := r.Repository.keySet(ctx, route.path)
			if err != nil {
				return nil, err
			}
			return set.response(strings.Join(httpapi.Request(ctx).Header.Values("If-None-Match"), ","))
		})
	}
}
