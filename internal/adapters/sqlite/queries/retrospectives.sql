-- name: InsertRetrospective :execrows
INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at)
SELECT sqlc.arg(id), sqlc.arg(team_id), sqlc.arg(title), sqlc.arg(phase), sqlc.arg(facilitator_member_id), sqlc.arg(created_at)
WHERE EXISTS (
    SELECT 1 FROM team_members
    WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(facilitator_member_id) AND archived_at IS NULL
);

-- name: InsertRetroColumn :exec
INSERT INTO retro_columns (id, retro_id, title, kind, position)
VALUES (sqlc.arg(id), sqlc.arg(retro_id), sqlc.arg(title), sqlc.arg(kind), sqlc.arg(position));

-- name: ListRetrospectives :many
SELECT id, team_id, title, phase, facilitator_member_id, created_at
FROM retrospectives WHERE team_id = sqlc.arg(team_id) ORDER BY created_at DESC, id;

-- name: GetRetrospective :one
SELECT id, team_id, title, phase, facilitator_member_id, created_at
FROM retrospectives WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id);

-- name: ListRetroColumns :many
SELECT id, retro_id, title, kind, position
FROM retro_columns WHERE retro_id = sqlc.arg(retro_id) ORDER BY position;

-- name: TeamOwnsRetrospective :one
SELECT EXISTS(SELECT 1 FROM retrospectives WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id));

-- name: ClaimRetrospectiveForReveal :execrows
UPDATE retrospectives SET phase = phase
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'collect';

-- name: SetGroupingPhase :execrows
UPDATE retrospectives SET phase = 'grouping'
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'collect';
