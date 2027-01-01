package taskcenter

import (
	"context"

	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
)

type scheduleQuery struct {
	ResolveSites string `query:"resolve_sites" format:"uuid" doc:"ID of the schedule whose selected blog names to include."`
}
type manualOverride struct {
	ForceDual             *bool `json:"force_dual,omitempty"`
	ExcludeSample         *bool `json:"exclude_sample,omitempty"`
	IncludeHidden         *bool `json:"include_hidden,omitempty"`
	Revision              *int  `json:"revision,omitempty" minimum:"1" doc:"Schedule revision confirmed at launch."`
	RequestConfigRevision *int  `json:"request_config_revision,omitempty" minimum:"1" doc:"Request configuration revision confirmed at launch."`
}

func registerConfigurationRoutes(api huma.API, r Routes) {
	httpapi.RegisterWeb(api, r.operation("bind-verification-request-config", "POST", "tasks/request-configs/{id}/verification-default"), func(ctx context.Context, in *controlInput) (*output[accepted], error) {
		return mutationResponse(ctx, r, in.Key, "config:verification:"+in.ID, in.ID, func(repo *Repository, a Actor) (accepted, error) {
			return accepted{in.ID}, repo.BindVerification(ctx, a, in.ID)
		})
	})
	httpapi.RegisterWeb(api, r.operation("list-task-schedules", "GET", "tasks/schedules"), func(ctx context.Context, in *scheduleQuery) (*output[[]Schedule], error) {
		if _, err := r.authorize(ctx, false); err != nil {
			return nil, err
		}
		items, err := r.Repository.Schedules(ctx)
		if err == nil && in.ResolveSites != "" {
			for i := range items {
				if items[i].ID == in.ResolveSites {
					items[i].SiteNames, err = r.Repository.selectedSiteNames(ctx, items[i].Configuration)
					break
				}
			}
		}
		return response(items, err)
	})
	httpapi.RegisterWeb(api, r.operation("create-task-schedule", "POST", "tasks/schedules"), func(ctx context.Context, in *bodyInput[ScheduleInput]) (*output[Schedule], error) {
		return mutationResponse(ctx, r, in.Key, "schedule:create", in.Body, func(repo *Repository, a Actor) (Schedule, error) {
			return repo.Save(ctx, a, "", in.Body)
		})
	})
	httpapi.RegisterWeb(api, r.operation("update-task-schedule", "PUT", "tasks/schedules/{id}"), func(ctx context.Context, in *idBodyInput[ScheduleInput]) (*output[Schedule], error) {
		return mutationResponse(ctx, r, in.Key, "schedule:"+in.ID, in.Body, func(repo *Repository, a Actor) (Schedule, error) {
			return repo.Save(ctx, a, in.ID, in.Body)
		})
	})
	httpapi.RegisterWeb(api, r.operation("run-task-schedule", "POST", "tasks/schedules/{id}/run"), func(ctx context.Context, in *idBodyInput[manualOverride]) (*output[accepted], error) {
		return mutationResponse(ctx, r, in.Key, "schedule:run:"+in.ID, in.Body, func(repo *Repository, a Actor) (accepted, error) {
			id, err := repo.manual(ctx, a, in.ID, in.Body)
			return accepted{id}, err
		})
	})
	httpapi.RegisterWeb(api, r.operation("list-request-configs", "GET", "tasks/request-configs"), func(ctx context.Context, _ *emptyInput) (*output[[]RequestConfig], error) {
		if _, err := r.authorize(ctx, false); err != nil {
			return nil, err
		}
		return response(r.Repository.Configurations(ctx))
	})
	httpapi.RegisterWeb(api, r.operation("create-request-config", "POST", "tasks/request-configs"), func(ctx context.Context, in *bodyInput[RequestConfigInput]) (*output[RequestConfig], error) {
		return mutationResponse(ctx, r, in.Key, "config:create", in.Body, func(repo *Repository, a Actor) (RequestConfig, error) {
			return repo.SaveConfiguration(ctx, a, "", in.Body)
		})
	})
	httpapi.RegisterWeb(api, r.operation("update-request-config", "PUT", "tasks/request-configs/{id}"), func(ctx context.Context, in *idBodyInput[RequestConfigInput]) (*output[RequestConfig], error) {
		return mutationResponse(ctx, r, in.Key, "config:"+in.ID, in.Body, func(repo *Repository, a Actor) (RequestConfig, error) {
			return repo.SaveConfiguration(ctx, a, in.ID, in.Body)
		})
	})
}

func (o manualOverride) apply(kind string, c *Configuration) error {
	if kind != "monitor" && (o.ForceDual != nil && *o.ForceDual || o.ExcludeSample != nil && *o.ExcludeSample) {
		return conflict()
	}
	if o.IncludeHidden != nil {
		c.IncludeHidden = *o.IncludeHidden
	}
	if o.ForceDual != nil {
		c.ForceDual = *o.ForceDual
	}
	if o.ExcludeSample != nil {
		c.ExcludeSample = *o.ExcludeSample
	}
	return nil
}
