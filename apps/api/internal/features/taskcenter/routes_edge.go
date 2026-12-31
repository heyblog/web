package taskcenter

import (
	"context"
	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
)

type edgeActionInput struct {
	Platform string `path:"platform" enum:"CF,EO"`
	Body     struct {
		Revision int    `json:"revision"`
		URL      string `json:"url,omitempty" maxLength:"4096"`
	}
}

func registerEdgeRoutes(api huma.API, r Routes) {
	operation := func(id, method, path string) huma.Operation {
		return huma.Operation{OperationID: id, Method: method, Path: "/api/web/management/tasks/edge" + path, Tags: []string{"task center"}, Security: []map[string][]string{{"webToken": {}, "accessCookie": {}}}, Middlewares: huma.Middlewares{httpapi.HumaWebAuthorization(r.WebToken)}, Errors: []int{401, 403, 404, 409, 422, 500, 503}}
	}
	authorize := func(ctx context.Context) (Actor, error) { user, err := r.authorize(ctx, true); return actor(user), err }
	httpapi.RegisterWeb(api, operation("list-edge-connections", "GET", ""), func(ctx context.Context, _ *emptyInput) (*output[[]EdgeConnection], error) {
		if _, err := authorize(ctx); err != nil {
			return nil, err
		}
		return response(r.Repository.EdgeConnections(ctx))
	})
	httpapi.RegisterWeb(api, operation("list-edge-events-all", "GET", "/events"), func(ctx context.Context, _ *emptyInput) (*output[[]EdgeEvent], error) {
		if _, err := authorize(ctx); err != nil {
			return nil, err
		}
		return response(r.Repository.EdgeEventsAll(ctx))
	})
	httpapi.RegisterWeb(api, operation("list-edge-events", "GET", "/{platform}/events"), func(ctx context.Context, in *platformInput) (*output[[]EdgeEvent], error) {
		if _, err := authorize(ctx); err != nil {
			return nil, err
		}
		return response(r.Repository.EdgeEvents(ctx, in.Platform))
	})
	for _, action := range []string{"generate", "discard", "activate", "disable", "check", "revoke"} {
		action := action
		httpapi.RegisterWeb(api, operation("edge-"+action, "POST", "/{platform}/"+action), func(ctx context.Context, in *edgeActionInput) (*output[EdgeConnection], error) {
			a, err := authorize(ctx)
			if err != nil {
				return nil, err
			}
			digest, err := payloadDigest(in.Body)
			if err != nil {
				return nil, err
			}
			request := mutation[EdgeConnection]{Scope: a.ID + ":edge:" + action + ":" + in.Platform, Key: digest, Digest: digest}
			if action == "check" {
				return response(r.Repository.verifyConnection(ctx, r.Redis, a.ID, in.Platform, in.Body.Revision, "", &request))
			}
			return response(mutate(ctx, r.Repository, request, func(repo *Repository) (EdgeConnection, error) {
				switch action {
				case "generate":
					return repo.EdgeGenerate(ctx, a.ID, in.Platform, in.Body.Revision)
				case "discard":
					return repo.EdgeDiscard(ctx, a.ID, in.Platform, in.Body.Revision)
				case "activate":
					return repo.EdgeActivate(ctx, a.ID, in.Platform, in.Body.Revision)
				case "revoke":
					return repo.EdgeRevoke(ctx, a.ID, in.Platform, in.Body.Revision)
				default:
					return repo.EdgeDisable(ctx, a.ID, in.Platform, in.Body.Revision)
				}
			}))
		})
	}
	httpapi.RegisterWeb(api, operation("edge-verify", "POST", "/{platform}/verify"), func(ctx context.Context, in *edgeActionInput) (*output[EdgeConnection], error) {
		a, err := authorize(ctx)
		if err != nil {
			return nil, err
		}
		return response(r.Repository.EdgeVerify(ctx, r.Redis, a.ID, in.Platform, in.Body.Revision, in.Body.URL))
	})
}

type platformInput struct {
	Platform string `path:"platform" enum:"CF,EO"`
}
