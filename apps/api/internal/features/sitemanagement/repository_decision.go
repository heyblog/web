package sitemanagement

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"heyblog-api/internal/features/auth"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

// DNS and BlogsClub finish an external check started by the applicant.
// Worker receipts and manual reviews authenticate separately.
func lockVerificationApplicant(ctx context.Context, q *dbgen.Queries, input Decision) error {
	claim := input.Claim
	if input.Applicant == nil || input.Applicant.ID != claim.UserID {
		if claim.Method == BlogsClub {
			return failure("oauth_authorization_required", "Fresh BlogsClub authorization is required", 409)
		}
		return ErrNotFound
	}
	_, current, err := auth.LockSessionActor(ctx, q, *input.Applicant)
	if err != nil {
		return repositoryError(err)
	}
	if !current {
		if claim.Method == BlogsClub {
			return failure("oauth_actor_changed", "The account changed. Restart authorization.", 409)
		}
		return &auth.AuthError{StatusCode: 401, Code: "unauthorized", Message: "Authentication is required"}
	}
	applicantID, err := uuid(claim.UserID)
	if err != nil {
		return err
	}
	if err := checkClaimEmailChange(ctx, q, claim, applicantID); err != nil {
		return err
	}
	if claim.Method == BlogsClub {
		identity, err := q.GetUserProviderIdentity(ctx, dbgen.GetUserProviderIdentityParams{UserID: applicantID, Provider: "BLOGSCLUB"})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || identity.ProviderUserID != input.OAuthSubject {
			return failure("blogsclub_account_conflict", "The BlogsClub identity changed. Restart authorization.", 409)
		}
	}
	return nil
}

