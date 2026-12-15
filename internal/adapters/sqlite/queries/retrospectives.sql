-- name: InsertRetrospective :execrows
INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at)
SELECT sqlc.arg(id), sqlc.arg(team_id), sqlc.arg(title), sqlc.arg(phase), sqlc.arg(facilitator_member_id), sqlc.arg(created_at)
WHERE EXISTS (
    SELECT 1 FROM team_members
    WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(facilitator_member_id) AND archived_at IS NULL
);

-- name: InsertRetroColumn :exec
INSERT INTO retro_columns (id, retro_id, title, title_key, kind, position)
VALUES (sqlc.arg(id), sqlc.arg(retro_id), sqlc.narg(title), sqlc.narg(title_key), sqlc.arg(kind), sqlc.arg(position));

-- name: ListRetrospectives :many
SELECT r.id, r.team_id, r.title, r.phase, r.facilitator_member_id, r.created_at,
       m.id AS member_id, m.team_id AS member_team_id, m.account_id, m.display_name,
       CAST(COALESCE(m.avatar_color, '') AS TEXT) AS avatar_color, m.position, m.archived_at, m.is_admin,
       CAST(COALESCE(avatars.updated_at, '') AS TEXT) AS avatar_updated_at
FROM retrospectives r
JOIN team_members m ON m.team_id = r.team_id AND m.id = r.facilitator_member_id
LEFT JOIN member_avatars avatars ON avatars.team_id = m.team_id AND avatars.member_id = m.id
WHERE r.team_id = sqlc.arg(team_id) ORDER BY r.created_at DESC, r.id;

-- name: GetRetrospective :one
SELECT id, team_id, title, phase, facilitator_member_id, created_at
FROM retrospectives WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id);

-- name: GetRetrospectiveFacilitator :one
SELECT facilitator_member_id FROM retrospectives
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id);

-- name: ReassignRetrospectiveFacilitator :execrows
UPDATE retrospectives SET facilitator_member_id = sqlc.arg(member_id)
WHERE retrospectives.team_id = sqlc.arg(team_id) AND retrospectives.id = sqlc.arg(retro_id) AND retrospectives.phase <> 'results'
  AND EXISTS (
    SELECT 1 FROM team_members m
    WHERE m.team_id = retrospectives.team_id AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL
  );

-- name: GetRetrospectivePhase :one
SELECT CAST(phase AS TEXT) FROM retrospectives
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id);

-- name: IsActiveTeamMember :one
SELECT EXISTS (
    SELECT 1 FROM team_members
    WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(member_id) AND archived_at IS NULL
);

-- name: ListRetroColumns :many
SELECT id, retro_id, title, title_key, kind, position
FROM retro_columns WHERE retro_id = sqlc.arg(retro_id) ORDER BY position;

-- name: TeamOwnsRetrospective :one
SELECT EXISTS(SELECT 1 FROM retrospectives WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id));

-- name: ClaimRetrospectiveForReveal :execrows
UPDATE retrospectives SET phase = phase
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'collect';

-- name: SetGroupingPhase :execrows
UPDATE retrospectives SET phase = 'grouping'
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'collect';
-- name: InsertRetroMemberKey :exec
INSERT INTO retro_member_keys (retro_id, member_id, key_check)
VALUES (sqlc.arg(retro_id), sqlc.arg(member_id), sqlc.arg(key_check))
ON CONFLICT (retro_id, member_id) DO NOTHING;

-- name: GetRetroMemberKeyCheck :one
SELECT key_check FROM retro_member_keys
WHERE retro_id = sqlc.arg(retro_id) AND member_id = sqlc.arg(member_id);

-- name: GetVotingMemberKeyCheck :one
SELECT k.key_check
FROM retro_member_keys k
JOIN retrospectives r ON r.id = k.retro_id
JOIN team_members m ON m.id = k.member_id AND m.team_id = r.team_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL;

-- name: VotingMemberKeyChanged :one
SELECT EXISTS(
    SELECT 1 FROM retro_member_keys k
    JOIN retrospectives r ON r.id = k.retro_id
    JOIN team_members m ON m.id = k.member_id AND m.team_id = r.team_id
    WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
      AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL AND k.key_check <> sqlc.arg(key_check)
);
