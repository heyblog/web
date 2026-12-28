package sitemanagement

import (
	"context"

	"heyblog-api/internal/features/auth"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

func lockClaimActor(ctx context.Context, q *dbgen.Queries, actor auth.User, review bool) error {
	current, valid, err := auth.LockSessionActor(ctx, q, actor)
	if err != nil {
		return repositoryError(err)
	}
	if !valid {
		return &auth.AuthError{StatusCode: 401, Code: "unauthorized", Message: "Authentication is required"}
	}
	if review && !canReview(current) {
		return failure("forbidden", "Site verification review permission is required", 403)
	}
	return nil
}

func lockDecisionActors(ctx context.Context, q *dbgen.Queries, input Decision) error {
	claim := input.Claim
	if input.Status == "CANCELLED" {
		if input.Applicant == nil || input.Applicant.ID != claim.UserID || input.Reviewer != nil {
			return ErrNotFound
		}
		return lockClaimActor(ctx, q, *input.Applicant, false)
	}
	if input.Status == "VERIFIED" && input.Reviewer == nil {
		switch claim.Method {
		case DNS, BlogsClub:
			return lockVerificationApplicant(ctx, q, input)
		case Meta, File:
			// The worker receipt transaction validates the lease.
			return lockSiteClaimApplicant(ctx, q, claim)
		}
	}
	if claim.Method != Manual || input.Reviewer == nil || (input.Status != "VERIFIED" && input.Status != "REJECTED") {
		return ErrNotFound
	}
	reviewer := *input.Reviewer
	if reviewer.ID == claim.UserID {
		return failure("self_review", "You cannot review your own verification application", 403)
	}
	// Two administrators can review each other's claims. Lock both accounts
	// in UUID order before locking the site to avoid a circular wait.
	approve := input.Status == "VERIFIED"
	if approve && claim.UserID < reviewer.ID {
		if err := lockSiteClaimApplicant(ctx, q, claim); err != nil {
			return err
		}
	}
	if err := lockClaimActor(ctx, q, reviewer, true); err != nil {
		return err
	}
	if approve && claim.UserID > reviewer.ID {
		return lockSiteClaimApplicant(ctx, q, claim)
	}
	return nil
}
