package siteaudit

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/auth"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type ManagementInput struct {
	ExpectedRevision int64      `json:"expected_revision" minimum:"1"`
	Reason           string     `json:"reason" minLength:"1" maxLength:"2000"`
	Site             *SiteInput `json:"site,omitempty"`
	Evidence         string     `json:"evidence,omitempty"`
}

type ManagedDetail struct {
	Monitorable bool     `json:"monitorable"`
	Site        Snapshot `json:"site"`
	Blocker     string   `json:"blocker"`
	Owned       bool     `json:"owned"`
	PendingID   string   `json:"pending_id,omitempty"`
}

type Change struct {
	ID               string    `json:"id"`
	Actor            string    `json:"actor,omitempty"`
	ActorName        string    `json:"actor_name,omitempty"`
	ActorUsername    string    `json:"actor_username,omitempty"`
	OriginalRevision int64     `json:"original_revision,omitempty"`
	Kind             string    `json:"kind"`
	Reason           string    `json:"reason"`
	Revision         int64     `json:"revision"`
	At               time.Time `json:"at"`
	AuditID          string    `json:"audit_id,omitempty"`
	BatchID          string    `json:"batch_id,omitempty"`
	Reverts          string    `json:"reverts,omitempty"`
	CanRevert        bool      `json:"can_revert"`
	Before           string    `json:"before"`
	After            string    `json:"after"`
}
type History struct {
	Items    []Change `json:"items"`
	Revision int64    `json:"revision"`
}

func blocker(reason, visibility string) string {
	if reason == "" && visibility == "REMOVED" {
		return "removed"
	}
	return reason
}

func checkDirect(reason string) error {
	switch reason {
	case "":
		return nil
	case "pending":
		return newServiceError("submission_pending", 409, "review the pending submission first")
	case "redirected":
		return newServiceError("site_redirected", 409, "this site has been redirected")
	case "owned":
		return newServiceError("site_owned", 409, "this site has a verified owner")
	default:
		return newServiceError("site_removed", 409, "restore this site before editing")
	}
}

func canAnnotate(user auth.User) bool {
	return user.Role == auth.RoleSysAdmin || user.Role == auth.RoleAdmin && slices.Contains(user.Permissions, auth.PermissionSiteAnnotation)
}
func allowedChange(actor auth.User, kind string) bool {
	switch kind {
	case "UPDATE", "DELETE", "RESTORE":
		return canManageSites(actor)
	case "ANNOTATION":
		return canAnnotate(actor)
	case "REVOKE":
		return canReview(actor)
	default:
		return false
	}
}
func managedRow(ctx context.Context, q *dbgen.Queries, short string, lock bool) (dbgen.SiteRegistrySite, error) {
	row, err := q.GetRegistrySiteByShortID(ctx, short)
	if err == nil && lock {
		row, err = q.LockSiteByID(ctx, row.ID)
	}
	if isNotFound(err) {
		return row, newServiceError("site_not_found", 404, "site not found")
	}
	return row, err
}
func managedDetail(ctx context.Context, q *dbgen.Queries, user auth.User, row dbgen.SiteRegistrySite) (ManagedDetail, error) {
	var result ManagedDetail
	control, err := q.SiteControl(ctx, row.ID)
	if err != nil {
		return result, err
	}
	result.Monitorable = control.Blocker != "redirected" && row.BlogStatus == "BLOG" && row.Visibility != "REMOVED"
	result.Blocker, result.Owned = control.Blocker, control.Owned
	if canReview(user) && control.Blocker == "pending" {
		result.PendingID, err = q.AnnotationPendingAudit(ctx, dbgen.AnnotationPendingAuditParams{SiteID: row.ID, Host: row.NormalizedHost})
		if err != nil {
			return result, err
		}
	}
	result.Site, err = loadSnapshot(ctx, q, row.ID)
	return result, err
}
func (r *Repository) ManagedSite(ctx context.Context, user auth.User, short string) (ManagedDetail, error) {
	row, err := managedRow(ctx, r.queries, short, false)
	if err != nil {
		return ManagedDetail{}, err
	}
	if site.BlogStatus(row.BlogStatus) == site.BlogURLInvalid && canReview(user) {
		detail, err := managedDetail(ctx, r.queries, user, row)
		if err != nil || detail.Owned {
			return detail, err
		}
	}
	if site.BlogStatus(row.BlogStatus) != site.BlogConfirmed {
		return ManagedDetail{}, annotationNotFound()
	}
	return managedDetail(ctx, r.queries, user, row)
}

