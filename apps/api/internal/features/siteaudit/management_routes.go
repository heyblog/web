package siteaudit

import (
	"context"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
)

type revertInput struct {
	ShortID  string `path:"shortId"`
	ChangeID string `path:"changeId"`
	Body     ManagementInput
}
type reverted struct {
	Status string `json:"status"`
}

func registerDirectManagement(api huma.API, s *Service, op func(string, string, string, string) huma.Operation) {
	const root = "/api/web/management/sites/{shortId}"
	directRoute(api, s, op("managed-site", "GET", root, "Read managed site"), false,
		func(ctx context.Context, actor auth.User, in *shortIDInput) (ManagedDetail, error) {
			return s.repository.ManagedSite(ctx, actor, in.ShortID)
		})
	directRoute(api, s, op("site-changes", "GET", root+"/changes", "Read site changes"), true,
		func(ctx context.Context, actor auth.User, in *shortIDInput) (History, error) {
			return s.repository.SiteHistory(ctx, actor, in.ShortID)
		})
	for _, change := range []struct {
		id, method, suffix string
		action             Action
	}{
		{"edit-managed-site", "PATCH", "", ActionUpdate}, {"remove-managed-site", "POST", "/deletions", ActionDelete}, {"restore-managed-site", "POST", "/restorations", ActionRestore},
	} {
		directRoute(api, s, op(change.id, change.method, root+change.suffix, change.id), false,
			func(ctx context.Context, actor auth.User, in *shortIDBodyInput[ManagementInput]) (ManagedDetail, error) {
				return s.repository.Manage(ctx, actor, in.ShortID, change.action, "", in.Body)
			})
	}
	directRoute(api, s, op("revert-site-change", "POST", root+"/changes/{changeId}/revert", "Revert site change"), true,
		func(ctx context.Context, actor auth.User, in *revertInput) (reverted, error) {
			_, err := s.repository.Manage(ctx, actor, in.ShortID, "", in.ChangeID, in.Body)
			return reverted{Status: "reverted"}, err
		})
}
func directRoute[I, O any](api huma.API, s *Service, op huma.Operation, history bool, handler func(context.Context, auth.User, *I) (O, error)) {
	op.Tags = []string{"site management"}
	httpapi.RegisterWeb(api, op, func(ctx context.Context, input *I) (*accountOutput[O], error) {
		actor, err := s.auth.Current(ctx, httpapi.Request(ctx))
		if err != nil {
			return nil, mapServiceError(err, op.OperationID)
		}
		historyAccess := history && (canReview(actor) || canAnnotate(actor))
		if !canManageSites(actor) && !historyAccess {
			return nil, mapServiceError(newServiceError("forbidden", 403, "site permission required"), op.OperationID)
		}
		body, err := handler(ctx, actor, input)
		if err != nil {
			return nil, mapServiceError(err, op.OperationID)
		}
		return &accountOutput[O]{Body: body, CacheControl: "private, no-store"}, nil
	})
}
