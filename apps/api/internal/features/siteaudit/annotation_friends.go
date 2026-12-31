package siteaudit

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/apperror"
)

type friendChanges struct {
	before, after map[string]AnnotationFriendInput
	indices       map[string]int
}

func (write annotationWrite) prepareFriends(ctx context.Context, source site.Address, current []AnnotationOutgoing) (friendChanges, error) {
	before := make(map[string]AnnotationFriendInput, len(current))
	for _, link := range current {
		before[link.TargetHost] = link.AnnotationFriendInput
	}
	addresses := make([]site.Address, len(write.patch.Outgoing))
	hosts := make([]string, len(addresses))
	for i, link := range write.patch.Outgoing {
		address, err := site.NormalizeAddress(link.TargetURL)
		if err == nil {
			addresses[i] = address
			hosts[i] = address.NormalizedHost
		}
	}
	rows, err := write.q.AnnotationFriendTargets(ctx, dbgen.AnnotationFriendTargetsParams{Hosts: hosts})
	if err != nil {
		return friendChanges{}, err
	}
	targets := make(map[string]AnnotationFriendSite, len(rows))
	for _, row := range rows {
		targets[row.NormalizedHost] = friendTarget(row)
	}
	after := make(map[string]AnnotationFriendInput, len(addresses))
	indices := make(map[string]int, len(addresses))
	issues := newServiceError("friend_endpoint_excluded", http.StatusUnprocessableEntity, "one or more friend links are invalid")
	reject := func(i int, reason string) {
		issues.InvalidParams = append(issues.InvalidParams, apperror.InvalidParam{Name: fmt.Sprintf("outgoing[%d].target_url", i), Reason: reason})
	}
	for i, link := range write.patch.Outgoing {
		host := hosts[i]
		previous, recorded := before[host]
		switch {
		case host == "" || len(addresses[i].CanonicalURL()) > 2048 || link.LinkStatus != "ACTIVE" && link.LinkStatus != "INACTIVE":
			reject(i, "invalid_url")
			continue
		case host == source.NormalizedHost && recorded && source.NormalizedHost != write.row.NormalizedHost:
			continue // Moving the source consumes this former external endpoint.
		case host == source.NormalizedHost || host == write.row.NormalizedHost && !recorded:
			reject(i, "self")
			continue
		}
		if _, duplicate := indices[host]; duplicate {
			reject(i, "duplicate")
			continue
		}
		indices[host] = i
		link.TargetURL = addresses[i].CanonicalURL()
		if target, registered := targets[host]; registered {
			link.TargetURL = target.URL
			if target.Blocker != "" && (!recorded || link.LinkStatus == "ACTIVE" && previous.LinkStatus != "ACTIVE") {
				reject(i, target.Blocker)
				continue
			}
		}
		after[host] = link
	}
	if len(issues.InvalidParams) > 0 {
		return friendChanges{}, issues
	}
	for host, link := range before {
		if _, found := after[host]; !found && host != source.NormalizedHost {
			link.LinkStatus = "INACTIVE"
			after[host] = link
		}
	}
	return friendChanges{before, after, indices}, nil
}

func (write annotationWrite) saveFriends(ctx context.Context, source site.Address, current []AnnotationOutgoing) error {
	changes, err := write.prepareFriends(ctx, source, current)
	if err != nil {
		return err
	}
	before, after, indices := changes.before, changes.after, changes.indices
	for _, host := range slices.Sorted(maps.Keys(after)) {
		link := after[host]
		if before[host] == link {
			continue
		}
		if err := write.q.UpsertFriendLink(ctx, dbgen.UpsertFriendLinkParams{
			PSourceSiteID: write.row.ID, PTargetUrl: link.TargetURL, PTargetHost: host, PStatus: link.LinkStatus,
		}); err != nil {
			var dbError *pgconn.PgError
			if errors.As(err, &dbError) {
				if dbError.ConstraintName == "friend_endpoint_excluded" {
					if i, ok := indices[host]; ok {
						issues := newServiceError("friend_endpoint_excluded", http.StatusUnprocessableEntity, "one or more friend links are invalid")
						issues.InvalidParams = []apperror.InvalidParam{{Name: fmt.Sprintf("outgoing[%d].target_url", i), Reason: "target_changed"}}
						return issues
					}
					return annotationConflict()
				}
				if dbError.Code == "40P01" || dbError.Code == "P0001" && strings.HasPrefix(dbError.Message, "registered friend-link target URL") {
					return annotationConflict()
				}
			}
			return err
		}
	}
	return nil
}
