-- name: IsActiveMemberForEmailChange :one
SELECT EXISTS (
    SELECT 1 FROM team_members WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id)
      AND archived_at IS NULL AND email IS NOT NULL
);

-- name: IsEmailOccupiedByAnotherMember :one
SELECT EXISTS (
    SELECT 1 FROM team_members WHERE team_id = sqlc.arg(team_id) AND email = sqlc.arg(email)
      AND archived_at IS NULL AND id <> sqlc.arg(member_id)
);

-- name: DeleteExpiredEmailChangeRequests :exec
DELETE FROM email_change_requests WHERE expires_at <= sqlc.arg(now);

-- name: DeleteMemberEmailChangeRequests :exec
DELETE FROM email_change_requests WHERE team_id = sqlc.arg(team_id) AND member_id = sqlc.arg(member_id);

-- name: DeleteEmailChangeRequestsForMember :exec
DELETE FROM email_change_requests WHERE member_id = sqlc.arg(member_id);

-- name: CreateEmailChangeRequest :exec
INSERT INTO email_change_requests
    (id, team_id, member_id, new_email, token_hash, expires_at, created_at)
VALUES (sqlc.arg(id), sqlc.arg(team_id), sqlc.arg(member_id), sqlc.arg(new_email), sqlc.arg(token_hash),
        sqlc.arg(expires_at), sqlc.arg(created_at));

-- name: GetPendingEmailChangeByMember :one
SELECT requests.id, requests.team_id, requests.member_id, requests.new_email,
       requests.token_hash, requests.expires_at, requests.created_at
FROM email_change_requests AS requests
JOIN team_members AS members ON members.team_id = requests.team_id AND members.id = requests.member_id
WHERE requests.team_id = sqlc.arg(team_id) AND requests.member_id = sqlc.arg(member_id)
  AND requests.expires_at > sqlc.arg(now) AND members.archived_at IS NULL AND members.email IS NOT NULL;

-- name: GetPendingEmailChangeByToken :one
SELECT requests.id, requests.team_id, requests.member_id, requests.new_email,
       requests.token_hash, requests.expires_at, requests.created_at
FROM email_change_requests AS requests
JOIN team_members AS members ON members.team_id = requests.team_id AND members.id = requests.member_id
WHERE requests.token_hash = sqlc.arg(token_hash) AND requests.expires_at > sqlc.arg(now)
  AND members.archived_at IS NULL AND members.email IS NOT NULL;

-- name: GetEmailChangeForConfirmation :one
SELECT requests.team_id, requests.member_id, requests.new_email, requests.expires_at
FROM email_change_requests AS requests
JOIN team_members AS members ON members.team_id = requests.team_id AND members.id = requests.member_id
WHERE requests.token_hash = sqlc.arg(token_hash) AND requests.expires_at > sqlc.arg(now)
  AND members.archived_at IS NULL AND members.email IS NOT NULL;

-- name: IsConfirmedEmailOccupied :one
SELECT EXISTS (
    SELECT 1 FROM team_members WHERE team_id = sqlc.arg(team_id) AND id <> sqlc.arg(member_id)
      AND email = sqlc.arg(email) AND archived_at IS NULL
);

-- name: GetActiveMemberEmailForUpdate :one
SELECT email FROM team_members
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: SetMemberEmail :execrows
UPDATE team_members SET email = sqlc.arg(email)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: GetMemberAfterEmailConfirmation :one
SELECT id, team_id, display_name, email, CAST(COALESCE(avatar_color, '') AS TEXT) AS avatar_color, position
FROM team_members WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id);
