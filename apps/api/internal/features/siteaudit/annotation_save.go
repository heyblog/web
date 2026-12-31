package siteaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type annotationChange struct {
	ShortID string
	ActorID string
	Patch   AnnotationPatch
}

type annotationWrite struct {
	q     *dbgen.Queries
	row   dbgen.GetSiteByIDRow
	patch AnnotationPatch
	// Site maintenance preserves feed identities across URL changes.
	feedTx pgx.Tx
}

func (repo *Repository) saveAnnotation(ctx context.Context, change annotationChange) (AnnotationDetail, error) {
	actorID, err := parseUUID(change.ActorID)
	if err != nil {
		return AnnotationDetail{}, err
	}
	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		return AnnotationDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := repo.queries.WithTx(tx)
	if err := q.LockTaxonomy(ctx); err != nil {
		return AnnotationDetail{}, err
	}
	parent, err := q.GetRegistrySiteByShortID(ctx, change.ShortID)
	if isNotFound(err) {
		return AnnotationDetail{}, annotationNotFound()
	}
	if err != nil {
		return AnnotationDetail{}, err
	}
	hosts := make([]string, 0, len(change.Patch.Outgoing))
	for _, link := range change.Patch.Outgoing {
		if address, e := site.NormalizeAddress(link.TargetURL); e == nil {
			hosts = append(hosts, address.NormalizedHost)
		}
	}
	if _, err = q.LockAnnotationEndpoints(ctx, dbgen.LockAnnotationEndpointsParams{SourceID: parent.ID, Hosts: hosts}); err != nil {
		return AnnotationDetail{}, err
	}
	row, err := q.GetSiteByID(ctx, parent.ID)
	if err != nil {
		return AnnotationDetail{}, err
	}
	control, err := q.SiteControl(ctx, row.ID)
	if err != nil {
		return AnnotationDetail{}, err
	}
	if err = checkDirect(blocker(control.Blocker, row.Visibility)); err != nil {
		return AnnotationDetail{}, err
	}
	if row.Revision != change.Patch.ExpectedRevision {
		return AnnotationDetail{}, annotationConflict()
	}
	if err := q.LockFriendGraphWrite(ctx); err != nil {
		return AnnotationDetail{}, err
	}
	state, err := q.CaptureSiteChange(ctx, row.ID)
	if err != nil {
		return AnnotationDetail{}, err
	}
	before, err := loadAnnotation(ctx, q, row)
	if err != nil {
		return AnnotationDetail{}, err
	}
	if change.Patch.checksFriendVersion() && before.FriendVersion != change.Patch.FriendVersion {
		return AnnotationDetail{}, annotationConflict()
	}
	write := annotationWrite{q: q, row: row, patch: change.Patch}
	updated, err := write.apply(ctx, before)
	if err != nil {
		return AnnotationDetail{}, err
	}
	after, err := loadAnnotation(ctx, q, updated)
	if err != nil {
		return AnnotationDetail{}, err
	}
	previous, current, err := annotationDiff(before, after)
	if err != nil {
		return AnnotationDetail{}, err
	}
	if len(previous) == 0 {
		return before, nil // The deferred rollback avoids generating a revision for a no-op.
	}
	beforeJSON, err := json.Marshal(previous)
	if err != nil {
		return AnnotationDetail{}, err
	}
	afterJSON, err := json.Marshal(current)
	if err != nil {
		return AnnotationDetail{}, err
	}
	if err := q.InsertSiteAnnotationHistory(ctx, dbgen.InsertSiteAnnotationHistoryParams{
		SiteID: row.ID, ActorID: actorID, SiteRevision: updated.Revision, Source: "ANNOTATION",
		Reason: stringPointer(strings.TrimSpace(change.Patch.Reason)), BeforeSnapshot: beforeJSON, AfterSnapshot: afterJSON,
	}); err != nil {
		return AnnotationDetail{}, err
	}
	if err = q.RecordSiteChange(ctx, dbgen.RecordSiteChangeParams{SiteID: row.ID, ActorID: actorID, Kind: "ANNOTATION", Reason: strings.TrimSpace(change.Patch.Reason), BeforeState: state}); err != nil {
		return AnnotationDetail{}, err
	}
	return after, tx.Commit(ctx)
}

func annotationConflict() error {
	return newServiceError("site_revision_changed", http.StatusConflict, "the site changed; reload it before saving")
}

func invalidAnnotation(message string) error {
	return invalidAnnotationField("invalid_annotation", message)
}

func invalidAnnotationField(code, message string) error {
	return newServiceError(code, http.StatusUnprocessableEntity, message)
}

func annotationDiff(before, after AnnotationDetail) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	beforeValues, err := annotationHistoryValues(before)
	if err != nil {
		return nil, nil, err
	}
	afterValues, err := annotationHistoryValues(after)
	if err != nil {
		return nil, nil, err
	}
	for field, value := range beforeValues {
		if reflect.DeepEqual(value, afterValues[field]) {
			delete(beforeValues, field)
			delete(afterValues, field)
		}
	}
	if before.BlogStatus == site.BlogConfirmed && after.BlogStatus != site.BlogConfirmed {
		// Retain the original relationships in the single recovery reference.
		delete(beforeValues, "outgoing")
		delete(afterValues, "outgoing")
	}
	return beforeValues, afterValues, nil
}