func uuidText(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}
	return id.String()
}
func (r *Repository) SiteHistory(ctx context.Context, user auth.User, short string) (History, error) {
	row, err := managedRow(ctx, r.queries, short, false)
	if err != nil {
		return History{}, err
	}
	control, err := r.queries.SiteControl(ctx, row.ID)
	if err != nil {
		return History{}, err
	}
	rows, err := r.queries.SiteChanges(ctx, row.ID)
	if err != nil {
		return History{}, err
	}
	h := History{Revision: row.Revision, Items: []Change{}}
	for _, v := range rows {
		if (v.Kind == "REVOKE" || v.RestoresOwner) && !canReview(user) {
			continue
		}
		change := Change{
			ID: uuidText(v.ID), Kind: v.Kind, Actor: uuidText(v.ActorID),
			ActorName: v.ActorName, ActorUsername: v.ActorUsername,
			Reason: v.Reason, Revision: v.SiteRevision, At: v.CreatedAt.Time, BatchID: uuidText(v.BatchID),
			Reverts: uuidText(v.Reverts), OriginalRevision: v.OriginalRevision, Before: v.PriorName, After: v.ResultName,
		}
		if !canReview(user) && v.AuditID.Valid {
			change.Reason = ""
		}
		if canReview(user) {
			change.AuditID = uuidText(v.AuditID)
		}
		change.CanRevert = v.Latest && allowedChange(user, v.Kind) && control.Blocker == ""
		if v.Kind == "REVOKE" {
			change.CanRevert = change.CanRevert && v.OwnerID.Valid && uuidText(v.OwnerID) != user.ID
		}
		h.Items = append(h.Items, change)
	}
	return h, nil
}

