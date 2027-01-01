-- name: CreateUser :one
INSERT INTO identity.users (
    email,
    username,
    display_name,
    password_hash
) VALUES (
    sqlc.arg(email)::text,
    sqlc.arg(username)::text,
    sqlc.arg(display_name)::text,
    sqlc.narg(password_hash)::text
)
RETURNING id, email, username, display_name, password_hash, role, access_status,
          email_verified_at, auth_version, profile, settings, last_login_at,
          deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used;

-- name: GetSessionUser :one
SELECT sqlc.embed(u), COALESCE(v.version::text, '')::text AS session_version,
       ARRAY(SELECT p.permission_key FROM identity.user_management_permissions p WHERE p.user_id = u.id ORDER BY p.permission_key)::text[] AS permissions,
       ARRAY(SELECT o.provider FROM identity.oauth_identities o WHERE o.user_id = u.id ORDER BY o.provider)::text[] AS oauth_providers
FROM identity.users u LEFT JOIN identity.session_versions v ON v.user_id=u.id
WHERE u.id=sqlc.arg(id)::uuid;

-- name: GetPasswordLoginUser :one
SELECT sqlc.embed(u), COALESCE(v.version::text, '')::text AS session_version
FROM identity.users u LEFT JOIN identity.session_versions v ON v.user_id=u.id
WHERE u.email=sqlc.narg(email)::text OR u.username=sqlc.narg(username)::text;

-- name: GetSessionVersion :one
SELECT COALESCE((SELECT version::text FROM identity.session_versions WHERE user_id=sqlc.arg(user_id)::uuid), '')::text AS session_version;

-- name: GetUserByID :one
SELECT id, email, username, display_name, password_hash, role, access_status,
       email_verified_at, auth_version, profile, settings, last_login_at,
       deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used
  FROM identity.users
 WHERE id = $1;

-- name: GetUserByEmail :one
SELECT id, email, username, display_name, password_hash, role, access_status,
       email_verified_at, auth_version, profile, settings, last_login_at,
       deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used
  FROM identity.users
 WHERE email = sqlc.arg(email)::text;

-- name: GetUserByUsername :one
SELECT id, email, username, display_name, password_hash, role, access_status,
       email_verified_at, auth_version, profile, settings, last_login_at,
       deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used
  FROM identity.users
 WHERE username = $1;

-- name: UpdateUserProfile :one
UPDATE identity.users
   SET display_name = $2,
       profile = $3,
       settings = $4
 WHERE id = $1
   AND access_status = 'ACTIVE'
   AND deletion_requested_at IS NULL
   AND deleted_at IS NULL
RETURNING id, email, username, display_name, password_hash, role, access_status,
          email_verified_at, auth_version, profile, settings, last_login_at,
          deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used;

-- name: RecordUserLogin :one
UPDATE identity.users
   SET last_login_at = clock_timestamp()
 WHERE id = $1
   AND access_status = 'ACTIVE'
   AND deletion_requested_at IS NULL
   AND deleted_at IS NULL
RETURNING id, email, username, display_name, password_hash, role, access_status,
          email_verified_at, auth_version, profile, settings, last_login_at,
          deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used;

-- name: SuspendUser :one
UPDATE identity.users
   SET access_status = 'SUSPENDED'
 WHERE id = $1
   AND access_status = 'ACTIVE'
   AND deletion_requested_at IS NULL
   AND deleted_at IS NULL
RETURNING id, email, username, display_name, password_hash, role, access_status,
          email_verified_at, auth_version, profile, settings, last_login_at,
          deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used;

-- name: ActivateUser :one
UPDATE identity.users
   SET access_status = 'ACTIVE'
 WHERE id = $1
   AND access_status = 'SUSPENDED'
   AND deletion_requested_at IS NULL
   AND deleted_at IS NULL
RETURNING id, email, username, display_name, password_hash, role, access_status,
          email_verified_at, auth_version, profile, settings, last_login_at,
          deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used;

-- name: RequestUserDeletion :one
WITH request_time AS (
    SELECT clock_timestamp() AS requested_at
)
UPDATE identity.users
   SET access_status = 'SUSPENDED',
       deletion_requested_at = request_time.requested_at,
       deletion_scheduled_for = request_time.requested_at + interval '30 days'
  FROM request_time
 WHERE id = $1
   AND access_status = 'ACTIVE'
   AND deletion_requested_at IS NULL
   AND deleted_at IS NULL
RETURNING identity.users.id, identity.users.email, identity.users.username,
          identity.users.display_name, identity.users.password_hash, identity.users.role,
          identity.users.access_status, identity.users.email_verified_at,
          identity.users.auth_version, identity.users.profile, identity.users.settings,
          identity.users.last_login_at, identity.users.deletion_requested_at,
          identity.users.deletion_scheduled_for, identity.users.deleted_at,
          identity.users.created_at, identity.users.updated_at, identity.users.profile_confirmation_status, identity.users.username_changes_used;

