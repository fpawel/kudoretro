-- name: CreateAccountIfMissing :exec
INSERT INTO accounts (id, email, key_salt, created_at)
VALUES (sqlc.arg(id), sqlc.arg(email), sqlc.arg(key_salt), sqlc.arg(created_at))
ON CONFLICT(email) DO NOTHING;

-- name: FindAccountByEmail :one
SELECT id, email, CAST(COALESCE(language, '') AS TEXT) AS language, key_salt, CAST(COALESCE(password_hash, '') AS TEXT) AS password_hash,
       CAST(COALESCE(email_confirmed_at, '') AS TEXT) AS email_confirmed_at,
       auth_version, created_at
FROM accounts WHERE email = sqlc.arg(email);

-- name: FindAccountByID :one
SELECT id, email, CAST(COALESCE(language, '') AS TEXT) AS language, key_salt, CAST(COALESCE(password_hash, '') AS TEXT) AS password_hash,
       CAST(COALESCE(email_confirmed_at, '') AS TEXT) AS email_confirmed_at,
       auth_version, created_at
FROM accounts WHERE id = sqlc.arg(id);

-- name: FindPasswordAccountByMembership :one
SELECT a.id AS account_id, a.email, CAST(COALESCE(a.language, '') AS TEXT) AS language, a.key_salt, CAST(COALESCE(a.password_hash, '') AS TEXT) AS password_hash,
       CAST(COALESCE(a.email_confirmed_at, '') AS TEXT) AS email_confirmed_at,
       a.auth_version
FROM team_members m
JOIN accounts a ON a.id = m.account_id
WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(member_id);

-- name: FindActiveAccountMembership :one
SELECT m.id, m.team_id, m.account_id, t.name AS team_name, t.language AS team_language, m.display_name,
       m.is_admin, a.email, CAST(COALESCE(a.email_confirmed_at, '') AS TEXT) AS email_confirmed_at,
       CAST(COALESCE(a.language, '') AS TEXT) AS account_language,
       a.auth_version, CAST(COALESCE(m.avatar_color, '') AS TEXT) AS avatar_color,
       m.position, CAST(COALESCE(m.archived_at, '') AS TEXT) AS archived_at,
       CAST(COALESCE(av.updated_at, '') AS TEXT) AS avatar_updated_at,
       m.job_title, m.about
FROM team_members m
JOIN accounts a ON a.id = m.account_id
JOIN teams t ON t.id = m.team_id
LEFT JOIN member_avatars av ON av.team_id = m.team_id AND av.member_id = m.id
WHERE m.account_id = sqlc.arg(account_id) AND m.team_id = sqlc.arg(team_id)
  AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL;

-- name: ListActiveAccountMemberships :many
SELECT m.id, m.team_id, m.account_id, t.name AS team_name, t.language AS team_language, m.display_name,
       m.is_admin, a.email, CAST(COALESCE(a.email_confirmed_at, '') AS TEXT) AS email_confirmed_at,
       CAST(COALESCE(a.language, '') AS TEXT) AS account_language,
       a.auth_version, CAST(COALESCE(m.avatar_color, '') AS TEXT) AS avatar_color,
       m.position, CAST(COALESCE(m.archived_at, '') AS TEXT) AS archived_at,
       CAST(COALESCE(av.updated_at, '') AS TEXT) AS avatar_updated_at,
       m.job_title, m.about
FROM team_members m
JOIN accounts a ON a.id = m.account_id
JOIN teams t ON t.id = m.team_id
LEFT JOIN member_avatars av ON av.team_id = m.team_id AND av.member_id = m.id
WHERE m.account_id = sqlc.arg(account_id) AND m.archived_at IS NULL
ORDER BY t.name, m.id;

-- name: SetDemoPasswordCredentials :exec
UPDATE accounts SET password_hash = sqlc.arg(password_hash),
    email_confirmed_at = sqlc.arg(confirmed_at), auth_version = auth_version + 1
WHERE password_hash IS NULL
  AND id IN (SELECT account_id FROM team_members WHERE team_id = sqlc.arg(team_id) AND archived_at IS NULL);

-- name: SetAccountLanguage :execrows
UPDATE accounts SET language = CAST(sqlc.arg(language) AS TEXT) WHERE id = sqlc.arg(account_id);

