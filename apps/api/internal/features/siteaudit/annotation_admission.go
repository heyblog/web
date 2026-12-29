package siteaudit

import (
	"context"
	"net/http"
	"strings"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/auth"
)

// Admission commits the new blog independently of the source's unsaved links.
// Only the audit created in this transaction may be approved here.
func (repo *Repository) admitAnnotationFriend(ctx context.Context, actor auth.User, shortID string, input SiteInput) (AnnotationFriendSite, error) {
	if !canAnnotate(actor) {
		return AnnotationFriendSite{}, newServiceError("forbidden", http.StatusForbidden, "site annotation permission is required")
	}
	base := Snapshot{Visibility: "VISIBLE"}
	proposed, err := BuildProposedSnapshot(input, base)
	if err != nil {
		return AnnotationFriendSite{}, err
	}
	url := snapshotAddress(proposed)
	if len(strings.TrimSpace(input.URL)) > 2048 || len(url) > 2048 {
		return AnnotationFriendSite{}, ErrInvalidSubmission
	}
	var target AnnotationFriendSite
	err = repo.inAuditTransaction(ctx, func(tx *auditTransaction) error {
		sourceID, err := tx.lockAdmissionEndpoints(ctx, shortID, proposed.NormalizedHost)
		if err != nil {
			return err
		}
		snapshot, err := tx.PrepareSubmission(ctx, proposed, base)
		if err != nil {
			return err
		}
		_, hash, err := newLookupSecret()
		if err != nil {
			return err
		}
		// This is an administrative decision, with no applicant or public receipt.
		// The actor is retained as reviewer, annotator and change author.
		bound := Repository{queries: tx.queries}
		id, err := bound.insertSubmission(ctx, submissionRecord{
			Action: ActionCreate, Base: base, Proposed: snapshot, LookupHash: hash,
			Provenance: submissionProvenance{Channel: "FRIEND_ANNOTATION", SourceSiteID: sourceID},
		})
		if err != nil {
			return err
		}
		audit, err := tx.LockAudit(ctx, id, actor.ID)
		if err != nil {
			return err
		}
		if audit.Status != StatusPending || audit.Action != ActionCreate || audit.ReviewDraftRevision != 0 {
			return annotationConflict()
		}
		approved, err := approveLockedAudit(ctx, tx, reviewContext{
			Reviewer: actor, NewShortID: site.NewShortID,
			Input: ReviewInput{AuditID: id, Decision: DecisionApprove, ReviewerComment: "友链标注直接收录"},
		})
		if err != nil {
			return err
		}
		final := approved.FinalSnapshot
		target = AnnotationFriendSite{ShortID: final.ShortID, Name: final.Name, Summary: final.Summary, URL: snapshotAddress(final), BlogStatus: site.BlogConfirmed}
		return nil
	})
	if err != nil {
		return AnnotationFriendSite{}, err
	}
	return target, nil
}

func (tx *auditTransaction) lockAdmissionEndpoints(ctx context.Context, shortID, host string) (string, error) {
	q := tx.queries
	source, err := managedRow(ctx, q, shortID, true)
	if err != nil {
		return "", err
	}
	control, err := q.SiteControl(ctx, source.ID)
	if err != nil {
		return "", err
	}
	if err = checkDirect(blocker(control.Blocker, source.Visibility)); err != nil {
		return "", err
	}
	if site.BlogStatus(source.BlogStatus) != site.BlogConfirmed {
		return "", newServiceError("site_not_blog", http.StatusConflict, "only a blog may add friend sites")
	}
	if host == source.NormalizedHost {
		return "", newServiceError("friend_link_self", http.StatusUnprocessableEntity, "a site cannot link to itself")
	}
	if err = q.LockOwnerSubmissionHost(ctx, host); err != nil {
		return "", err
	}
	if _, err = q.GetRegistrySiteByHost(ctx, host); err == nil {
		return "", siteAddressConflictError()
	} else if !isNotFound(err) {
		return "", err
	}
	if _, err = q.LockPendingCreateAuditForHost(ctx, host); err == nil {
		return "", newServiceError("friend_submission_pending", http.StatusConflict, "a submission for this friend site is pending")
	} else if !isNotFound(err) {
		return "", err
	}
	return uuidString(source.ID)
}
