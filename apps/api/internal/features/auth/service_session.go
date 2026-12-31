package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"heyblog-api/internal/platform/apperror"

	"github.com/redis/go-redis/v9"
)

func (service *Service) Current(ctx context.Context, request *http.Request) (User, error) {
	user, err := service.CurrentSession(ctx, request)
	if err != nil {
		return User{}, err
	}
	if user.ProfileConfirmationRequired {
		return User{}, newAuthError("profile_confirmation_required", 403, "confirm your account profile to continue")
	}
	return user, nil
}

const sessionPrefix = "heyblog:auth:session:"

type storedSession struct {
	key, value, family string
}

func (service *Service) sessionClaims(request *http.Request, kind string) (tokenClaims, error) {
	secret := service.config.AccessSecret
	if kind == "refresh" {
		secret = service.config.RefreshSecret
	}
	cookie, err := request.Cookie("heyblog_" + kind + "_token")
	if err != nil {
		return tokenClaims{}, newAuthError("unauthenticated", 401, "authentication is required")
	}
	return verifyToken(cookie.Value, secret, kind, time.Now())
}

func (service *Service) readSession(ctx context.Context, request *http.Request, kind string) (User, storedSession, error) {
	claims, err := service.sessionClaims(request, kind)
	if err != nil {
		return User{}, storedSession{}, err
	}
	return service.loadSession(ctx, claims, kind, sessionAudience(ctx))
}

func (service *Service) loadSession(ctx context.Context, claims tokenClaims, kind, audience string) (User, storedSession, error) {
	key := sessionPrefix + claims.SessionID
	value, err := service.redis.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return User{}, storedSession{}, newAuthError("session_expired", 401, "authentication is required")
	}
	if err != nil {
		return User{}, storedSession{}, sessionUnavailable(err)
	}
	var record sessionRecord
	if json.Unmarshal([]byte(value), &record) != nil || record.UserID != claims.Subject || record.AuthVersion != claims.AuthVersion || record.ExpiresAt <= time.Now().Unix() {
		return User{}, storedSession{}, newAuthError("session_expired", 401, "authentication is required")
	}
	record.normalize(claims.SessionID)
	if record.Audience != audience {
		return User{}, storedSession{}, expiredSession()
	}
	revoked, err := service.redis.Exists(ctx, revokedPrefix+record.Family).Result()
	if err != nil {
		return User{}, storedSession{}, sessionUnavailable(err)
	}
	if revoked != 0 {
		return User{}, storedSession{}, expiredSession()
	}
	user, err := service.repo.sessionPrincipal(ctx, claims.Subject)
	if err != nil && !isNotFound(err) {
		return User{}, storedSession{}, sessionUnavailable(err)
	}
	if isNotFound(err) || !user.Active || user.AuthVersion != claims.AuthVersion || user.sessionVersion != record.SessionVersion {
		invalidAccount := "unauthenticated"
		if kind == "refresh" {
			invalidAccount = "session_expired"
		}
		return User{}, storedSession{}, newAuthError(invalidAccount, 401, "authentication is required")
	}
	return user, storedSession{key, value, record.Family}, nil
}

func (service *Service) CurrentSession(ctx context.Context, request *http.Request) (User, error) {
	user, _, err := service.readSession(ctx, request, "access")
	return user, err
}

// Compare the exact session we validated. Store first so a failed SET never consumes it.
// SSO preserves the source session. Refresh consumes it. Neither can create a
// new session after another site has revoked the family.
var deriveSession = redis.NewScript(`
if redis.call('EXISTS', KEYS[3]) == 1 then return 0 end
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if not redis.call('SET', KEYS[2], ARGV[2], 'PX', ARGV[3], 'NX') then return 0 end
if ARGV[4] == 'rotate' then redis.call('DEL', KEYS[1]) end
return 1
`)

func (service *Service) Refresh(ctx context.Context, request *http.Request) (User, []string, error) {
	user, previous, err := service.readSession(ctx, request, "refresh")
	if err != nil {
		return User{}, nil, err
	}
	tokens, err := service.deriveSession(ctx, user, previous, "rotate")
	if err != nil {
		return User{}, nil, err
	}
	return user, tokens, nil
}

func (service *Service) deriveSession(ctx context.Context, user User, previous storedSession, action string) ([]string, error) {
	next, tokens, err := service.prepareSession(user, sessionAudience(ctx), previous.family)
	if err != nil {
		return nil, err
	}
	created, err := deriveSession.Run(ctx, service.redis, []string{previous.key, next.key, revokedPrefix + previous.family},
		previous.value, next.value, service.config.RefreshTTL.Milliseconds(), action).Int()
	if err != nil {
		return nil, sessionUnavailable(err)
	}
	if created != 1 {
		return nil, expiredSession()
	}
	return tokens, nil
}

func sessionUnavailable(err error) error {
	return apperror.Wrap(err, apperror.KindUnavailable, "session_unavailable", "session service is temporarily unavailable", "read session identity")
}

