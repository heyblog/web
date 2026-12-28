package publicview

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/apperror"
)

type SiteChecks struct {
	Rounds []SiteCheck `json:"rounds" maxItems:"10"`
}

type SiteCheck struct {
	RoundAt    time.Time `json:"roundAt"`
	EdgeOne    string    `json:"edgeOne" enum:"OK,FAIL,UNKNOWN,SKIPPED"`
	Cloudflare string    `json:"cloudflare" enum:"OK,FAIL,UNKNOWN,SKIPPED"`
}

func (service *Service) SiteChecksByIdentifier(ctx context.Context, identifier SiteIdentifier) (SiteChecks, error) {
	row, err := siteRowByIdentifier(ctx, service.lookup, identifier)
	var applicationError *apperror.Error
	if errors.As(err, &applicationError) {
		return SiteChecks{}, err
	}
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.Visibility == "REMOVED" {
		return SiteChecks{}, notFound()
	}
	if err != nil {
		return SiteChecks{}, internalError(err, "resolve site for checks")
	}
	rounds, err := service.checks.ListPublicSiteChecks(ctx, dbgen.ListPublicSiteChecksParams{
		SiteID: row.ID, Generation: row.MonitoringGeneration,
	})
	if err != nil {
		return SiteChecks{}, internalError(err, "list public site checks")
	}
	view := SiteChecks{Rounds: make([]SiteCheck, 0, len(rounds))}
	for _, round := range rounds {
		check := SiteCheck{RoundAt: round.RoundAt.Time, EdgeOne: round.CnOutcome, Cloudflare: round.GlOutcome}
		switch round.SinglePlatform {
		case "EO":
			check.Cloudflare = "SKIPPED"
		case "CF":
			check.EdgeOne = "SKIPPED"
		}
		view.Rounds = append(view.Rounds, check)
	}
	return view, nil
}