func annotationHistoryValues(detail AnnotationDetail) (map[string]json.RawMessage, error) {
	// Changes to a friend's profile are not changes to this site's relationships.
	detail.Outgoing = slices.Clone(detail.Outgoing)
	for i := range detail.Outgoing {
		detail.Outgoing[i].TargetSite = nil
	}
	data, err := json.Marshal(detail)
	if err != nil {
		return nil, err
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, err
	}
	for _, field := range []string{"short_id", "revision", "updated_at", "pending_audit_id", "friend_version", "incoming", "access_scope", "non_blog_reference"} {
		delete(values, field)
	}
	return values, nil
}

func (write annotationWrite) prepareProfile(before AnnotationDetail) (dbgen.GetSiteByIDRow, site.Address, error) {
	row, patch := write.row, write.patch
	address := site.Address{Scheme: row.Scheme, NormalizedHost: row.NormalizedHost, BasePath: row.BasePath}
	if patch.URL != nil {
		normalized, err := site.NormalizeAddress(*patch.URL)
		if err != nil || len(strings.TrimSpace(*patch.URL)) > 2048 {
			return dbgen.GetSiteByIDRow{}, site.Address{}, invalidAnnotationField("annotation_invalid_url", "the site address is invalid")
		}
		address = normalized
	}
	if patch.Name != nil {
		row.Name = strings.TrimSpace(*patch.Name)
		if row.Name == "" || len(row.Name) > 160 {
			return dbgen.GetSiteByIDRow{}, site.Address{}, invalidAnnotationField("annotation_invalid_name", "the site name is required and must not exceed 160 bytes")
		}
	}
	if patch.Summary != nil {
		row.Summary = strings.TrimSpace(*patch.Summary)
		if len(row.Summary) > 2000 {
			return dbgen.GetSiteByIDRow{}, site.Address{}, invalidAnnotationField("annotation_invalid_summary", "the site summary must not exceed 2000 bytes")
		}
	}
	if patch.IsAIOperated != nil {
		row.IsAiOperated = *patch.IsAIOperated
	}
	if patch.BlogStatus != nil {
		if !patch.BlogStatus.IsValid() {
			return dbgen.GetSiteByIDRow{}, site.Address{}, invalidAnnotation("the blog classification is invalid")
		}
		row.BlogStatus = string(*patch.BlogStatus)
	}
	if err := write.applyStages(&row, before); err != nil {
		return dbgen.GetSiteByIDRow{}, site.Address{}, err
	}
	return row, address, nil
}

func (write annotationWrite) apply(ctx context.Context, before AnnotationDetail) (dbgen.GetSiteByIDRow, error) {
	row, address, err := write.prepareProfile(before)
	if err != nil {
		return dbgen.GetSiteByIDRow{}, err
	}
	patch := write.patch
	cascadeID, tags, err := write.prepareTags(ctx, before)
	if err != nil {
		return dbgen.GetSiteByIDRow{}, err
	}
	if err := write.removeChangedTags(ctx, tags); err != nil {
		return dbgen.GetSiteByIDRow{}, err
	}
	// Change outgoing edges first while the old graph address still identifies the source.
	// An excluded source becomes eligible only after its classification is updated.
	restoresClassification := before.BlogStatus != site.BlogConfirmed
	if patch.Outgoing != nil && !restoresClassification {
		if err := write.saveFriends(ctx, address, before.Outgoing); err != nil {
			return dbgen.GetSiteByIDRow{}, err
		}
	}
	_, err = write.q.UpdateSiteAnnotation(ctx, dbgen.UpdateSiteAnnotationParams{
		SiteID: row.ID, Scheme: address.Scheme, NormalizedHost: address.NormalizedHost, BasePath: address.BasePath,
		BlogStatus: row.BlogStatus, Revision: row.Revision,
		BasicAnnotated: row.BasicAnnotated, FriendsAnnotated: row.FriendsAnnotated,
	})
	if isNotFound(err) {
		return dbgen.GetSiteByIDRow{}, annotationConflict()
	}
	if isSiteAddressConflict(err) {
		return dbgen.GetSiteByIDRow{}, siteAddressConflictError()
	}
	if err != nil {
		return dbgen.GetSiteByIDRow{}, err
	}
	if err := write.q.SaveSiteProfile(ctx, dbgen.SaveSiteProfileParams{
		SiteID: row.ID, Name: row.Name, Summary: row.Summary,
		TagCascadeID: cascadeID, IsAiOperated: row.IsAiOperated,
	}); err != nil {
		return dbgen.GetSiteByIDRow{}, err
	}
	if patch.Outgoing != nil && restoresClassification {
		if err := write.saveFriends(ctx, address, before.Outgoing); err != nil {
			return dbgen.GetSiteByIDRow{}, err
		}
	}
	if err := write.addChangedTags(ctx, tags); err != nil {
		return dbgen.GetSiteByIDRow{}, err
	}
	if err := write.applyComponents(ctx, before); err != nil {
		return dbgen.GetSiteByIDRow{}, err
	}
	if patch.Feeds != nil || patch.Resources != nil || address.CanonicalURL() != before.URL {
		if err := write.saveLocations(ctx, before, address); err != nil {
			return dbgen.GetSiteByIDRow{}, err
		}
	}
	return write.q.GetSiteByID(ctx, row.ID)
}