-- name: CreateCredentialCode :exec
INSERT INTO credential_codes (id, account_id, purpose, code_hash, expires_at, attempts, created_at)
VALUES (sqlc.arg(id), sqlc.arg(account_id), sqlc.arg(purpose), sqlc.arg(code_hash),
        sqlc.arg(expires_at), 0, sqlc.arg(created_at))
ON CONFLICT(account_id, purpose) DO UPDATE SET
    id = excluded.id, code_hash = excluded.code_hash,
    expires_at = excluded.expires_at, attempts = 0, created_at = excluded.created_at;

-- name: FindCredentialCode :one
SELECT id, account_id, purpose, code_hash, expires_at, attempts
FROM credential_codes WHERE id = sqlc.arg(id) AND purpose = sqlc.arg(purpose);

-- name: FindCredentialCodeByEmail :one
SELECT c.id, c.account_id, c.purpose, c.code_hash, c.expires_at, c.attempts
FROM credential_codes c JOIN accounts a ON a.id = c.account_id
WHERE a.email = sqlc.arg(email) AND c.purpose = sqlc.arg(purpose);

-- name: IncrementCredentialCodeAttempts :execrows
UPDATE credential_codes SET attempts = attempts + 1
WHERE id = sqlc.arg(id) AND purpose = sqlc.arg(purpose) AND attempts < 5;

-- name: DeleteCredentialCode :execrows
DELETE FROM credential_codes WHERE id = sqlc.arg(id) AND purpose = sqlc.arg(purpose)
  AND code_hash = sqlc.arg(code_hash) AND expires_at > sqlc.arg(now) AND attempts < 5;

-- name: ActivateAccountPassword :execrows
UPDATE accounts SET password_hash = sqlc.arg(password_hash),
    key_salt = sqlc.arg(key_salt), email_confirmed_at = sqlc.arg(confirmed_at), auth_version = auth_version + 1
WHERE id = sqlc.arg(account_id) AND password_hash IS NULL;

-- name: ResetAccountPassword :execrows
UPDATE accounts SET password_hash = sqlc.arg(password_hash), key_salt = sqlc.arg(key_salt), auth_version = auth_version + 1
WHERE id = sqlc.arg(account_id) AND email_confirmed_at IS NOT NULL;

-- name: DeleteAccountCredentialCodes :exec
DELETE FROM credential_codes WHERE account_id = sqlc.arg(account_id);

-- name: DeleteAccountCredentialCodesWithoutActiveMemberships :exec
DELETE FROM credential_codes AS cc WHERE cc.account_id = sqlc.arg(account_id)
  AND NOT EXISTS (SELECT 1 FROM team_members tm WHERE tm.account_id = sqlc.arg(account_id) AND tm.archived_at IS NULL);

-- name: DeleteCredentialCodesExpired :exec
DELETE FROM credential_codes WHERE expires_at <= sqlc.arg(now);

-- name: AccountEmailExists :one
SELECT EXISTS(SELECT 1 FROM accounts WHERE email = sqlc.arg(email));

-- name: CreateEmailChangeRequest :exec
INSERT INTO email_change_requests (account_id, old_email, new_email, token_hash, expires_at, created_at)
VALUES (sqlc.arg(account_id), sqlc.arg(old_email), sqlc.arg(new_email), sqlc.arg(token_hash), sqlc.arg(expires_at), sqlc.arg(created_at))
ON CONFLICT(account_id) DO UPDATE SET
    old_email = excluded.old_email,
    new_email = excluded.new_email,
    token_hash = excluded.token_hash,
    expires_at = excluded.expires_at,
    created_at = excluded.created_at;

-- name: FindEmailChangeRequestByToken :one
SELECT account_id, old_email, new_email, token_hash, expires_at
FROM email_change_requests WHERE token_hash = sqlc.arg(token_hash);

-- name: CompleteEmailChange :execrows
UPDATE accounts
SET email = sqlc.arg(new_email), auth_version = auth_version + 1
WHERE id = sqlc.arg(account_id) AND email = sqlc.arg(old_email)
  AND EXISTS (
      SELECT 1 FROM email_change_requests
      WHERE account_id = sqlc.arg(account_id) AND token_hash = sqlc.arg(token_hash)
        AND expires_at > sqlc.arg(now)
  );

-- name: DeleteEmailChangeRequest :execrows
DELETE FROM email_change_requests WHERE account_id = sqlc.arg(account_id) AND token_hash = sqlc.arg(token_hash);
