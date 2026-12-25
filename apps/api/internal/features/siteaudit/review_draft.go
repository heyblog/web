package siteaudit

import (
	"context"

	"heyblog-api/internal/features/auth"
)

func (service *Service) SaveReviewDraft(ctx context.Context, reviewer auth.User, input ReviewDraftInput) (Audit, error) {
	auditID, reviewerID, err := reviewDraftIDs(reviewer, input.AuditID)
	if err != nil {
		return Audit{}, err
	}
	var saved Audit
	err = service.repository.InTransaction(ctx, func(transaction AuditTransaction) error {
		row, current, contextErr := loadReviewDraftContext(ctx, transaction, draftVersion{ReviewerID: reviewerID, AuditID: auditID, ExpectedSiteRevision: input.ExpectedSiteRevision, ExpectedReviewDraftRevision: input.ExpectedReviewDraftRevision})
		if contextErr != nil {
			return contextErr
		}
		draft, buildErr := BuildProposedSnapshot(input.Site.SiteInput, current)
		if buildErr != nil {
			return buildErr
		}
		// Older clients cannot express a correction to the AI flag. Leave an
		// omitted value to the three-way merge unless a previous draft set it.
		if input.Site.IsAIOperated == nil {
			draft.IsAIOperated = nil
			if row.ReviewDraftSnapshot != nil {
				draft.IsAIOperated = row.ReviewDraftSnapshot.IsAIOperated
			}
		}
		if row.Action == ActionUpdate && row.BaseSnapshot.resubmission && current.Visibility == "REMOVED" {
			draft.Visibility = "VISIBLE"
			draft.VisibilityReason = ""
		}
		draft, buildErr = transaction.PrepareSubmission(ctx, draft, current)
		if buildErr != nil {
			return buildErr
		}
		var updateErr error
		saved, updateErr = transaction.SaveDraft(ctx, draftRecord{AuditID: row.ID, ReviewerID: reviewerID, ExpectedRevision: input.ExpectedReviewDraftRevision, Snapshot: draft})
		return updateErr
	})
	return saved, err
}

func (service *Service) DiscardReviewDraft(ctx context.Context, reviewer auth.User, input DiscardReviewDraftInput) (Audit, error) {
	auditID, reviewerID, err := reviewDraftIDs(reviewer, input.AuditID)
	if err != nil {
		return Audit{}, err
	}
	var discarded Audit
	err = service.repository.InTransaction(ctx, func(transaction AuditTransaction) error {
		row, _, contextErr := loadReviewDraftContext(ctx, transaction, draftVersion{ReviewerID: reviewerID, AuditID: auditID, ExpectedSiteRevision: input.ExpectedSiteRevision, ExpectedReviewDraftRevision: input.ExpectedReviewDraftRevision})
		if contextErr != nil {
			return contextErr
		}
		var updateErr error
		discarded, updateErr = transaction.DiscardDraft(ctx, draftRecord{AuditID: row.ID, ReviewerID: reviewerID, ExpectedRevision: input.ExpectedReviewDraftRevision})
		return updateErr
	})
	return discarded, err
}