func (r *Repository) Manage(ctx context.Context, actor auth.User, short string, action Action, changeID string, in ManagementInput) (ManagedDetail, error) {
	var result ManagedDetail
	in.Reason = strings.TrimSpace(in.Reason)
	if in.ExpectedRevision < 1 || in.Reason == "" || len(in.Reason) > 2000 {
		return result, ErrInvalidSubmission
	}
	if changeID == "" && !canManageSites(actor) {
		return result, newServiceError("forbidden", 403, "site management permission required")
	}
	actorID, err := parseUUID(actor.ID)
	if err != nil {
		return result, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := r.queries.WithTx(tx)
	if err = q.LockTaxonomy(ctx); err != nil {
		return result, err
	}
	row, err := managedRow(ctx, q, short, true)
	if err != nil {
		return result, err
	}
	if row.Revision != in.ExpectedRevision {
		return result, annotationConflict()
	}
	control, err := q.SiteControl(ctx, row.ID)
	if err != nil {
		return result, err
	}
	if err = checkDirect(control.Blocker); err != nil {
		return result, err
	}
	if err = q.LockFriendGraphWrite(ctx); err != nil {
		return result, err
	}
	record := dbgen.RecordSiteChangeParams{SiteID: row.ID, ActorID: actorID, Kind: string(action), Reason: in.Reason}
	record.BeforeState, err = q.CaptureSiteChange(ctx, row.ID)
	if err != nil {
		return result, err
	}
	if changeID != "" {
		record.Reverts, err = parseUUID(changeID)
		if err != nil {
			return result, annotationNotFound()
		}
		record.Kind = "REVERT"
		err = compensate(ctx, q, actor, record, in.Evidence)
	} else {
		err = directChange(ctx, q, row, actor, action, in)
	}
	if err != nil {
		return result, err
	}
	if err = q.RecordSiteChange(ctx, record); err != nil {
		return result, err
	}
	if changeID == "" {
		result, err = managedDetail(ctx, q, actor, row)
		if err != nil {
			return result, err
		}
	}
	return result, tx.Commit(ctx)
}

func compensate(ctx context.Context, q *dbgen.Queries, actor auth.User, record dbgen.RecordSiteChangeParams, evidence string) error {
	c, err := q.ReversibleSiteChange(ctx, dbgen.ReversibleSiteChangeParams{ID: record.Reverts, SiteID: record.SiteID})
	if errors.Is(err, pgx.ErrNoRows) {
		return annotationConflict()
	}
	if err != nil {
		return err
	}
	if !allowedChange(actor, c.Kind) {
		return newServiceError("forbidden", 403, "original operation permission required")
	}
	if c.Kind != "REVOKE" {
		err = q.RestoreSiteChange(ctx, dbgen.RestoreSiteChangeParams{ChangeID: c.ID, ActorID: record.ActorID})
		var dbErr *pgconn.PgError
		if errors.As(err, &dbErr) && strings.HasPrefix(dbErr.Code, "23") {
			return annotationConflict()
		}
		return err
	}
	evidence = strings.TrimSpace(evidence)
	if evidence == "" || len(evidence) > 2000 {
		return ErrInvalidSubmission
	}
	if !c.OwnerID.Valid || c.OwnerID == record.ActorID {
		return newServiceError("self_review", 403, "independent review required")
	}
	n, err := q.ReinstateSiteOwnership(ctx, c.ID)
	if err != nil {
		return err
	}
	if n != 1 {
		return annotationConflict()
	}
	if err = q.BumpSiteRevision(ctx, c.SiteID); err != nil {
		return err
	}
	return q.SiteOwnershipEvent(ctx, dbgen.SiteOwnershipEventParams{Column1: c.SiteID, Column2: c.OwnerID, Column3: record.ActorID, Action: "VERIFIED", Reason: record.Reason, Evidence: &evidence})
}

func directChange(ctx context.Context, q *dbgen.Queries, row dbgen.SiteRegistrySite, actor auth.User, action Action, in ManagementInput) error {
	if site.BlogStatus(row.BlogStatus) != site.BlogConfirmed {
		return annotationNotFound()
	}
	if row.Visibility == "REMOVED" && action != ActionRestore {
		return checkDirect("removed")
	}
	current, err := loadSnapshot(ctx, q, row.ID)
	if err != nil {
		return err
	}
	input := SubmissionInput{Reason: in.Reason}
	if action == ActionUpdate {
		if in.Site == nil {
			return ErrInvalidSubmission
		}
		input.Site = *in.Site
	}
	final, err := proposedForAction(action, input, current)
	if err != nil {
		return err
	}
	creates := false
	if action == ActionUpdate {
		final, err = prepareSubmission(ctx, q, final, current)
		if err != nil {
			return err
		}
		if len(buildSnapshotDiff(current, final)) == 0 {
			return newServiceError("submission_no_changes", 422, "no site changes")
		}
		for _, part := range final.Components {
			if part.Role == "SITE_PROGRAM" && part.ID == "" {
				creates = true
			}
		}
		final, err = resolveTaxonomy(ctx, q, actor, final, current)
		if err != nil {
			return err
		}
	}
	actorID, err := parseUUID(actor.ID)
	if err != nil {
		return err
	}
	tr := auditTransaction{queries: q}
	_, _, err = tr.applySnapshot(ctx, q, action, current, final, row.ID, actorID, creates)
	return err
}
