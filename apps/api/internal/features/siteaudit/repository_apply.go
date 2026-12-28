package siteaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

func (transaction *auditTransaction) applySnapshot(
	ctx context.Context,
	queries *dbgen.Queries,
	action Action,
	current Snapshot,
	final Snapshot,
	siteID pgtype.UUID,
	reviewerID pgtype.UUID,
	createsProgramDependencies bool,
) (pgtype.UUID, int64, error) {
	var row dbgen.SiteRegistrySite
	var err error
	if action == ActionCreate {
		row, err = transaction.createSite(ctx, queries, final)
		siteID = row.ID
	} else {
		if action == ActionUpdate {
			if err := queries.UnassignSiteTertiaryTags(ctx, siteID); err != nil {
				return pgtype.UUID{}, 0, err
			}
		}
		row, err = queries.ApplySiteSnapshot(ctx, dbgen.ApplySiteSnapshotParams{
			ID: siteID, Scheme: final.Scheme, NormalizedHost: final.NormalizedHost,
			BasePath:   final.BasePath,
			Visibility: final.Visibility, VisibilityReason: stringPointer(final.VisibilityReason), Revision: current.Revision, ApproveBlog: action == ActionUpdate && transaction.locked.ID.Valid,
		})
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, 0, newServiceError("site_revision_changed", http.StatusConflict, "the site changed while the review was being applied")
		}
		if isSiteAddressConflict(err) {
			return pgtype.UUID{}, 0, siteAddressConflictError()
		}
		return pgtype.UUID{}, 0, fmt.Errorf("apply reviewed site snapshot: %w", err)
	}
	if err := queries.SaveSiteProfile(ctx, dbgen.SaveSiteProfileParams{
		SiteID: row.ID, Name: final.Name, Summary: final.Summary,
		TagCascadeID: rowCascadeID(current, final), IsAiOperated: final.aiOperated(),
	}); err != nil {
		return pgtype.UUID{}, 0, fmt.Errorf("save reviewed profile: %w", err)
	}
	final.Revision = row.Revision
	if action == ActionCreate || action == ActionUpdate {
		if err := syncAssociations(ctx, queries, siteID, current, final, reviewerID, createsProgramDependencies); err != nil {
			return pgtype.UUID{}, 0, err
		}
	}
	if action == ActionCreate && transaction.locked.SourceChannel == "ANONYMOUS" {
		if err := addSubmissionOrigin(ctx, queries, siteID); err != nil {
			return pgtype.UUID{}, 0, err
		}
	}
	if transaction.locked.ID.Valid && (action == ActionCreate || action == ActionUpdate) && (current.BlogStatus != site.BlogConfirmed || !current.basicAnnotated || current.aiOperated() != final.aiOperated()) {
		if err := recordAuditAnnotation(ctx, queries, auditAnnotationChange{
			SiteID: siteID, ReviewerID: reviewerID, AuditID: transaction.locked.ID,
			Revision: row.Revision, Previous: current.BlogStatus, PreviousBasic: current.basicAnnotated,
			PreviousAI: current.aiOperated(), CurrentAI: final.aiOperated(),
		}); err != nil {
			return pgtype.UUID{}, 0, err
		}
	}
	return siteID, row.Revision, nil
}

func (transaction *auditTransaction) createSite(ctx context.Context, queries *dbgen.Queries, snapshot Snapshot) (dbgen.SiteRegistrySite, error) {
	for range site.ShortIDCollisionRetries {
		shortID, err := transaction.newShortID()
		if err != nil {
			return dbgen.SiteRegistrySite{}, fmt.Errorf("generate site short ID: %w", err)
		}
		row, err := queries.CreateSite(ctx, dbgen.CreateSiteParams{ShortID: shortID, Scheme: snapshot.Scheme, NormalizedHost: snapshot.NormalizedHost, BasePath: snapshot.BasePath})
		if err == nil {
			return row, nil
		}
		var databaseError *pgconn.PgError
		if !errors.As(err, &databaseError) {
			return dbgen.SiteRegistrySite{}, err
		}
		if databaseError.ConstraintName == "sites_normalized_host_unique_idx" {
			return dbgen.SiteRegistrySite{}, siteAddressConflictError()
		}
		if databaseError.ConstraintName != "sites_short_id_unique_idx" {
			return dbgen.SiteRegistrySite{}, err
		}
	}
	return dbgen.SiteRegistrySite{}, errors.New("site short ID collision retry limit reached")
}

func isSiteAddressConflict(err error) bool {
	var databaseError *pgconn.PgError
	return errors.As(err, &databaseError) && databaseError.Code == "23505" && databaseError.ConstraintName == "sites_normalized_host_unique_idx"
}

func parseOptionalUUID(value string) (pgtype.UUID, error) {
	if value == "" {
		return pgtype.UUID{}, nil
	}
	return parseUUID(value)
}

func rowCascadeID(current, final Snapshot) pgtype.UUID {
	value := final.TagCascadeID
	if value == "" {
		value = current.TagCascadeID
	}
	parsed, _ := parseOptionalUUID(value)
	return parsed
}

func addSubmissionOrigin(ctx context.Context, queries *dbgen.Queries, siteID pgtype.UUID) error {
	source, err := queries.UpsertSiteSource(ctx, dbgen.UpsertSiteSourceParams{SourceKey: "WEB_SUBMISSION", Name: "Web submission", IsEnabled: true})
	if err != nil {
		return fmt.Errorf("ensure web submission source: %w", err)
	}
	metadata, _ := json.Marshal(map[string]string{"channel": "anonymous_form"})
	if _, err := queries.AddSiteOrigin(ctx, dbgen.AddSiteOriginParams{SiteID: siteID, SourceID: source.ID, FirstDiscoveredAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}, Metadata: metadata}); err != nil {
		return fmt.Errorf("record web submission origin: %w", err)
	}
	return nil
}