func (r *Repository) Decide(ctx context.Context, input Decision) (Claim, error) {
	err := r.transaction(ctx, func(q *dbgen.Queries) error {
		if err := lockDecisionActors(ctx, q, input); err != nil {
			return err
		}
		target, err := lockCurrentClaimSite(ctx, q, input.Claim.ShortID)
		if err != nil {
			return repositoryError(err)
		}
		id, err := uuid(input.Claim.ID)
		if err != nil {
			return err
		}
		row, err := q.LockSiteClaim(ctx, id)
		if err != nil {
			return repositoryError(err)
		}
		claim := mapClaim(dbgen.GetSiteClaimRow(row))
		if claim.Status != "PENDING" {
			return failure("claim_finished", "This verification application is already finished", 409)
		}
		if claim.UserID == "" {
			return failure("claim_anonymized", "The applicant account is no longer available", 409)
		}
		if claim.UserID != input.Claim.UserID || claim.Address != input.Claim.Address || claim.Method != input.Claim.Method ||
			claim.EmailChangeID != input.Claim.EmailChangeID || claim.EmailChangeOwnershipID != input.Claim.EmailChangeOwnershipID {
			return failure("proof_changed", "The verification application changed; reload it before checking", 409)
		}
		if input.Status == "VERIFIED" && claim.Method != Manual && claim.Method != BlogsClub && claim.TokenHash != input.Claim.TokenHash {
			return failure("proof_changed", "The verification proof changed; use the latest challenge", 409)
		}
		if input.Status == "VERIFIED" && target.Visibility == "REMOVED" {
			return failure("site_removed", "Removed sites cannot be verified", 409)
		}
		if input.Status == "VERIFIED" && claim.Method != Manual && claim.Method != BlogsClub && (claim.ExpiresAt == nil || !input.Now.Before(*claim.ExpiresAt)) {
			return failure("claim_expired", "This verification challenge has expired", 409)
		}
		siteID, err := uuid(claim.SiteID)
		if err != nil {
			return err
		}
		userID, err := uuid(claim.UserID)
		if err != nil {
			return err
		}
		var reviewerID string
		if input.Reviewer != nil {
			reviewerID = input.Reviewer.ID
		}
		actorID, err := uuid(reviewerID)
		if err != nil {
			return err
		}

		consumed := input.Status == "VERIFIED" && claim.EmailChangeID != ""
		if consumed {
			// A scoped proof is accepted here and applied only by email-change completion.
			if err := requireEmailChangeOwnership(ctx, q, claim, target.Address); err != nil {
				return err
			}
		} else if input.Status == "VERIFIED" {
			if _, err := q.ResolveOwnershipUser(ctx, userID); err != nil {
				return repositoryError(err)
			}
			owner, ownerErr := q.LockSiteOwnership(ctx, siteID)
			if ownerErr == nil && owner.OUserID != claim.UserID {
				return failure("site_already_owned", "This site already has a verified owner", 409)
			}
			if ownerErr != nil && !errors.Is(ownerErr, pgx.ErrNoRows) {
				return ownerErr
			}
			if errors.Is(ownerErr, pgx.ErrNoRows) {
				if claim.Address != target.Address {
					return failure("address_changed", "The registered site address changed; create a new verification application", 409)
				}
				if err := q.CreateSiteOwnership(ctx, dbgen.CreateSiteOwnershipParams{Column1: siteID, Column2: userID, Address: claim.Address, Column4: id}); err != nil {
					return err
				}
				consumed = true
			} else if owner.Address != target.Address && claim.Address == target.Address {
				if err := q.RefreshSiteOwnership(ctx, dbgen.RefreshSiteOwnershipParams{Column1: siteID, Address: claim.Address, Column3: id}); err != nil {
					return err
				}
				consumed = true
			}
			if err := q.SiteOwnershipEvent(ctx, dbgen.SiteOwnershipEventParams{Column1: siteID, Column2: userID, Column3: actorID, Action: "VERIFIED", Reason: "Site control verified", Evidence: claim.Evidence}); err != nil {
				return err
			}
		}
		params := dbgen.FinishSiteClaimParams{Column1: id, Status: input.Status, Column3: actorID, Column5: consumed}
		if input.Reason != "" {
			params.ReviewReason = &input.Reason
		}
		changed, err := q.FinishSiteClaim(ctx, params)
		if err != nil {
			return err
		}
		if changed == 0 {
			return failure("claim_expired", "This verification challenge has expired", 409)
		}
		return nil
	})
	if err != nil {
		return Claim{}, err
	}
	return r.Claim(ctx, input.Claim.ID)
}
func (r *Repository) Revoke(ctx context.Context, target Site, input OwnershipInput, actor auth.User) error {
	return r.transaction(ctx, func(q *dbgen.Queries) error {
		if err := lockClaimActor(ctx, q, actor, true); err != nil {
			return err
		}
		current, err := q.LockOwnershipReviewSite(ctx, target.ShortID)
		if err != nil {
			return repositoryError(err)
		}
		siteID, err := uuid(current.ID)
		if err != nil {
			return err
		}
		actorID, err := uuid(actor.ID)
		if err != nil {
			return err
		}
		owner, err := q.LockSiteOwnership(ctx, siteID)
		if errors.Is(err, pgx.ErrNoRows) {
			return failure("ownership_changed", "Site ownership changed; reload the current ownership", 409)
		}
		if err != nil {
			return err
		}
		if owner.OID != input.OwnershipID || owner.Revision != input.Revision {
			return failure("ownership_changed", "Site ownership changed; reload the current ownership", 409)
		}
		if owner.OUserID == actor.ID {
			return failure("self_review", "You cannot revoke your own site ownership", 403)
		}
		userID, err := uuid(owner.OUserID)
		if err != nil {
			return err
		}
		control, e := q.SiteControl(ctx, siteID)
		if e != nil {
			return e
		}
		if control.Blocker == "pending" {
			return failure("submission_pending", "Review the pending submission first", 409)
		}
		if err := q.LockFriendGraphWrite(ctx); err != nil {
			return err
		}
		before, e := q.CaptureSiteChange(ctx, siteID)
		if e != nil {
			return e
		}
		if err := q.InvalidateSiteClaims(ctx, siteID); err != nil {
			return err
		}
		if err := q.DeleteSiteOwnership(ctx, siteID); err != nil {
			return err
		}
		if err := q.SiteOwnershipEvent(ctx, dbgen.SiteOwnershipEventParams{Column1: siteID, Column2: userID, Column3: actorID, Action: "REVOKED", Reason: input.Reason, Evidence: &input.Evidence}); err != nil {
			return err
		}
		if err := q.BumpSiteRevision(ctx, siteID); err != nil {
			return err
		}
		return q.RecordSiteChange(ctx, dbgen.RecordSiteChangeParams{SiteID: siteID, ActorID: actorID, OwnerID: userID, Kind: "REVOKE", Reason: input.Reason, BeforeState: before})
	})
}
