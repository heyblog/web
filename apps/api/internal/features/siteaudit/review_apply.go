package siteaudit

import (
	"context"
	"net/http"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/auth"
)

type reviewContext struct {
	Reviewer   auth.User
	Input      ReviewInput
	NewShortID func() (string, error)
}

func approveLockedAudit(ctx context.Context, transaction AuditTransaction, state reviewContext) (Audit, error) {
	audit, err := transaction.ReadLockedAudit(ctx)
	if err != nil {
		return Audit{}, err
	}
	reviewer, input := state.Reviewer, state.Input
	current := audit.BaseSnapshot
	if audit.Action != ActionCreate {
		current, err = transaction.LockSiteSnapshot(ctx, audit.SiteID)
		if err != nil {
			return Audit{}, err
		}
		if input.ExpectedSiteRevision != current.Revision {
			return Audit{}, newServiceError("site_revision_changed", http.StatusConflict, "the site changed; refresh the three-way diff before reviewing")
		}
		if current.BlogStatus != site.BlogConfirmed {
			if audit.Action != ActionUpdate {
				return Audit{}, newServiceError("site_not_blog", http.StatusConflict, "only blogs can be removed or restored")
			}
			if audit.BaseRevision < current.lastNonBlogRevision {
				return Audit{}, newServiceError("site_classified_after_submission", http.StatusConflict, "the site was classified as a non-blog after this application")
			}
		}
	}
	final, conflicts := MergeRequestedSnapshot(audit.BaseSnapshot, audit.ProposedSnapshot, current)
	if audit.ReviewDraftSnapshot != nil {
		if audit.Action == ActionUpdate && audit.ReviewDraftSnapshot.Revision != current.Revision {
			return Audit{}, newServiceError("review_draft_stale", 409, "refresh and reconcile the correction")
		}
		draft := *audit.ReviewDraftSnapshot
		if draft.IsAIOperated == nil {
			draft.IsAIOperated = final.IsAIOperated
		}
		final = draft
	}
	if final.IsAIOperated == nil {
		final.IsAIOperated = boolPointer(false)
	}
	if audit.BaseSnapshot.resubmission && audit.BaseSnapshot.Visibility == "REMOVED" {
		if final.NormalizedHost != current.NormalizedHost || final.BasePath != current.BasePath {
			return Audit{}, siteAddressConflictError()
		}
		final.Visibility = "VISIBLE"
		final.VisibilityReason = ""
	}
	if len(conflicts) > 0 && audit.ReviewDraftSnapshot == nil {
		return Audit{}, newServiceError("audit_conflicts_unresolved", http.StatusConflict, "the three-way diff contains unresolved conflicts")
	}
	if audit.Action == ActionCreate || audit.Action == ActionUpdate {
		if err := validateSnapshotLocations(final); err != nil {
			return Audit{}, err
		}
	}
	createsProgramDependencies := false
	for _, component := range final.Components {
		if component.Role == "SITE_PROGRAM" && component.ID == "" {
			createsProgramDependencies = true
			break
		}
	}

	final, err = transaction.ResolveTaxonomy(ctx, reviewer, final, current)
	if err != nil {
		return Audit{}, err
	}
	final, err = transaction.ApplySite(ctx, reviewedSite{
		Action: audit.Action, Current: current, Final: final, SiteID: audit.SiteID, ReviewerID: reviewer.ID,
		CreatesProgramDependencies: createsProgramDependencies,
	}, state.NewShortID)
	if err != nil {
		return Audit{}, err
	}
	return transaction.Approve(ctx, decisionRecord{AuditID: audit.ID, ReviewerID: reviewer.ID, ReviewerComment: input.ReviewerComment, Final: final})
}
