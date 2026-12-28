package databasebackup

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type oauthSubject struct{ provider, subject string }

// Only collisions with retained administrators survive an overwrite. A choice
// resolves a collision exactly when it removes the conflicting source account.
type adminInventory struct {
	actor                       string
	selfReviews                 map[string]bool
	retained, usernames, emails map[string]bool
	subjects                    map[oauthSubject]bool
	oauthIDs, users, owners     map[string]bool
	sources                     []SourceAdmin
	conflicts                   map[string]map[string]bool
}

func readTargetAdmins(ctx context.Context, tx pgx.Tx, actor string) (*adminInventory, error) {
	a := &adminInventory{
		actor: actor, selfReviews: map[string]bool{},
		retained: map[string]bool{}, usernames: map[string]bool{}, emails: map[string]bool{},
		subjects: map[oauthSubject]bool{}, oauthIDs: map[string]bool{},
		users: map[string]bool{}, owners: map[string]bool{}, conflicts: map[string]map[string]bool{},
	}
	rows, err := tx.Query(ctx, `SELECT u.id::text,u.username,coalesce(u.email,''),coalesce(o.provider,''),coalesce(o.provider_user_id,''),coalesce(o.id::text,'')
 FROM identity.users u LEFT JOIN identity.oauth_identities o ON o.user_id=u.id WHERE u.role='SYS_ADMIN'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, email, oauthID string
		var key oauthSubject
		if err := rows.Scan(&id, &name, &email, &key.provider, &key.subject, &oauthID); err != nil {
			return nil, err
		}
		a.retained[id], a.usernames[name] = true, true
		if email != "" {
			a.emails[email] = true
		}
		if key.provider != "" {
			a.subjects[key], a.oauthIDs[oauthID] = true, true
		}
	}
	return a, rows.Err()
}

func (a *adminInventory) conflict(id, code string) {
	if a.conflicts[code] == nil {
		a.conflicts[code] = map[string]bool{}
	}
	a.conflicts[code][id] = true
}

func (a *adminInventory) check(header Header, dataset string, raw json.RawMessage) error {
	switch dataset {
	case "directory.site_claims", "site_relations.site_claims":
		var claim struct {
			UserID     *uuid.UUID `json:"user_id"`
			ReviewedBy *uuid.UUID `json:"reviewed_by"`
		}
		if json.Unmarshal(raw, &claim) != nil {
			return ErrInvalid
		}
		if claim.UserID == nil || claim.ReviewedBy == nil {
			return nil
		}
		applicant, reviewer := claim.UserID.String(), claim.ReviewedBy.String()
		// Mapping either end of a review to the other would violate site_claims_check1.
		if applicant == a.actor {
			a.selfReviews[reviewer] = true
		} else if reviewer == a.actor {
			a.selfReviews[applicant] = true
		}
	case "identity.users":
		var user struct{ ID, Username, Email, Role string }
		if json.Unmarshal(raw, &user) != nil {
			return ErrInvalid
		}
		id, err := uuid.Parse(user.ID)
		if err != nil || id.String() != user.ID || user.ID == header.ExcludedSystemAdminID || a.users[user.ID] {
			return ErrInvalid
		}
		a.users[user.ID] = true
		if user.Role == "SYS_ADMIN" {
			if header.Version != 2 {
				return ErrInvalid
			}
			a.sources = append(a.sources, SourceAdmin{ID: user.ID, Username: user.Username, Issues: []Issue{}})
		}
		if a.retained[user.ID] {
			if user.Role != "SYS_ADMIN" {
				a.conflict(user.ID, "admin_id_conflict")
			}
			return nil
		}
		if a.usernames[user.Username] {
			a.conflict(user.ID, "admin_username_conflict")
		}
		if a.emails[user.Email] {
			a.conflict(user.ID, "admin_email_conflict")
		}
	case "identity.oauth_identities", "identity.email_verification_codes", "identity.password_reset_tokens", "identity.user_management_permissions":
		var row struct {
			ID       string
			UserID   string `json:"user_id"`
			Provider string
			Subject  string `json:"provider_user_id"`
		}
		if json.Unmarshal(raw, &row) != nil {
			return ErrInvalid
		}
		id, err := uuid.Parse(row.UserID)
		if err != nil || id.String() != row.UserID || row.UserID == header.ExcludedSystemAdminID {
			return ErrInvalid
		}
		a.owners[row.UserID] = true
		if dataset == "identity.oauth_identities" && !a.retained[row.UserID] &&
			(a.oauthIDs[row.ID] || a.subjects[oauthSubject{row.Provider, row.Subject}]) {
			a.conflict(row.UserID, "admin_oauth_conflict")
		}
	}
	return nil
}

func (a *adminInventory) complete(ctx context.Context, tx pgx.Tx, p *Inspection) error {
	// Sections may appear in any order. Validate authentication owners once all rows are known.
	for owner := range a.owners {
		if !a.users[owner] {
			return ErrInvalid
		}
	}
	if p.Version == 1 {
		a.sources = []SourceAdmin{{ID: p.ExcludedSystemAdminID, Issues: []Issue{}}}
	}
	if len(a.sources) == 0 {
		return ErrInvalid
	}
	for i := range a.sources {
		admin := &a.sources[i]
		for _, code := range []string{"admin_id_conflict", "admin_username_conflict", "admin_email_conflict", "admin_oauth_conflict"} {
			ids := a.conflicts[code]
			if len(ids) > 1 || len(ids) == 1 && !ids[admin.ID] {
				admin.Issues = append(admin.Issues, Issue{Code: code})
			}
		}
		if a.selfReviews[admin.ID] {
			admin.Issues = append(admin.Issues, Issue{Code: "admin_claim_self_review_conflict"})
		}
		if len(admin.Issues) == 0 && p.TargetReady {
			p.CanRestore = true
		}
	}
	p.SourceAdmins, p.TargetAdmins = a.sources, len(a.retained)
	rows, err := tx.Query(ctx, "SELECT dataset,total FROM directory.backup_counts()")
	if err != nil {
		return err
	}
	p.TargetDatasets, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Dataset])
	if err != nil {
		return err
	}
	return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM directory.backup_graph_rows('vertices')),
 (SELECT count(*) FROM directory.backup_graph_rows('edges'))`).Scan(&p.TargetGraph.Vertices, &p.TargetGraph.Edges)
}

func (p Inspection) permits(source string) bool {
	return p.CanRestore && slices.ContainsFunc(p.SourceAdmins, func(a SourceAdmin) bool { return a.ID == source && len(a.Issues) == 0 })
}
