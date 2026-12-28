package siteaudit

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/auth"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type auditTransaction struct {
	queries    *dbgen.Queries
	locked     dbgen.SiteReviewSiteAudit
	newShortID func() (string, error)
	before     []byte
}

func (transaction *auditTransaction) LockAudit(ctx context.Context, auditID, actorID string) (Audit, error) {
	id, err := parseUUID(auditID)
	if err != nil {
		return Audit{}, err
	}
	q := transaction.queries
	initial, err := q.GetSiteAuditByID(ctx, id)
	if err == nil && initial.SiteID.Valid {
		if _, err = q.LockSiteByID(ctx, initial.SiteID); err != nil {
			return Audit{}, err
		}
	}
	row, err := q.LockSiteAuditByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Audit{}, newServiceError("audit_not_found", http.StatusNotFound, "the audit was not found")
		}
		return Audit{}, fmt.Errorf("lock site audit: %w", err)
	}
	actor, err := parseUUID(actorID)
	if err != nil {
		return Audit{}, err
	}
	participant, err := q.IsReviewParticipant(ctx, dbgen.IsReviewParticipantParams{ID: id, ActorID: actor})
	if err != nil {
		return Audit{}, err
	}
	if participant {
		return Audit{}, newServiceError("self_review", 403, "independent review required")
	}
	transaction.locked = row
	// Decode snapshots only after the service checks status and draft revision.
	audit := Audit{ID: auditID, Action: Action(row.Action), Status: Status(row.Status), ReviewDraftRevision: row.ReviewDraftRevision}
	if row.SiteID.Valid {
		audit.SiteID, err = uuidString(row.SiteID)
	}
	return audit, err
}

func (transaction *auditTransaction) ReadLockedAudit(ctx context.Context) (Audit, error) {
	audit, err := auditFromRow(transaction.locked)
	if err != nil {
		return Audit{}, err
	}
	return normalizeAuditTaxonomy(ctx, transaction.queries, audit)
}
func (transaction *auditTransaction) PrepareSubmission(ctx context.Context, snapshot, current Snapshot) (Snapshot, error) {
	return prepareSubmission(ctx, transaction.queries, snapshot, current)
}

func (transaction *auditTransaction) LockSiteSnapshot(ctx context.Context, siteID string) (Snapshot, error) {
	id, err := parseUUID(siteID)
	if err != nil {
		return Snapshot{}, err
	}
	if _, err := transaction.queries.LockSiteByID(ctx, id); err != nil {
		return Snapshot{}, fmt.Errorf("lock target site: %w", err)
	}
	snapshot, err := loadSnapshot(ctx, transaction.queries, id)
	if err != nil || snapshot.BlogStatus != site.BlogExcluded {
		return snapshot, err
	}
	snapshot.lastNonBlogRevision, err = transaction.queries.LatestNonBlogClassificationRevision(ctx, id)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read the site classification revision: %w", err)
	}
	return snapshot, nil
}

func (transaction *auditTransaction) ResolveTaxonomy(ctx context.Context, reviewer auth.User, snapshot, current Snapshot) (Snapshot, error) {
	return resolveTaxonomy(ctx, transaction.queries, reviewer, snapshot, current)
}

