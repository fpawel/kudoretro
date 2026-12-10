-- name: CreateTeam :exec
INSERT INTO teams (id, name, created_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(created_at));

-- name: FindTeamByName :one
SELECT id, name, created_at FROM teams WHERE name = sqlc.arg(name);

-- name: FindTeamByID :one
SELECT id, name, created_at FROM teams WHERE id = sqlc.arg(id);
