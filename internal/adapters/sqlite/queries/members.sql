-- name: ListMembers :many
SELECT m.id, m.team_id, m.account_id, m.display_name, accounts.email,
       CAST(COALESCE(accounts.email_confirmed_at, '') AS TEXT) AS email_confirmed_at,
       CAST(COALESCE(m.avatar_color, '') AS TEXT) AS avatar_color, m.position, m.archived_at, m.is_admin,
       CAST(COALESCE(avatars.updated_at, '') AS TEXT) AS avatar_updated_at,
       CASE WHEN m.archived_at IS NULL THEN m.job_title ELSE '' END AS job_title,
       CASE WHEN m.archived_at IS NULL THEN m.about ELSE '' END AS about,
       CASE WHEN m.archived_at IS NULL THEN m.confluence_user ELSE '' END AS confluence_user
FROM team_members m JOIN accounts ON accounts.id = m.account_id
LEFT JOIN member_avatars avatars ON avatars.team_id = m.team_id AND avatars.member_id = m.id
WHERE m.team_id = sqlc.arg(team_id) ORDER BY m.position, m.id;

-- name: MemberEmailExists :one
SELECT EXISTS (
    SELECT 1 FROM team_members m JOIN accounts a ON a.id = m.account_id
    WHERE m.team_id = sqlc.arg(team_id) AND a.email = sqlc.arg(email) AND m.archived_at IS NULL
);

-- name: CreateMember :exec
INSERT INTO team_members (id, team_id, account_id, display_name, position)
SELECT CAST(sqlc.arg(id) AS TEXT), CAST(sqlc.arg(team_id) AS TEXT), CAST(sqlc.arg(account_id) AS TEXT),
       CAST(sqlc.arg(display_name) AS TEXT),
       CAST(COALESCE(MAX(position), -1) + 1 AS INTEGER)
FROM team_members WHERE team_id = sqlc.arg(team_id);

-- name: UpdateMemberName :execrows
UPDATE team_members SET display_name = sqlc.arg(display_name)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: UpdateMemberJobTitle :execrows
UPDATE team_members SET job_title = sqlc.arg(job_title)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: UpdateMemberProfile :execrows
UPDATE team_members
SET display_name = sqlc.arg(display_name), job_title = sqlc.arg(job_title), confluence_user = sqlc.arg(confluence_user)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: UpdateMemberConfluenceUser :execrows
UPDATE team_members SET confluence_user = sqlc.arg(confluence_user)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: UpdateMemberAbout :execrows
UPDATE team_members SET about = sqlc.arg(about)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: GetMemberAccountID :one
SELECT account_id FROM team_members WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id);

-- name: ArchiveMember :execrows
UPDATE team_members SET archived_at = sqlc.arg(archived_at)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: FindActiveMember :one
SELECT m.id, m.team_id, m.account_id, m.display_name, a.email,
       CAST(COALESCE(a.email_confirmed_at, '') AS TEXT) AS email_confirmed_at,
       CAST(COALESCE(m.avatar_color, '') AS TEXT) AS avatar_color,
       m.position, m.is_admin, CAST(COALESCE(mv.updated_at, '') AS TEXT) AS avatar_updated_at,
       m.job_title, m.about, m.confluence_user
FROM team_members m JOIN accounts a ON a.id = m.account_id
LEFT JOIN member_avatars mv ON mv.team_id = m.team_id AND mv.member_id = m.id
WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL;

-- name: GetMemberAdminStatus :one
SELECT is_admin FROM team_members
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;

-- name: CountOtherActiveAdmins :one
SELECT COUNT(*) FROM team_members
WHERE team_id = sqlc.arg(team_id) AND id <> sqlc.arg(member_id)
  AND is_admin = 1 AND archived_at IS NULL;

-- name: SetMemberAdmin :execrows
UPDATE team_members SET is_admin = CAST(sqlc.arg(is_admin) AS INTEGER)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL;
