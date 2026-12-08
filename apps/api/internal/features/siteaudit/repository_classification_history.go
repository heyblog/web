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
	SiteID        pgtype.UUID
	ReviewerID    pgtype.UUID
	AuditID       pgtype.UUID
	Revision      int64
	Previous      site.BlogStatus
	PreviousBasic bool
}

func recordAuditAnnotation(ctx context.Context, queries *dbgen.Queries, change auditAnnotationChange) error {
	before, err := json.Marshal(struct {
		BlogStatus     site.BlogStatus `json:"blog_status,omitempty"`
		BasicAnnotated bool            `json:"basic_annotated"`
	}{BlogStatus: change.Previous, BasicAnnotated: change.PreviousBasic})
	if err != nil {
		return err
	}
	if err := queries.InsertSiteAnnotationHistory(ctx, dbgen.InsertSiteAnnotationHistoryParams{
		SiteID: change.SiteID, ActorID: change.ReviewerID, SiteRevision: change.Revision,
		Source: "AUDIT", SiteAuditID: change.AuditID, BeforeSnapshot: before,
		AfterSnapshot: []byte(`{"blog_status":"BLOG","basic_annotated":true}`),
	}); err != nil {
		return fmt.Errorf("record approved site annotation: %w", err)
	}
	return nil
}
