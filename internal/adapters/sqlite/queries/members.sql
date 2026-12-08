-- name: ListMembers :many
SELECT m.id, m.team_id, m.display_name, CAST(COALESCE(m.email, '') AS TEXT) AS email,
       CAST(COALESCE(m.avatar_color, '') AS TEXT) AS avatar_color, m.position, m.archived_at,
       CAST(COALESCE(a.updated_at, '') AS TEXT) AS avatar_updated_at
FROM team_members m LEFT JOIN member_avatars a ON a.team_id = m.team_id AND a.member_id = m.id
WHERE m.team_id = sqlc.arg(team_id) ORDER BY m.position, m.id;

-- name: MemberEmailExists :one
SELECT EXISTS (
    SELECT 1 FROM team_members WHERE team_id = sqlc.arg(team_id) AND email = sqlc.arg(email)
);

-- name: CreateMember :exec
INSERT INTO team_members (id, team_id, display_name, email, position)
SELECT CAST(sqlc.arg(id) AS TEXT), CAST(sqlc.arg(team_id) AS TEXT),
       CAST(sqlc.arg(display_name) AS TEXT), CAST(sqlc.arg(email) AS TEXT),
       CAST(COALESCE(MAX(position), -1) + 1 AS INTEGER)
FROM team_members WHERE team_id = sqlc.arg(team_id);

-- name: GetActiveMemberEmail :one
SELECT email FROM team_members
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: UpdateMember :execrows
UPDATE team_members SET display_name = sqlc.arg(display_name), email = sqlc.arg(email)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: UpdateMemberName :execrows
UPDATE team_members SET display_name = sqlc.arg(display_name)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: RestoreMember :execrows
UPDATE team_members SET display_name = sqlc.arg(display_name), email = sqlc.arg(email), archived_at = NULL
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NOT NULL;

-- name: ArchiveMember :execrows
UPDATE team_members SET email = NULL, archived_at = sqlc.arg(archived_at)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: FindActiveMember :one
SELECT m.id, m.team_id, m.display_name, m.email, CAST(COALESCE(m.avatar_color, '') AS TEXT) AS avatar_color,
       m.position, CAST(COALESCE(a.updated_at, '') AS TEXT) AS avatar_updated_at
FROM team_members m LEFT JOIN member_avatars a ON a.team_id = m.team_id AND a.member_id = m.id
WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL;

-- name: FindActiveMemberByEmail :one
SELECT m.id, m.team_id, m.display_name, m.email, CAST(COALESCE(m.avatar_color, '') AS TEXT) AS avatar_color,
       m.position, CAST(COALESCE(a.updated_at, '') AS TEXT) AS avatar_updated_at
FROM team_members m LEFT JOIN member_avatars a ON a.team_id = m.team_id AND a.member_id = m.id
WHERE m.team_id = sqlc.arg(team_id) AND m.email = sqlc.arg(email) AND m.archived_at IS NULL;
