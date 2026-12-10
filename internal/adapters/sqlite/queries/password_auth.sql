-- name: FindPasswordAccount :one
SELECT m.id, m.team_id, t.name AS team_name, m.display_name, m.email,
       CAST(COALESCE(m.password_hash, '') AS TEXT) AS password_hash,
       m.auth_version, m.is_admin, CAST(COALESCE(m.email_confirmed_at, '') AS TEXT) AS email_confirmed_at
FROM team_members m JOIN teams t ON t.id = m.team_id
WHERE t.name = sqlc.arg(team_name) AND t.auth_mode = 'password' AND m.email = sqlc.arg(email) AND m.archived_at IS NULL;

-- name: FindPasswordAccountByID :one
SELECT m.id, m.team_id, t.name AS team_name, m.display_name, m.email,
       CAST(COALESCE(m.password_hash, '') AS TEXT) AS password_hash,
       m.auth_version, m.is_admin, CAST(COALESCE(m.email_confirmed_at, '') AS TEXT) AS email_confirmed_at
FROM team_members m JOIN teams t ON t.id = m.team_id
WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL;

-- name: CreatePasswordAuthTeam :exec
INSERT INTO teams (id, name, admin_password_hash, auth_mode, created_at)
VALUES (sqlc.arg(id), sqlc.arg(name), '!password-auth!', 'password', sqlc.arg(created_at));

-- name: CreatePasswordAuthAdmin :exec
INSERT INTO team_members (id, team_id, display_name, email, position, is_admin)
VALUES (sqlc.arg(id), sqlc.arg(team_id), sqlc.arg(display_name), sqlc.arg(email), 0, 1);

-- name: SetTeamAuthMode :execrows
UPDATE teams SET auth_mode = 'password' WHERE id = sqlc.arg(team_id);

-- name: SetPasswordAuthAdministrator :execrows
UPDATE team_members SET is_admin = CASE WHEN id = sqlc.arg(admin_member_id) THEN 1 ELSE 0 END,
    auth_version = auth_version + 1
WHERE team_id = sqlc.arg(team_id) AND archived_at IS NULL;

-- name: SetDemoPasswordCredentials :execrows
UPDATE team_members SET password_hash = sqlc.arg(password_hash),
    email_confirmed_at = sqlc.arg(confirmed_at), auth_version = auth_version + 1
WHERE team_id = sqlc.arg(team_id) AND archived_at IS NULL;

-- name: DeleteTeamLoginTokens :exec
DELETE FROM login_tokens WHERE member_id IN (SELECT id FROM team_members WHERE team_id = sqlc.arg(team_id));

-- name: CreateCredentialCode :exec
INSERT INTO credential_codes (id, team_id, member_id, purpose, code_hash, new_email, expires_at, attempts, created_at)
VALUES (sqlc.arg(id), sqlc.arg(team_id), sqlc.arg(member_id), sqlc.arg(purpose), sqlc.arg(code_hash),
        sqlc.narg(new_email), sqlc.arg(expires_at), 0, sqlc.arg(created_at))
ON CONFLICT(member_id, purpose) DO UPDATE SET
    id = excluded.id, code_hash = excluded.code_hash, new_email = excluded.new_email,
    expires_at = excluded.expires_at, attempts = 0, created_at = excluded.created_at;

-- name: FindCredentialCode :one
SELECT id, team_id, member_id, purpose, code_hash, CAST(COALESCE(new_email, '') AS TEXT) AS new_email,
       expires_at, attempts
FROM credential_codes
WHERE id = sqlc.arg(id) AND purpose = sqlc.arg(purpose);

-- name: IncrementCredentialCodeAttempts :execrows
UPDATE credential_codes SET attempts = attempts + 1
WHERE id = sqlc.arg(id) AND purpose = sqlc.arg(purpose) AND attempts < 5;

-- name: DeleteCredentialCode :execrows
DELETE FROM credential_codes WHERE id = sqlc.arg(id) AND purpose = sqlc.arg(purpose)
  AND code_hash = sqlc.arg(code_hash) AND expires_at > sqlc.arg(now) AND attempts < 5;

-- name: ActivateMemberPassword :execrows
UPDATE team_members SET password_hash = sqlc.arg(password_hash), email_confirmed_at = sqlc.arg(confirmed_at),
    auth_version = auth_version + 1
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL AND password_hash IS NULL;

-- name: ResetMemberPassword :execrows
UPDATE team_members SET password_hash = sqlc.arg(password_hash), auth_version = auth_version + 1
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL AND email_confirmed_at IS NOT NULL;

-- name: ConfirmMemberEmailTransfer :execrows
UPDATE team_members SET email = sqlc.arg(email), email_confirmed_at = sqlc.arg(confirmed_at),
    auth_version = auth_version + 1
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL AND email_confirmed_at IS NOT NULL;

-- name: DeleteMemberCredentialCodes :exec
DELETE FROM credential_codes WHERE member_id = sqlc.arg(member_id);

-- name: DeleteCredentialCodesExpired :exec
DELETE FROM credential_codes WHERE expires_at <= sqlc.arg(now);
