-- name: CreateTeam :exec
INSERT INTO teams (id, name, admin_password_hash, created_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(admin_password_hash), sqlc.arg(created_at));

-- name: FindTeamByName :one
SELECT id, name, admin_password_hash, auth_mode, created_at FROM teams WHERE name = sqlc.arg(name);

-- name: FindTeamByID :one
SELECT id, name, admin_password_hash, auth_mode, created_at FROM teams WHERE id = sqlc.arg(id);

-- name: UpdateAdminPassword :execrows
UPDATE teams SET admin_password_hash = sqlc.arg(password_hash) WHERE id = sqlc.arg(team_id);