func (transaction *auditTransaction) ApplySite(ctx context.Context, change reviewedSite, newShortID func() (string, error)) (Snapshot, error) {
	siteID, err := parseOptionalUUID(change.SiteID)
	if err != nil {
		return Snapshot{}, err
	}
	reviewerID, err := parseUUID(change.ReviewerID)
	if err != nil {
		return Snapshot{}, err
	}
	// Acquire endpoints before the graph lock, like interactive friend edits.
	if transaction.locked.Action == "CREATE" {
		if err = transaction.queries.LockRecommendationSources(ctx, transaction.locked.ID); err != nil {
			return Snapshot{}, err
		}
	}
	if err = transaction.queries.LockFriendGraphWrite(ctx); err != nil {
		return Snapshot{}, err
	}
	if siteID.Valid {
		row, e := transaction.queries.GetRegistrySiteByID(ctx, siteID)
		if e != nil {
			return Snapshot{}, e
		}
		a := transaction.locked
		if (a.Action == "RESTORE" || a.RemovalCycle.Valid) && (!a.RemovalCycle.Valid || row.RemovalCycle != a.RemovalCycle) {
			return Snapshot{}, newServiceError("site_revision_changed", 409, "the removal cycle changed")
		}
		if e = validateSubmissionAuthority(ctx, transaction.queries, row, submissionProvenance{Channel: a.SourceChannel, UserID: uuidText(a.SubmitterUserID), OwnershipID: uuidText(a.OwnershipID)}); e != nil {
			return Snapshot{}, e
		}
		if a.Action == "RESTORE" && a.SourceChannel != "FORMER_OWNER_RESTORE" {
			control, e := transaction.queries.SiteControl(ctx, row.ID)
			if e != nil {
				return Snapshot{}, e
			}
			if control.Former {
				return Snapshot{}, newServiceError("former_owner_required", 409, "former owner required")
			}
		}
		transaction.before, err = transaction.queries.CaptureSiteChange(ctx, siteID)
		if err != nil {
			return Snapshot{}, err
		}
	}
	transaction.newShortID = newShortID
	id, revision, err := transaction.applySnapshot(ctx, transaction.queries, change.Action, change.Current, change.Final, siteID, reviewerID, change.CreatesProgramDependencies)
	if err != nil {
		return Snapshot{}, err
	}
	final := change.Final
	final.SiteID, _ = uuidString(id)
	final.Revision = revision
	if change.Action == ActionCreate {
		created, e := transaction.queries.GetRegistrySiteByID(ctx, id)
		if e != nil {
			return Snapshot{}, e
		}
		final.ShortID = created.ShortID
	}
	return final, nil
}

func (transaction *auditTransaction) Approve(ctx context.Context, record decisionRecord) (Audit, error) {
	auditID, reviewerID, err := reviewRecordIDs(record.AuditID, record.ReviewerID)
	if err != nil {
		return Audit{}, err
	}
	siteID, err := parseUUID(record.Final.SiteID)
	if err != nil {
		return Audit{}, err
	}
	encoded, err := encodeSnapshot(record.Final)
	if err != nil {
		return Audit{}, err
	}
	updated, err := transaction.queries.ApproveSiteAudit(ctx, dbgen.ApproveSiteAuditParams{SiteID: siteID, FinalSnapshot: encoded, ReviewerComment: stringPointer(record.ReviewerComment), ReviewedBy: reviewerID, ID: auditID})
	if err != nil {
		return Audit{}, fmt.Errorf("approve site audit: %w", err)
	}
	audit, err := auditFromRow(updated)
	if err != nil {
		return Audit{}, err
	}
	if err = transaction.queries.RecordSiteChange(ctx, dbgen.RecordSiteChangeParams{SiteID: siteID, ActorID: reviewerID, AuditID: auditID, Kind: "AUDIT_" + updated.Action, Reason: record.ReviewerComment, BeforeState: transaction.before}); err != nil {
		return Audit{}, err
	}
	return projectAuditTaxonomy(ctx, transaction.queries, audit, true)
}

func (transaction *auditTransaction) Reject(ctx context.Context, record decisionRecord) (Audit, error) {
	auditID, reviewerID, err := reviewRecordIDs(record.AuditID, record.ReviewerID)
	if err != nil {
		return Audit{}, err
	}
	updated, err := transaction.queries.RejectSiteAudit(ctx, dbgen.RejectSiteAuditParams{ReviewerComment: stringPointer(record.ReviewerComment), ReviewedBy: reviewerID, ID: auditID})
	if err != nil {
		return Audit{}, fmt.Errorf("reject site audit: %w", err)
	}
	audit, err := auditFromRow(updated)
	if err != nil {
		return Audit{}, err
	}

	return projectAuditTaxonomy(ctx, transaction.queries, audit, true)
}
