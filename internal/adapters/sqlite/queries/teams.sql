-- name: CreateTeam :exec
INSERT INTO teams (id, name, language, created_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(language), sqlc.arg(created_at));

-- name: FindTeamByName :one
SELECT id, name, language, created_at, confluence_mentions_enabled FROM teams WHERE name = sqlc.arg(name);

-- name: FindTeamByID :one
SELECT id, name, language, created_at, confluence_mentions_enabled FROM teams WHERE id = sqlc.arg(id);

-- name: UpdateTeamConfluenceMentions :execrows
UPDATE teams SET confluence_mentions_enabled = CAST(sqlc.arg(confluence_mentions_enabled) AS INTEGER)
WHERE id = sqlc.arg(team_id);

-- name: CreatePasswordAuthTeam :exec
INSERT INTO teams (id, name, language, created_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(language), sqlc.arg(created_at));

-- name: CreatePasswordAuthAdmin :exec
INSERT INTO team_members (id, team_id, account_id, display_name, position, is_admin)
VALUES (sqlc.arg(id), sqlc.arg(team_id), sqlc.arg(account_id), sqlc.arg(display_name), 0, 1);

-- name: SetPasswordAuthAdministrator :execrows
UPDATE team_members SET is_admin = 1
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(admin_member_id) AND archived_at IS NULL;