-- name: CancelUserDeletion :one
UPDATE identity.users
   SET access_status = 'ACTIVE',
       deletion_requested_at = NULL,
       deletion_scheduled_for = NULL
 WHERE id = $1
   AND deletion_requested_at IS NOT NULL
   AND deletion_scheduled_for > clock_timestamp()
   AND deleted_at IS NULL
RETURNING id, email, username, display_name, password_hash, role, access_status,
          email_verified_at, auth_version, profile, settings, last_login_at,
          deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used;

-- name: CompleteUserDeletion :one
UPDATE identity.users
   SET deleted_at = clock_timestamp()
 WHERE id = $1
   AND deletion_requested_at IS NOT NULL
   AND deletion_scheduled_for <= clock_timestamp()
   AND deleted_at IS NULL
RETURNING id, email, username, display_name, password_hash, role, access_status,
          email_verified_at, auth_version, profile, settings, last_login_at,
          deletion_requested_at, deletion_scheduled_for, deleted_at, created_at, updated_at, profile_confirmation_status, username_changes_used;

-- name: UpsertOAuthIdentity :one
INSERT INTO identity.oauth_identities (
    user_id,
    provider,
    provider_user_id,
    provider_login,
    profile
) SELECT user_account.id, sqlc.arg(provider)::text, sqlc.arg(provider_user_id)::text,
         sqlc.narg(provider_login)::text, sqlc.arg(profile)::jsonb
    FROM identity.users AS user_account
   WHERE user_account.id = sqlc.arg(user_id)::uuid
     AND user_account.access_status = 'ACTIVE'
     AND user_account.deletion_requested_at IS NULL
     AND user_account.deleted_at IS NULL
ON CONFLICT (provider, provider_user_id) DO UPDATE
   SET provider_login = EXCLUDED.provider_login,
       profile = EXCLUDED.profile
 WHERE identity.oauth_identities.user_id = EXCLUDED.user_id
RETURNING id, user_id, provider, provider_user_id, provider_login, profile, created_at, updated_at;

-- name: GetOAuthIdentity :one
SELECT id, user_id, provider, provider_user_id, provider_login, profile, created_at, updated_at
  FROM identity.oauth_identities
 WHERE provider = $1 AND provider_user_id = $2;

-- name: ListUserOAuthIdentities :many
SELECT id, user_id, provider, provider_user_id, provider_login, profile, created_at, updated_at
  FROM identity.oauth_identities
 WHERE user_id = $1
 ORDER BY provider;

-- name: UnlinkOAuthIdentity :exec
WITH removed_identity AS (
    DELETE FROM identity.oauth_identities AS oauth_identity
     USING identity.users AS user_account
     WHERE oauth_identity.user_id = $1
       AND oauth_identity.provider = $2
       AND user_account.id = oauth_identity.user_id
       AND user_account.access_status = 'ACTIVE'
       AND user_account.deletion_requested_at IS NULL
       AND user_account.deleted_at IS NULL
     RETURNING oauth_identity.user_id
)
UPDATE identity.users
   SET auth_version = auth_version + 1
 WHERE id IN (SELECT user_id FROM removed_identity)
   AND deletion_requested_at IS NULL
   AND deleted_at IS NULL;

-- name: SetUserEmailVerified :exec
UPDATE identity.users
   SET email_verified_at = clock_timestamp()
 WHERE id = sqlc.arg(id)::uuid
   AND deleted_at IS NULL;

-- name: ClaimUnverifiedUserEmail :exec
UPDATE identity.users
   SET email_verified_at = clock_timestamp(),
       password_hash = NULL,
       auth_version = auth_version + 1
 WHERE id = sqlc.arg(id)::uuid
   AND email_verified_at IS NULL
   AND deleted_at IS NULL;

-- name: SetUserPassword :exec
UPDATE identity.users
   SET password_hash = sqlc.arg(password_hash)::text,
       settings = settings - 'email_change_unproven_password',
       auth_version = auth_version + 1
 WHERE id = sqlc.arg(id)::uuid
   AND access_status = 'ACTIVE'
   AND deleted_at IS NULL;

-- name: DeleteEmailVerificationCodes :exec
DELETE FROM identity.email_verification_codes
 WHERE user_id = sqlc.arg(user_id)::uuid;

-- name: CreateEmailVerificationCode :exec
INSERT INTO identity.email_verification_codes (user_id, email, code_hash, expires_at)
VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(email)::text, sqlc.arg(code_hash)::text, sqlc.arg(expires_at)::timestamptz);

-- name: GetLatestEmailVerificationCode :one
SELECT id, user_id, email, code_hash, attempt_count, expires_at, consumed_at, created_at
  FROM identity.email_verification_codes
 WHERE email = sqlc.arg(email)::text AND consumed_at IS NULL
 ORDER BY created_at DESC
 LIMIT 1;

-- name: IncrementEmailVerificationAttempts :exec
UPDATE identity.email_verification_codes
   SET attempt_count = attempt_count + 1
 WHERE id = sqlc.arg(id)::uuid;

-- name: ConsumeEmailVerificationCode :exec
UPDATE identity.email_verification_codes
   SET consumed_at = clock_timestamp()
 WHERE id = sqlc.arg(id)::uuid AND consumed_at IS NULL;

