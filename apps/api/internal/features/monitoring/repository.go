package monitoring

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	dbgen "heyblog-api/internal/infrastructure/database/gen"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrStaleGeneration = errors.New("monitoring address generation changed")
	ErrInvalidRound    = errors.New("invalid monitoring round")
)

type Service struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

func (service *Service) Record(ctx context.Context, round Round) error {
	tx, err := service.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin monitoring round: %w", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if err := RecordTx(ctx, tx, round); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RecordTx permits atomic completion with the task's lease check. The site lock
// serializes address changes and concurrent rounds; retries do not add samples.
func RecordTx(ctx context.Context, tx pgx.Tx, round Round) error {
	singleEO := round.SinglePlatform == "EO" && round.GL == Unknown
	singleCF := round.SinglePlatform == "CF" && round.CN == Unknown
	if round.SinglePlatform != "" && !singleEO && !singleCF {
		return ErrInvalidRound
	}
	var siteID pgtype.UUID
	if err := siteID.Scan(round.SiteID); err != nil || !siteID.Valid || round.Generation < 1 || strings.TrimSpace(round.ID) == "" || round.StartedAt.IsZero() || !round.CN.valid() || !round.GL.valid() {
		return ErrInvalidRound
	}
	queries := dbgen.New(tx)
	site, err := queries.LockSiteByID(ctx, siteID)
	if err != nil {
		return fmt.Errorf("lock monitoring site: %w", err)
	}
	if site.MonitoringGeneration != round.Generation {
		return ErrStaleGeneration
	}
	inserted, err := queries.InsertMonitoringRound(ctx, dbgen.InsertMonitoringRoundParams{SiteID: siteID, Generation: round.Generation, RoundID: round.ID, RoundAt: pgtype.Timestamptz{Time: round.StartedAt, Valid: true}, CnOutcome: string(round.CN), GlOutcome: string(round.GL), SinglePlatform: round.SinglePlatform})
	if err != nil {
		return fmt.Errorf("insert monitoring round: %w", err)
	}
	if inserted == 0 {
		return nil
	}
	health, err := queries.ListMonitoringHealthWindow(ctx, dbgen.ListMonitoringHealthWindowParams{SiteID: siteID, Generation: round.Generation})
	if err != nil {
		return fmt.Errorf("read health window: %w", err)
	}
	scope, err := queries.ListMonitoringScopeWindow(ctx, dbgen.ListMonitoringScopeWindowParams{SiteID: siteID, Generation: round.Generation})
	if err != nil {
		return fmt.Errorf("read scope window: %w", err)
	}
	healthRounds, scopeRounds := rounds(health), rounds(scope)
	status, access := Summarize(healthRounds, scopeRounds)
	if site.Status == nil && len(health) > 0 && status == nil {
		initial := "OK"
		if failed(healthRounds[len(health)-1]) {
			initial = "DOWN"
		}
		status = &initial
	}
	if site.AccessScope == nil && len(scope) > 0 && access == nil {
		initial := scopeCandidate(scopeRounds[len(scope)-1])
		access = &initial
	}
	return queries.UpdateMonitoringSummary(ctx, dbgen.UpdateMonitoringSummaryParams{SiteID: siteID, Generation: round.Generation, Status: status, AccessScope: access, CheckedAt: pgtype.Timestamptz{Time: round.StartedAt, Valid: true}})
}

func rounds(rows []dbgen.MonitoringSiteMonitoringRound) []Round {
	result := make([]Round, len(rows))
	for i, row := range rows {
		result[i] = Round{SinglePlatform: row.SinglePlatform, CN: Outcome(row.CnOutcome), GL: Outcome(row.GlOutcome)}
	}
	return result
}