func (service *Service) Logout(ctx context.Context, request *http.Request) error {
	for _, kind := range []string{"refresh", "access"} {
		claims, err := service.sessionClaims(request, kind)
		if err != nil {
			continue
		}
		key := sessionPrefix + claims.SessionID
		raw, err := service.redis.Get(ctx, key).Bytes()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return sessionUnavailable(err)
		}
		var record sessionRecord
		if json.Unmarshal(raw, &record) != nil || record.UserID != claims.Subject {
			continue
		}
		record.normalize(claims.SessionID)
		if record.Audience != sessionAudience(ctx) {
			continue
		}
		_, err = service.redis.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, revokedPrefix+record.Family, "1", service.config.RefreshTTL)
			pipe.Del(ctx, key)
			return nil
		})
		if err != nil {
			return sessionUnavailable(err)
		}
	}
	return nil
}

const revokedPrefix = "heyblog:auth:revoked:"

func expiredSession() error {
	return newAuthError("session_expired", 401, "authentication is required")
}

// Existing Web sessions predate the audience and family fields.
func (r *sessionRecord) normalize(id string) {
	if r.Audience == "" {
		r.Audience = webAudience
	}
	if r.Family == "" {
		r.Family = id
	}
}

func (service *Service) startSession(ctx context.Context, record dbUser) (User, []string, error) {
	user, err := service.repo.sessionPrincipal(ctx, record.ID)
	if err != nil {
		return User{}, nil, sessionUnavailable(err)
	}
	if !user.Active || user.sessionVersion != record.SessionVersion || user.AuthVersion != record.AuthVersion {
		return User{}, nil, newAuthError("unauthenticated", 401, "account authentication changed")
	}
	tokens, err := service.issueSession(ctx, user)
	if err != nil {
		return User{}, nil, err
	}
	return user, tokens, nil
}

func (service *Service) issueSession(ctx context.Context, user User) ([]string, error) {
	session, tokens, err := service.prepareSession(user, sessionAudience(ctx), "")
	if err != nil {
		return nil, err
	}
	if err := service.redis.Set(ctx, session.key, session.value, service.config.RefreshTTL).Err(); err != nil {
		return nil, sessionUnavailable(err)
	}
	return tokens, nil
}

func (service *Service) prepareSession(user User, audience, family string) (storedSession, []string, error) {
	sessionID, err := randomToken(24)
	if err != nil {
		return storedSession{}, nil, err
	}
	now := time.Now()
	if family == "" {
		family = sessionID
	}
	record := sessionRecord{Audience: audience, Family: family, UserID: user.ID, AuthVersion: user.AuthVersion, SessionVersion: user.sessionVersion, ExpiresAt: now.Add(service.config.RefreshTTL).Unix()}
	encoded, err := json.Marshal(record)
	if err != nil {
		return storedSession{}, nil, err
	}
	access, err := signToken(tokenClaims{Subject: user.ID, SessionID: sessionID, AuthVersion: user.AuthVersion, TokenType: "access", IssuedAt: now.Unix(), ExpiresAt: now.Add(service.config.AccessTTL).Unix()}, service.config.AccessSecret)
	if err != nil {
		return storedSession{}, nil, err
	}
	refresh, err := signToken(tokenClaims{Subject: user.ID, SessionID: sessionID, AuthVersion: user.AuthVersion, TokenType: "refresh", IssuedAt: now.Unix(), ExpiresAt: now.Add(service.config.RefreshTTL).Unix()}, service.config.RefreshSecret)
	if err != nil {
		return storedSession{}, nil, err
	}
	return storedSession{sessionPrefix + sessionID, string(encoded), family}, []string{access, refresh}, nil
}

func (service *Service) toUser(ctx context.Context, record dbUser) (User, error) {
	id, err := parseUUID(record.ID)
	if err != nil {
		return User{}, err
	}
	permissions, err := userPermissions(ctx, service.repo.queries, id)
	if err != nil {
		return User{}, repositoryError("read user permissions", err)
	}
	identities, err := service.repo.queries.ListUserOAuthIdentities(ctx, id)
	if err != nil {
		return User{}, repositoryError("read OAuth identities", err)
	}
	providers := make([]OAuthProvider, 0, len(identities))
	for _, identity := range identities {
		providers = append(providers, OAuthProvider(identity.Provider))
	}
	return userDTO(record, permissions, providers), nil
}

func userDTO(record dbUser, permissions []Permission, providers []OAuthProvider) User {
	if providers == nil {
		providers = []OAuthProvider{}
	}
	return User{DeletionPending: record.DeletionRequestedAt != nil, AccessStatus: record.AccessStatus, ProfileConfirmationRequired: record.ProfileConfirmationStatus == "PENDING", UsernameChangesRemaining: 1 - record.UsernameChangesUsed, UpdatedAt: record.UpdatedAt.UTC().Format(time.RFC3339Nano), ID: record.ID, Email: record.Email, Username: record.Username, DisplayName: record.DisplayName,
		AvatarURL: record.AvatarURL, Role: Role(record.Role), Permissions: permissions, Active: isActive(record),
		EmailVerified: record.VerifiedAt != nil, HasPassword: record.PasswordHash != nil, OAuthProviders: providers,
		AuthVersion: record.AuthVersion, sessionVersion: record.SessionVersion, CreatedAt: record.CreatedAt.UTC().Format(time.RFC3339), LastLoginAt: formatTime(record.LastLoginAt)}
}

func formatTime(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.UTC().Format(time.RFC3339)
	return &formatted
}
