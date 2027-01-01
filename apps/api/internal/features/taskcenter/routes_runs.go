package taskcenter

import (
	"context"
	"net/http"

	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
)

type runDetailInput struct {
	IDInput
	ResolveSites bool `query:"resolve_sites" doc:"Include selected blog names when copying a run."`
}
type runQuery struct {
	IDInput
	Query
}
type retryInput struct {
	IncludeHidden *bool  `json:"include_hidden,omitempty"`
	ForceDual     *bool  `json:"force_dual,omitempty"`
	ExcludeSample *bool  `json:"exclude_sample,omitempty"`
	Selection     string `json:"selection" enum:"failed,unfinished,all" default:"failed"`
}

func registerRunRoutes(api huma.API, r Routes) {
	httpapi.RegisterWeb(api, r.operation("list-task-runs", "GET", "tasks/runs"), func(ctx context.Context, in *Query) (*output[Page[Run]], error) {
		if _, err := r.authorize(ctx, false); err != nil {
			return nil, err
		}
		return response(r.Repository.Runs(ctx, *in))
	})
	httpapi.RegisterWeb(api, r.operation("get-task-run", "GET", "tasks/runs/{id}"), func(ctx context.Context, in *runDetailInput) (*output[Run], error) {
		if _, err := r.authorize(ctx, false); err != nil {
			return nil, err
		}
		item, err := r.Repository.run(ctx, in.ID)
		if err == nil && in.ResolveSites && item.CleanedAt == nil {
			item.SiteNames, err = r.Repository.selectedSiteNames(ctx, item.Snapshot)
		}
		return response(item, err)
	})
	httpapi.RegisterWeb(api, r.operation("create-manual-task", "POST", "tasks/runs"), func(ctx context.Context, in *bodyInput[ManualInput]) (*output[accepted], error) {
		return mutationResponse(ctx, r, in.Key, "run:create", in.Body, func(repo *Repository, a Actor) (accepted, error) {
			id, err := repo.Create(ctx, a, in.Body)
			return accepted{id}, err
		})
	})
	httpapi.RegisterWeb(api, r.operation("list-task-targets", "GET", "tasks/runs/{id}/targets"), func(ctx context.Context, in *runQuery) (*output[Page[Target]], error) {
		if _, err := r.authorize(ctx, false); err != nil {
			return nil, err
		}
		return response(r.Repository.Targets(ctx, in.ID, in.Query))
	})
	for _, action := range []string{"pause", "resume", "cancel", "archive", "unarchive"} {
		httpapi.RegisterWeb(api, r.operation(action+"-task-run", "POST", "tasks/runs/{id}/"+action), func(ctx context.Context, in *controlInput) (*output[Run], error) {
			result, err := mutationResponse(ctx, r, in.Key, action+":"+in.ID, in.ID, func(repo *Repository, a Actor) (Run, error) {
				return repo.Control(ctx, a, in.ID, action)
			})
			if err == nil && (action == "pause" || action == "resume" || action == "cancel") {
				result.Status = http.StatusAccepted
			}
			return result, err
		})
	}
	for _, action := range []string{"retry", "rerun"} {
		httpapi.RegisterWeb(api, r.operation(action+"-task-run", "POST", "tasks/runs/{id}/"+action), func(ctx context.Context, in *idBodyInput[retryInput]) (*output[accepted], error) {
			return mutationResponse(ctx, r, in.Key, action+":"+in.ID, in.Body, func(repo *Repository, a Actor) (accepted, error) {
				selection := in.Body.Selection
				if action == "rerun" {
					selection = "all"
				}
				id, err := repo.retry(ctx, a, in.ID, selection, manualOverride{IncludeHidden: in.Body.IncludeHidden, ForceDual: in.Body.ForceDual, ExcludeSample: in.Body.ExcludeSample})
				return accepted{id}, err
			})
		})
	}
}
