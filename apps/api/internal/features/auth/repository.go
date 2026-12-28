package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type dbUser struct {
	SessionVersion            string
	ProfileConfirmationStatus string
	UsernameChangesUsed       int32
	UpdatedAt                 time.Time
	DeletionRequestedAt       *time.Time
	ID                        string
	Email                     *string
	Username                  string
	DisplayName               string
	PasswordHash              *string
	AvatarURL                 *string
	Role                      string
	AccessStatus              string
	VerifiedAt                *time.Time
	AuthVersion               int32
	CreatedAt                 time.Time
	LastLoginAt               *time.Time
}

type repository struct {
	pool    *pgxpool.Pool
	queries *dbgen.Queries
}

func newRepository(pool *pgxpool.Pool) *repository {
	return &repository{pool: pool, queries: dbgen.New(pool)}
}

func (repo *repository) userByID(ctx context.Context, id string) (dbUser, error) {
	parsed, err := parseUUID(id)
	if err != nil {
		return dbUser{}, err
	}
	row, err := repo.queries.GetUserByID(ctx, parsed)
	return mapUser(row), err
}

// Read the account generation, permissions and provider bindings from one
// snapshot so a concurrent overwrite cannot mix two different identities.
func (repo *repository) sessionPrincipal(ctx context.Context, id string) (User, error) {
	parsed, err := parseUUID(id)
	if err != nil {
		return User{}, err
	}
	row, err := repo.queries.GetSessionUser(ctx, parsed)
	if err != nil {
		return User{}, err
	}
	return accountDTO(sessionUser(row.IdentityUser, row.SessionVersion), row.Permissions, row.OauthProviders), nil
}

func sessionUser(row dbgen.IdentityUser, version string) dbUser {
	user := mapUser(row)
	user.SessionVersion = version
	return user
}

func (user dbUser) matchesActor(actor User) bool {
	return user.ID == actor.ID && isActive(user) && user.DeletionRequestedAt == nil && user.ProfileConfirmationStatus != "PENDING" &&
		user.AuthVersion == actor.AuthVersion && user.SessionVersion == actor.sessionVersion
}

// LockSessionActor validates a previously authenticated actor under the account
// lock and returns the current principal, including current review permissions.
func LockSessionActor(ctx context.Context, q *dbgen.Queries, actor User) (User, bool, error) {
	id, err := parseUUID(actor.ID)
	if err != nil {
		return User{}, false, err
	}
	if _, err := q.GetUserForUpdate(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, false, nil
		}
		return User{}, false, err
	}
	row, err := q.GetSessionUser(ctx, id)
	if err != nil {
		return User{}, false, err
	}
	current := sessionUser(row.IdentityUser, row.SessionVersion)
	if !current.matchesActor(actor) {
		return User{}, false, nil
	}
	return accountDTO(current, row.Permissions, row.OauthProviders), true, nil
}

// Read the generation under the same row lock as the account mutation.
func lockSessionUser(ctx context.Context, q *dbgen.Queries, id pgtype.UUID) (dbUser, error) {
	row, err := q.GetUserForUpdate(ctx, id)
	if err != nil {
		return dbUser{}, err
	}
	version, err := q.GetSessionVersion(ctx, id)
	return sessionUser(row, version), err
}

func (repo *repository) passwordLoginUser(ctx context.Context, identifier string) (dbUser, error) {
	var args dbgen.GetPasswordLoginUserParams
	if strings.Contains(identifier, "@") {
		email := normalizeEmail(identifier)
		args.Email = &email
	} else {
		username := strings.ToLower(identifier)
		args.Username = &username
	}
	row, err := repo.queries.GetPasswordLoginUser(ctx, args)
	return sessionUser(row.IdentityUser, row.SessionVersion), err
}

func (repo *repository) userByEmail(ctx context.Context, email string) (dbUser, error) {
	row, err := repo.queries.GetPasswordLoginUser(ctx, dbgen.GetPasswordLoginUserParams{Email: &email})
	return sessionUser(row.IdentityUser, row.SessionVersion), err
}
func (repo *repository) userByUsername(ctx context.Context, username string) (dbUser, error) {
	user, err := repo.queries.GetUserByUsername(ctx, username)
	return mapUser(user), err
}

func (repo *repository) createUser(ctx context.Context, username, email, displayName string, passwordHash *string) (dbUser, error) {
	user, err := repo.queries.CreateUser(ctx, dbgen.CreateUserParams{Email: email, Username: username, DisplayName: displayName, PasswordHash: passwordHash})
	return mapUser(user), err
}

func (repo *repository) recordPasswordLogin(ctx context.Context, user dbUser) (dbUser, error) {
	parsed, err := parseUUID(user.ID)
	if err != nil {
		return dbUser{}, err
	}
	row, err := repo.queries.RecordPasswordLogin(ctx, dbgen.RecordPasswordLoginParams{ID: parsed, AuthVersion: user.AuthVersion, SessionVersion: user.SessionVersion})
	if isNotFound(err) {
		return dbUser{}, invalidCredentials()
	}
	return sessionUser(row, user.SessionVersion), err
}
func (repo *repository) updatePassword(ctx context.Context, user User, hash string) (dbUser, error) {
	parsed, err := parseUUID(user.ID)
	if err != nil {
		return dbUser{}, err
	}
	row, err := repo.queries.SetSessionUserPassword(ctx, dbgen.SetSessionUserPasswordParams{ID: parsed, AuthVersion: user.AuthVersion, SessionVersion: user.sessionVersion, PasswordHash: hash})
	if isNotFound(err) {
		return dbUser{}, newAuthError("unauthenticated", 401, "account authentication changed")
	}
	return sessionUser(row, user.sessionVersion), err
}

func mapUser(row dbgen.IdentityUser) dbUser {
	var verified, lastLogin *time.Time
	if row.EmailVerifiedAt.Valid {
		verified = &row.EmailVerifiedAt.Time
	}
	if row.LastLoginAt.Valid {
		lastLogin = &row.LastLoginAt.Time
	}
	var deletion *time.Time
	if row.DeletionRequestedAt.Valid {
		deletion = &row.DeletionRequestedAt.Time
	}
	return dbUser{ProfileConfirmationStatus: row.ProfileConfirmationStatus, UsernameChangesUsed: row.UsernameChangesUsed, UpdatedAt: row.UpdatedAt.Time, DeletionRequestedAt: deletion, ID: row.ID.String(), Email: row.Email, Username: row.Username, DisplayName: row.DisplayName, PasswordHash: row.PasswordHash, Role: row.Role, AccessStatus: row.AccessStatus, VerifiedAt: verified, AuthVersion: row.AuthVersion, CreatedAt: row.CreatedAt.Time, LastLoginAt: lastLogin}
}
func parseUUID(value string) (pgtype.UUID, error) {
	var parsed pgtype.UUID
	if err := parsed.Scan(value); err != nil {
		return pgtype.UUID{}, fmt.Errorf("parse user id: %w", err)
	}
	return parsed, nil
}
func timestamp(value time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: value, Valid: true}
}
func isNotFound(err error) bool                         { return errors.Is(err, pgx.ErrNoRows) }
func repositoryError(operation string, err error) error { return fmt.Errorf("%s: %w", operation, err) }