-- name: DeletePasswordResetTokens :exec
DELETE FROM identity.password_reset_tokens
 WHERE user_id = sqlc.arg(user_id)::uuid;

-- name: CreatePasswordResetToken :exec
INSERT INTO identity.password_reset_tokens (user_id, email, token_hash, expires_at)
VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(email)::text, sqlc.arg(token_hash)::text, sqlc.arg(expires_at)::timestamptz);

-- name: GetPasswordResetToken :one
SELECT id, user_id, email, token_hash, expires_at, consumed_at, created_at
  FROM identity.password_reset_tokens
 WHERE token_hash = sqlc.arg(token_hash)::text AND consumed_at IS NULL;

-- name: ConsumePasswordResetToken :exec
UPDATE identity.password_reset_tokens
   SET consumed_at = clock_timestamp()
 WHERE id = sqlc.arg(id)::uuid AND consumed_at IS NULL;

-- name: ListUserManagementPermissions :many
SELECT permission_key
  FROM identity.user_management_permissions
 WHERE user_id = sqlc.arg(user_id)::uuid
 ORDER BY permission_key;

-- name: SetUserRole :exec
UPDATE identity.users
   SET role = sqlc.arg(role)::text
 WHERE id = sqlc.arg(id)::uuid AND deleted_at IS NULL;

-- name: BumpUserAuthVersion :exec
UPDATE identity.users
   SET auth_version = auth_version + 1
 WHERE id = sqlc.arg(id)::uuid AND deleted_at IS NULL;

-- name: DeleteUserManagementPermissions :exec
DELETE FROM identity.user_management_permissions
 WHERE user_id = sqlc.arg(user_id)::uuid;

-- name: CreateUserManagementPermission :exec
INSERT INTO identity.user_management_permissions (user_id, permission_key, granted_by)
VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(permission_key)::text, sqlc.arg(granted_by)::uuid);

-- name: GetUserForUpdate :one
SELECT * FROM identity.users WHERE id = $1 FOR UPDATE;

-- name: CreateOAuthUser :one
INSERT INTO identity.users (email, username, display_name, profile_confirmation_status, email_verified_at)
VALUES ($1, $2, $3, 'PENDING', clock_timestamp()) RETURNING *;

-- name: SetAccountProfile :one
UPDATE identity.users SET username = $2, display_name = $3,
    profile_confirmation_status = $4, username_changes_used = $5
WHERE id = $1 RETURNING *;

-- name: SetManagedProfile :one
UPDATE identity.users SET display_name = $2, email = $3 WHERE id = $1 RETURNING *;

-- name: ListManagedUsersPage :many
SELECT sqlc.embed(u),
       ARRAY(SELECT p.permission_key FROM identity.user_management_permissions p WHERE p.user_id = u.id ORDER BY p.permission_key)::text[] AS permissions,
       ARRAY(SELECT o.provider FROM identity.oauth_identities o WHERE o.user_id = u.id ORDER BY o.provider)::text[] AS oauth_providers
FROM identity.users u
WHERE u.deleted_at IS NULL
  AND (sqlc.arg(search)::text = '' OR u.username ILIKE '%' || sqlc.arg(search)::text || '%' OR u.display_name ILIKE '%' || sqlc.arg(search)::text || '%')
  AND (sqlc.arg(exact_email)::text = '' OR u.email = sqlc.arg(exact_email)::text)
  AND (sqlc.arg(role)::text = '' OR u.role = sqlc.arg(role)::text)
  AND (sqlc.arg(status)::text = '' OR u.access_status = sqlc.arg(status)::text)
ORDER BY u.created_at DESC, u.id DESC
LIMIT sqlc.arg(page_size)::int OFFSET sqlc.arg(page_offset)::int;

-- name: CountManagedUsers :one
SELECT count(*) FROM identity.users u
WHERE u.deleted_at IS NULL
  AND (sqlc.arg(search)::text = '' OR u.username ILIKE '%' || sqlc.arg(search)::text || '%' OR u.display_name ILIKE '%' || sqlc.arg(search)::text || '%')
  AND (sqlc.arg(exact_email)::text = '' OR u.email = sqlc.arg(exact_email)::text)
  AND (sqlc.arg(role)::text = '' OR u.role = sqlc.arg(role)::text)
  AND (sqlc.arg(status)::text = '' OR u.access_status = sqlc.arg(status)::text);

-- name: LockEmailVerificationCode :one
SELECT * FROM identity.email_verification_codes WHERE id = $1 AND consumed_at IS NULL FOR UPDATE;

-- name: LockPasswordResetToken :one
SELECT * FROM identity.password_reset_tokens WHERE id = $1 AND consumed_at IS NULL FOR UPDATE;

-- name: LockOAuthMutation :exec
SELECT pg_advisory_xact_lock(78231002);

-- name: GetUserProviderIdentity :one
SELECT * FROM identity.oauth_identities WHERE user_id=$1 AND provider=$2;
