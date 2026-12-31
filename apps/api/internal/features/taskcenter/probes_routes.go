package taskcenter

import (
	"context"
	"net/http"

	"heyblog-api/internal/platform/httpapi"

	"heyblog.local/taskprotocol"

	"github.com/danielgtaylor/huma/v2"
)

type probeInput struct {
	ShortID         string `json:"short_id,omitempty" maxLength:"32"`
	URL             string `json:"url,omitempty" maxLength:"4096"`
	Platform        string `json:"platform" enum:"CF,EO,both"`
	Method          string `json:"method" enum:"GET,HEAD"`
	RequestConfigID string `json:"request_config_id" format:"uuid"`
}

type probeResult struct {
	ID    string                    `json:"id"`
	State string                    `json:"state" enum:"queued,running,succeeded,failed,partial_failed"`
	Paths []taskprotocol.PathResult `json:"paths"`
}

func registerProbeRoutes(api huma.API, r Routes) {
	if r.Probes == nil {
		return
	}
	create := r.operation("create-edge-probe", "POST", "tasks/probes")
	create.DefaultStatus = http.StatusAccepted
	create.Errors = append(create.Errors, 429)
	httpapi.RegisterWeb(api, create, func(ctx context.Context, in *bodyInput[probeInput]) (*output[accepted], error) {
		user, err := r.authorize(ctx, false)
		if err != nil {
			return nil, err
		}
		out, err := response(r.Probes.create(ctx, actor(user), in.Key, in.Body))
		if err == nil {
			out.Status = http.StatusAccepted
		}
		return out, err
	})
	httpapi.RegisterWeb(api, r.operation("read-edge-probe", "GET", "tasks/probes/{id}"), func(ctx context.Context, in *IDInput) (*output[probeResult], error) {
		user, err := r.authorize(ctx, false)
		if err != nil {
			return nil, err
		}
		return response(r.Probes.read(ctx, user.ID, in.ID))
	})
	if r.WorkerToken == "" {
		return
	}
	operation := func(id, path string) huma.Operation {
		return huma.Operation{OperationID: id, Method: "POST", Path: "/api/internal/v1/tasks/probes/" + path,
			MaxBodyBytes: 32 << 10, Security: []map[string][]string{{"apiBearer": {}}},
			Middlewares: huma.Middlewares{httpapi.HumaBearerAuthorization(r.WorkerToken, "task-worker")}, Errors: []int{401, 409, 422, 500}}
	}
	httpapi.RegisterPrivate(api, operation("claim-edge-probe", "claim"), func(ctx context.Context, in *workerBody[taskprotocol.WorkerInput]) (*output[*taskprotocol.ProbeWork], error) {
		return response(r.Probes.claim(ctx, in.Body))
	})
	httpapi.RegisterPrivate(api, operation("authorize-edge-probe", "{id}/authorize"), func(ctx context.Context, in *workerTarget[taskprotocol.ProbeAuthorization]) (*output[taskprotocol.Permit], error) {
		a := in.Body
		permit, err := r.Probes.authorize(ctx, in.ID, a)
		if err == nil && permit.EdgeToken != "" {
			err = rememberChain(ctx, r.Redis, permit.EdgeToken, edgeChain{Kind: "probe", ID: in.ID, Attempt: permit.ID, Platform: a.Platform, Method: a.Method, Address: a.URL, Fence: a.Fence})
		}
		return response(permit, err)
	})
	httpapi.RegisterPrivate(api, operation("report-edge-probe", "{id}/report"), func(ctx context.Context, in *workerTarget[taskprotocol.ProbeReport]) (*output[accepted], error) {
		return response(accepted{in.ID}, r.Probes.report(ctx, in.ID, in.Body))
	})
}
