package siteaudit

import (
	"context"
	"fmt"
	"math"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

func (repository *Repository) ListAudits(ctx context.Context, status *Status, action *Action, intent Intent, page, pageSize int32) (AuditPage, error) {
	statusValue, actionValue := optionalFilters(status, action)
	offset := (page - 1) * pageSize
	rows, err := repository.queries.ListSiteAuditsForManagement(ctx, dbgen.ListSiteAuditsForManagementParams{Status: statusValue, Action: actionValue, Intent: string(intent), PageOffset: offset, PageSize: pageSize})
	if err != nil {
		return AuditPage{}, fmt.Errorf("list site audits: %w", err)
	}
	total, err := repository.queries.CountSiteAuditsForManagement(ctx, dbgen.CountSiteAuditsForManagementParams{Status: statusValue, Action: actionValue, Intent: string(intent)})
	if err != nil {
		return AuditPage{}, fmt.Errorf("count site audits: %w", err)
	}
	items := make([]AuditListItem, 0, len(rows))
	for _, row := range rows {
		item, mapErr := mapAuditListItem(row)
		if mapErr != nil {
			return AuditPage{}, mapErr
		}
		items = append(items, item)
	}
	return AuditPage{Items: items, Page: page, PageSize: pageSize, TotalItems: total, TotalPages: int32(math.Ceil(float64(total) / float64(pageSize)))}, nil
}

func optionalFilters(status *Status, action *Action) (*string, *string) {
	var statusValue, actionValue *string
	if status != nil {
		value := string(*status)
		statusValue = &value
	}
	if action != nil {
		value := string(*action)
		actionValue = &value
	}
	return statusValue, actionValue
}

func (repository *Repository) AuditDetail(ctx context.Context, auditID string) (Audit, error) {
	id, err := parseUUID(auditID)
	if err != nil {
		return Audit{}, newServiceError("audit_not_found", 404, "the audit was not found")
	}
	detail, err := repository.queries.GetSiteAuditForManagement(ctx, id)
	if err != nil {
		if isNotFound(err) {
			return Audit{}, newServiceError("audit_not_found", 404, "the audit was not found")
		}
		return Audit{}, fmt.Errorf("get site audit: %w", err)
	}
	row := detail.SiteReviewSiteAudit
	audit, err := auditFromRow(row)
	if err != nil {
		return Audit{}, err
	}
	audit.Submitter = auditSubmitter(detail.SubmitterUsername, detail.SubmitterDisplayName)
	if detail.SourceSiteHost != nil {
		audit.SourceSite = &AuditSourceSite{Name: stringValue(detail.SourceSiteName), Host: *detail.SourceSiteHost}
	}
	current := audit.BaseSnapshot
	if row.SiteID.Valid {
		current, err = loadSnapshot(ctx, repository.queries, row.SiteID)
		if err != nil {
			return Audit{}, err
		}
		audit.HasCurrentSnapshot = true
		if draft := audit.ReviewDraftSnapshot; draft != nil && draft.Revision != current.Revision {
			audit.TaxonomyDrift, err = repository.queries.HasTaxonomyDrift(ctx, dbgen.HasTaxonomyDriftParams{SiteID: row.SiteID, SiteRevision: draft.Revision})
			if err != nil {
				return Audit{}, err
			}
		}
	}
	audit.CurrentSnapshot = current
	return projectAuditTaxonomy(ctx, repository.queries, audit, true)
}

func (repository *Repository) ReviewParticipant(ctx context.Context, auditID, actorID string) (bool, error) {
	id, err := parseUUID(auditID)
	if err != nil {
		return false, err
	}
	actor, err := parseUUID(actorID)
	if err != nil {
		return false, err
	}
	return repository.queries.IsReviewParticipant(ctx, dbgen.IsReviewParticipantParams{ID: id, ActorID: actor})
}
