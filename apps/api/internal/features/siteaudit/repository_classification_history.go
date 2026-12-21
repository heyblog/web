package siteaudit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type auditAnnotationChange struct {
	SiteID                pgtype.UUID
	ReviewerID            pgtype.UUID
	AuditID               pgtype.UUID
	Revision              int64
	Previous              site.BlogStatus
	PreviousBasic         bool
	PreviousAI, CurrentAI bool
}

func recordAuditAnnotation(ctx context.Context, queries *dbgen.Queries, change auditAnnotationChange) error {
	type values struct {
		BlogStatus     site.BlogStatus `json:"blog_status,omitempty"`
		BasicAnnotated bool            `json:"basic_annotated"`
		IsAIOperated   *bool           `json:"is_ai_operated,omitempty"`
	}
	previous := values{BlogStatus: change.Previous, BasicAnnotated: change.PreviousBasic}
	current := values{BlogStatus: site.BlogConfirmed, BasicAnnotated: true}
	if change.PreviousAI != change.CurrentAI {
		previous.IsAIOperated = &change.PreviousAI
		current.IsAIOperated = &change.CurrentAI
	}
	before, err := json.Marshal(previous)
	if err != nil {
		return err
	}
	after, err := json.Marshal(current)
	if err != nil {
		return err
	}
	if err := queries.InsertSiteAnnotationHistory(ctx, dbgen.InsertSiteAnnotationHistoryParams{
		SiteID: change.SiteID, ActorID: change.ReviewerID, SiteRevision: change.Revision,
		Source: "AUDIT", SiteAuditID: change.AuditID, BeforeSnapshot: before,
		AfterSnapshot: after,
	}); err != nil {
		return fmt.Errorf("record approved site annotation: %w", err)
	}
	return nil
}
