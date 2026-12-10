-- name: CreateLoginToken :exec
INSERT INTO login_tokens (token_hash, member_id, expires_at)
VALUES (sqlc.arg(token_hash), sqlc.arg(member_id), sqlc.arg(expires_at));

-- name: ConsumeLoginToken :execrows
UPDATE login_tokens SET used_at = sqlc.arg(used_at)
WHERE token_hash = sqlc.arg(token_hash) AND used_at IS NULL AND expires_at > sqlc.arg(now)
  AND EXISTS (
    SELECT 1 FROM team_members JOIN teams ON teams.id = team_members.team_id WHERE team_members.id = login_tokens.member_id
      AND team_members.archived_at IS NULL AND team_members.email IS NOT NULL
      AND teams.auth_mode = 'legacy'
  );

-- name: GetLoginTokenMember :one
SELECT team_members.id, team_members.team_id, team_members.display_name,
       team_members.email, CAST(COALESCE(team_members.avatar_color, '') AS TEXT) AS avatar_color,
       team_members.position
FROM team_members JOIN login_tokens ON login_tokens.member_id = team_members.id
WHERE login_tokens.token_hash = sqlc.arg(token_hash);

-- name: DeleteUnusedLoginTokens :exec
DELETE FROM login_tokens WHERE member_id = sqlc.arg(member_id) AND used_at IS NULL;

-- name: ExpireLoginTokens :exec
UPDATE login_tokens SET used_at = sqlc.arg(used_at)
WHERE member_id = sqlc.arg(member_id) AND used_at IS NULL;
