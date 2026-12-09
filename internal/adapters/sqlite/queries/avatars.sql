-- name: GetPreviousAvatarUpdate :one
SELECT CAST(COALESCE(a.updated_at, '') AS TEXT) AS updated_at FROM team_members m
LEFT JOIN member_avatars a ON a.team_id = m.team_id AND a.member_id = m.id
WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL;

-- name: UpsertMemberAvatar :exec
INSERT INTO member_avatars (team_id, member_id, image, updated_at)
VALUES (sqlc.arg(team_id), sqlc.arg(member_id), sqlc.arg(image), sqlc.arg(updated_at))
ON CONFLICT (team_id, member_id) DO UPDATE SET image = excluded.image, updated_at = excluded.updated_at;

-- name: FindMemberAvatar :one
SELECT image, updated_at FROM member_avatars
WHERE team_id = sqlc.arg(team_id) AND member_id = sqlc.arg(member_id);

-- name: DeleteMemberAvatar :exec
DELETE FROM member_avatars WHERE team_id = sqlc.arg(team_id) AND member_id = sqlc.arg(member_id);
