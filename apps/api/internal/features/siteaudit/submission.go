package siteaudit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"

	"heyblog-api/internal/domain/site"
)

func (service *Service) Submit(
	ctx context.Context,
	action Action,
	targetShortID string,
	input SubmissionInput,
) (SubmissionResult, error) {
	return service.submit(ctx, action, targetShortID, input, submissionProvenance{Channel: "ANONYMOUS"})
}

func (service *Service) submit(ctx context.Context, action Action, targetShortID string, input SubmissionInput, provenance submissionProvenance) (SubmissionResult, error) {
	normalized, err := normalizeSubmission(action, input, provenance.UserID != "")
	if err != nil {
		return SubmissionResult{}, err
	}
	if normalized.Relist && action != ActionCreate {
		return SubmissionResult{}, ErrInvalidSubmission
	}
	base := Snapshot{Visibility: "VISIBLE"}
	if action == ActionCreate {
		address, addressErr := site.NormalizeAddress(normalized.Site.URL)
		if addressErr != nil {
			return SubmissionResult{}, fmt.Errorf("%w: address: %w", ErrInvalidSubmission, addressErr)
		}
		existing, lookupErr := service.repository.ExistingSiteForHost(ctx, address.NormalizedHost)
		if lookupErr != nil {
			return SubmissionResult{}, lookupErr
		}
		if normalized.Relist && (existing == nil || existing.Visibility != "REMOVED" || existing.Owned || existing.BlogStatus != site.BlogConfirmed || provenance.Channel == "OWNER_FRIEND_LINK") {
			return SubmissionResult{}, siteAddressConflictError()
		}
		if normalized.Relist {
			base, err = service.repository.SubmissionSite(ctx, existing.ShortID)
			if err != nil {
				return SubmissionResult{}, err
			}
			if base.Visibility != "REMOVED" || base.NormalizedHost != address.NormalizedHost || base.BasePath != address.BasePath {
				return SubmissionResult{}, siteAddressConflictError()
			}
			base.resubmission = true
			action = ActionUpdate
			if normalized.Reason == "" {
				normalized.Reason = "申请重新收录"
			}
		} else if existing != nil {
			if !existing.BlogStatus.IsValid() || existing.BlogStatus == site.BlogConfirmed {
				return SubmissionResult{}, siteAddressConflictError()
			}
			base, err = service.repository.ResubmissionSite(ctx, existing.ShortID)
			if err != nil {
				return SubmissionResult{}, err
			}
			if base.NormalizedHost != address.NormalizedHost {
				return SubmissionResult{}, newServiceError("site_revision_changed", http.StatusConflict, "the site address changed; resubmit the application")
			}
			base.resubmission = true
			action = ActionUpdate
			if normalized.Reason == "" {
				normalized.Reason = "申请收录为博客"
			}
		}
	} else {
		if err := site.ValidateShortID(targetShortID); err != nil {
			return SubmissionResult{}, fmt.Errorf("%w: target site short ID is invalid", ErrInvalidSubmission)
		}
		var err error
		base, err = service.repository.SubmissionSite(ctx, targetShortID)
		if err != nil {
			return SubmissionResult{}, err
		}
	}
	if action != ActionCreate {
		if base.Blocker == "redirected" {
			return SubmissionResult{}, checkDirect(base.Blocker)
		}
		if base.Owned && provenance.Channel != "OWNER_UPDATE" && provenance.Channel != "OWNER_DELETE" {
			return SubmissionResult{}, checkDirect("owned")
		}
		if action == ActionRestore && base.Former && provenance.Channel != "FORMER_OWNER_RESTORE" {
			return SubmissionResult{}, newServiceError("former_owner_required", 409, "request re-listing instead")
		}
		if action == ActionUpdate && base.Visibility == "REMOVED" && !normalized.Relist {
			return SubmissionResult{}, checkDirect("removed")
		}
	}
	base.Owned = false
	base.Former = false
	base.Blocker = ""
	proposed, err := proposedForAction(action, normalized, base)
	if err != nil {
		return SubmissionResult{}, err
	}
	if normalized.Relist {
		proposed.Visibility = "VISIBLE"
		proposed.VisibilityReason = ""
	}
	if action == ActionCreate || action == ActionUpdate {
		proposed, err = service.repository.PrepareSubmission(ctx, proposed, base)
		if err != nil {
			return SubmissionResult{}, err
		}
	}
	if action == ActionUpdate && !base.resubmission && len(buildSnapshotDiff(base, proposed)) == 0 {
		return SubmissionResult{}, newServiceError("submission_no_changes", http.StatusUnprocessableEntity, "the update does not change the site")
	}
	secret, secretHash, err := newLookupSecret()
	if err != nil {
		return SubmissionResult{}, err
	}
	auditID, err := service.repository.CreateSubmission(ctx, submissionRecord{
		Action: action, Base: base, Proposed: proposed, Input: normalized, LookupHash: secretHash, Provenance: provenance,
	})
	if err != nil {
		return SubmissionResult{}, err
	}
	if provenance.UserID != "" {
		secret = ""
	}
	return SubmissionResult{AuditID: auditID, LookupToken: secret, Action: submittedAction(action, base), Intent: submissionIntent(action, base), Status: StatusPending, ShortID: targetShortID}, nil
}

func proposedForAction(action Action, input SubmissionInput, base Snapshot) (Snapshot, error) {
	switch action {
	case ActionCreate, ActionUpdate:
		return BuildProposedSnapshot(input.Site, base)
	case ActionDelete:
		if base.Visibility == "REMOVED" {
			return Snapshot{}, newServiceError("site_already_removed", http.StatusConflict, "the target site is already removed")
		}
		base.Visibility = "REMOVED"
		base.VisibilityReason = input.Reason
		return base, nil
	case ActionRestore:
		if base.Visibility != "REMOVED" {
			return Snapshot{}, newServiceError("site_not_removed", http.StatusConflict, "only a removed site can be restored")
		}
		base.Visibility = "VISIBLE"
		base.VisibilityReason = ""
		return base, nil
	default:
		return Snapshot{}, fmt.Errorf("%w: unsupported action", ErrInvalidSubmission)
	}
}

func newLookupSecret() (string, []byte, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", nil, fmt.Errorf("generate audit lookup credential: %w", err)
	}
	digest := sha256.Sum256(secret)
	return base64.RawURLEncoding.EncodeToString(secret), digest[:], nil
}

func submittedAction(action Action, base Snapshot) Action {
	if base.resubmission {
		return ActionCreate
	}
	return action
}
