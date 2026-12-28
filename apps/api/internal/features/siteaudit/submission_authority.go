package siteaudit

import (
	"context"
	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

// Both submissions and decisions check provenance while holding the target row lock.
func validateSubmissionAuthority(ctx context.Context, q *dbgen.Queries, row dbgen.SiteRegistrySite, p submissionProvenance) error {
	control, err := q.SiteControl(ctx, row.ID)
	if err != nil {
		return err
	}
	switch p.Channel {
	case "OWNER_UPDATE", "OWNER_DELETE":
		owner, err := parseUUID(p.OwnershipID)
		if err != nil {
			return err
		}
		user, err := parseOptionalUUID(p.UserID)
		if err != nil {
			return err
		}
		valid, err := q.HasActiveOwnerAudit(ctx, dbgen.HasActiveOwnerAuditParams{ID: owner, UserID: user, SiteID: row.ID})
		if err != nil {
			return err
		}
		if !valid || site.BlogStatus(row.BlogStatus) != site.BlogConfirmed {
			return newServiceError("site_ownership_changed", 409, "site ownership changed")
		}
	case "FORMER_OWNER_RESTORE":
		user, err := parseOptionalUUID(p.UserID)
		if err != nil {
			return err
		}
		_, err = q.GetFormerSite(ctx, dbgen.GetFormerSiteParams{ShortID: row.ShortID, Applicant: user})
		if isNotFound(err) || control.Owned {
			return newServiceError("former_owner_required", 403, "former site owner required")
		}
		return err
	default:
		if control.Owned {
			return checkDirect("owned")
		}
	}
	return nil
}
