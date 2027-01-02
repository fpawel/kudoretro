-- name: ListActionItems :many
SELECT ai.id, ai.team_id, ai.retro_id, ai.body, ai.responsible_member_id, ai.completed,
       COALESCE(m.display_name, CAST('' AS TEXT)) AS responsible_name, ai.created_at
FROM action_items ai
LEFT JOIN team_members m ON m.team_id = ai.team_id AND m.id = ai.responsible_member_id
WHERE ai.team_id = sqlc.arg(team_id) AND ai.retro_id = sqlc.arg(retro_id)
ORDER BY ai.created_at, ai.id;

-- name: ListTeamActionItems :many
WITH numbered AS (
    SELECT ai.*, CAST(ROW_NUMBER() OVER (PARTITION BY ai.retro_id ORDER BY ai.created_at, ai.id) AS INTEGER) AS item_number
    FROM action_items ai
    WHERE ai.team_id = sqlc.arg(team_id)
)
SELECT ai.id, ai.team_id, ai.retro_id, ai.body, ai.responsible_member_id, ai.completed,
       COALESCE(m.display_name, CAST('' AS TEXT)) AS responsible_name,
       CAST(COALESCE(m.archived_at IS NOT NULL, 0) AS INTEGER) AS responsible_archived,
       ai.created_at, r.title AS retro_title, r.created_at AS retro_created_at, r.phase AS retro_phase,
       r.facilitator_member_id AS retro_facilitator_member_id, ai.item_number
FROM numbered ai
JOIN retrospectives r ON r.team_id = ai.team_id AND r.id = ai.retro_id
LEFT JOIN team_members m ON m.team_id = ai.team_id AND m.id = ai.responsible_member_id
WHERE (CAST(sqlc.arg(status) AS TEXT) = 'all' OR (CAST(sqlc.arg(status) AS TEXT) = 'open' AND ai.completed = 0) OR (CAST(sqlc.arg(status) AS TEXT) = 'done' AND ai.completed = 1))
  AND (CAST(sqlc.narg(exclude_retro_id) AS TEXT) IS NULL OR ai.retro_id <> CAST(sqlc.narg(exclude_retro_id) AS TEXT))
ORDER BY r.created_at DESC, r.id, ai.completed, ai.item_number;

-- name: ListMemberSummaryActionItems :many
SELECT ai.body, ai.completed, r.id AS retro_id, r.title AS retro_title, r.created_at AS retro_created_at
FROM action_items ai
JOIN retrospectives r ON r.team_id = ai.team_id AND r.id = ai.retro_id
WHERE ai.team_id = sqlc.arg(team_id) AND ai.responsible_member_id = sqlc.arg(member_id)
ORDER BY ai.completed, r.created_at DESC, r.id DESC, ai.created_at, ai.id;

-- name: GetTeamActionItem :one
WITH numbered AS (
    SELECT ai.*, CAST(ROW_NUMBER() OVER (PARTITION BY ai.retro_id ORDER BY ai.created_at, ai.id) AS INTEGER) AS item_number
    FROM action_items ai
    WHERE ai.team_id = sqlc.arg(team_id) AND ai.id = sqlc.arg(id)
)
SELECT ai.id, ai.team_id, ai.retro_id, ai.body, ai.responsible_member_id, ai.completed,
       COALESCE(m.display_name, CAST('' AS TEXT)) AS responsible_name,
       CAST(COALESCE(m.archived_at IS NOT NULL, 0) AS INTEGER) AS responsible_archived,
       ai.created_at, r.title AS retro_title, r.created_at AS retro_created_at, r.phase AS retro_phase,
       r.facilitator_member_id AS retro_facilitator_member_id, ai.item_number
FROM numbered ai
JOIN retrospectives r ON r.team_id = ai.team_id AND r.id = ai.retro_id
LEFT JOIN team_members m ON m.team_id = ai.team_id AND m.id = ai.responsible_member_id;

-- name: SetActionItemCompleted :execrows
UPDATE action_items
SET completed = CAST(sqlc.arg(completed) AS INTEGER)
WHERE action_items.team_id = sqlc.arg(team_id) AND action_items.id = sqlc.arg(id)
AND EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id = sqlc.arg(team_id) AND r.id = action_items.retro_id);

-- name: GetActionItemMutationState :one
SELECT r.phase,
       CAST((SELECT count(*) FROM action_items ai WHERE ai.team_id = r.team_id AND ai.retro_id = r.id) AS INTEGER) AS action_item_count,
       CAST(CAST(sqlc.narg(action_item_id) AS TEXT) IS NULL OR EXISTS (
           SELECT 1 FROM action_items ai
           WHERE ai.team_id = r.team_id AND ai.retro_id = r.id AND ai.id = CAST(sqlc.narg(action_item_id) AS TEXT)
       ) AS INTEGER) AS action_item_exists,
       CAST(CAST(sqlc.narg(responsible_member_id) AS TEXT) IS NULL OR EXISTS (
           SELECT 1 FROM team_members m
           WHERE m.team_id = r.team_id AND m.id = CAST(sqlc.narg(responsible_member_id) AS TEXT) AND m.archived_at IS NULL
       ) OR EXISTS (
           SELECT 1 FROM action_items ai
           WHERE ai.team_id = r.team_id AND ai.retro_id = r.id AND ai.id = CAST(sqlc.narg(action_item_id) AS TEXT)
             AND ai.responsible_member_id = CAST(sqlc.narg(responsible_member_id) AS TEXT)
       ) AS INTEGER) AS responsible_available
FROM retrospectives r
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id);

-- name: InsertActionItem :execrows
INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, created_at)
SELECT sqlc.arg(id), sqlc.arg(team_id), sqlc.arg(retro_id), sqlc.arg(body),
       sqlc.narg(responsible_member_id), CAST(sqlc.arg(created_at) AS TEXT)
WHERE EXISTS (
    SELECT 1 FROM retrospectives r
    WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'discussion'
)
AND (sqlc.narg(responsible_member_id) IS NULL OR EXISTS (
    SELECT 1 FROM team_members m
    WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.narg(responsible_member_id) AND m.archived_at IS NULL
))
AND (SELECT count(*) FROM action_items ai WHERE ai.team_id = sqlc.arg(team_id) AND ai.retro_id = sqlc.arg(retro_id)) < 30;

-- name: UpdateActionItem :execrows
UPDATE action_items
SET body = sqlc.arg(body), responsible_member_id = sqlc.narg(responsible_member_id)
WHERE action_items.team_id = sqlc.arg(team_id) AND action_items.retro_id = sqlc.arg(retro_id) AND action_items.id = sqlc.arg(id)
AND EXISTS (
    SELECT 1 FROM retrospectives r
    WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'discussion'
)
AND (sqlc.narg(responsible_member_id) IS NULL OR action_items.responsible_member_id = sqlc.narg(responsible_member_id) OR EXISTS (
    SELECT 1 FROM team_members m
    WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.narg(responsible_member_id) AND m.archived_at IS NULL
));

-- name: DeleteActionItem :execrows
DELETE FROM action_items
WHERE action_items.team_id = sqlc.arg(team_id) AND action_items.retro_id = sqlc.arg(retro_id) AND action_items.id = sqlc.arg(id)
AND EXISTS (
    SELECT 1 FROM retrospectives r
    WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'discussion'
);

-- name: TransitionDiscussionToResults :execrows
UPDATE retrospectives
SET phase = 'results', timer_phase = '', timer_theme_id = '', timer_end_at_ms = 0, timer_remaining_ms = 0
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'discussion';
