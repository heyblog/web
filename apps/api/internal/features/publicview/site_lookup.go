package publicview

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/apperror"
)

func (service *Service) SiteByIdentifier(
	ctx context.Context,
	identifier SiteIdentifier,
) (SiteProfile, error) {
	row, err := siteRowByIdentifier(ctx, service.lookup, identifier)
	var applicationError *apperror.Error
	if errors.As(err, &applicationError) {
		return SiteProfile{}, err
	}
	return service.displayProfile(ctx, profileLookup{row: row, err: err})
}

// SiteMetadataByIdentifier assembles image metadata without display metrics.
func (service *Service) SiteMetadataByIdentifier(ctx context.Context, identifier SiteIdentifier) (SiteProfile, error) {
	row, err := siteRowByIdentifier(ctx, service.lookup, identifier)
	var applicationError *apperror.Error
	if errors.As(err, &applicationError) {
		return SiteProfile{}, err
	}
	return loadProfile(ctx, service.profile, profileLookup{row: row, err: err})
}

func siteRowByIdentifier(ctx context.Context, queries IdentifierQueries, identifier SiteIdentifier) (dbgen.GetSiteByIDRow, error) {
	var (
		row dbgen.GetSiteByIDRow
		err error
	)
	switch identifier.Kind {
	case IdentifierUUID:
		var id pgtype.UUID
		if scanErr := id.Scan(identifier.Value); scanErr != nil || !id.Valid {
			return dbgen.GetSiteByIDRow{}, badIdentifier("identifier")
		}
		row, err = queries.GetSiteByID(ctx, id)
	case IdentifierShortID:
		if validateErr := site.ValidateShortID(identifier.Value); validateErr != nil {
			return dbgen.GetSiteByIDRow{}, badIdentifier("identifier")
		}
		found, lookupErr := queries.GetSiteByShortID(ctx, identifier.Value)
		row, err = dbgen.GetSiteByIDRow(found), lookupErr
	default:
		return dbgen.GetSiteByIDRow{}, badIdentifier("identifier")
	}
	return publicBlog(row, err)
}

func (service *Service) SiteByCustomID(ctx context.Context, customID string) (SiteProfile, error) {
	if err := site.ValidateCustomID(customID); err != nil {
		return SiteProfile{}, badIdentifier("customId")
	}
	found, err := service.lookup.GetSiteByCustomID(ctx, &customID)
	row, err := publicBlog(dbgen.GetSiteByIDRow(found), err)
	return service.displayProfile(ctx, profileLookup{row: row, err: err})
}

func (service *Service) displayProfile(ctx context.Context, lookup profileLookup) (SiteProfile, error) {
	ids := []string{lookup.row.ShortID}
	if lookup.err == nil && service.metrics != nil {
		service.metrics.RecordQuery(ctx, ids)
	}
	profile, err := loadProfile(ctx, service.profile, lookup)
	if err != nil {
		return SiteProfile{}, err
	}
	if service.metrics != nil {
		profile.Metrics = service.metrics.RecordResponse(ctx, ids)[profile.ShortID]
	}
	return profile, nil
}

func publicBlog(row dbgen.GetSiteByIDRow, err error) (dbgen.GetSiteByIDRow, error) {
	if err == nil && (row.Redirected || site.BlogStatus(row.BlogStatus) != site.BlogConfirmed) {
		return dbgen.GetSiteByIDRow{}, pgx.ErrNoRows
	}
	return row, err
}
