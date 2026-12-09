-- name: GetGroupingRetroPhase :one
SELECT phase FROM retrospectives
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id);

-- name: GetGroupingCards :many
SELECT c.id AS card_id, c.column_id,
       CAST(COALESCE(tc.theme_id, '') AS TEXT) AS theme_id,
       c.position
FROM cards c
JOIN retrospectives r ON r.id = c.retro_id
JOIN retro_columns rc ON rc.retro_id = c.retro_id AND rc.id = c.column_id
LEFT JOIN theme_cards tc ON tc.retro_id = c.retro_id AND tc.card_id = c.id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id)
  AND r.phase = 'grouping' AND rc.kind = 'regular'
  AND c.id IN (sqlc.slice('card_ids'))
ORDER BY c.id;

-- name: GetGroupingTheme :one
SELECT t.id, t.column_id, t.position
FROM themes t
JOIN retrospectives r ON r.id = t.retro_id
JOIN retro_columns c ON c.retro_id = t.retro_id AND c.id = t.column_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id)
  AND r.phase = 'grouping' AND c.kind = 'regular' AND t.id = sqlc.arg(theme_id);

-- name: ListThemes :many
SELECT id, retro_id, column_id, title, position, vote_count
FROM themes WHERE retro_id = sqlc.arg(retro_id)
ORDER BY position, id;

-- name: ListThemeCards :many
SELECT tc.theme_id, c.id, c.retro_id, c.column_id, c.body, c.position, c.vote_count
FROM theme_cards tc
JOIN cards c ON c.retro_id = tc.retro_id AND c.id = tc.card_id
WHERE tc.retro_id = sqlc.arg(retro_id)
ORDER BY tc.theme_id, c.position, c.id;

-- name: InsertTheme :exec
INSERT INTO themes (id, retro_id, column_id, title, position)
VALUES (sqlc.arg(id), sqlc.arg(retro_id), sqlc.arg(column_id), '', sqlc.arg(position));

-- name: InsertThemeCard :exec
INSERT INTO theme_cards (retro_id, card_id, theme_id)
VALUES (sqlc.arg(retro_id), sqlc.arg(card_id), sqlc.arg(theme_id));

-- name: DeleteThemeCard :execrows
DELETE FROM theme_cards
WHERE retro_id = sqlc.arg(retro_id) AND card_id = sqlc.arg(card_id);

-- name: MoveThemeCard :execrows
UPDATE theme_cards SET theme_id = sqlc.arg(theme_id)
WHERE retro_id = sqlc.arg(retro_id) AND card_id = sqlc.arg(card_id);

-- name: MoveThemeCards :execrows
UPDATE theme_cards SET theme_id = sqlc.arg(target_theme_id)
WHERE retro_id = sqlc.arg(retro_id) AND theme_id = sqlc.arg(source_theme_id);

-- name: ListThemeCardIDs :many
SELECT card_id FROM theme_cards
WHERE retro_id = sqlc.arg(retro_id) AND theme_id = sqlc.arg(theme_id)
ORDER BY card_id;

-- name: DeleteTheme :execrows
DELETE FROM themes WHERE retro_id = sqlc.arg(retro_id) AND id = sqlc.arg(theme_id);

-- name: UpdateThemePosition :exec
UPDATE themes
SET position = (
    SELECT MIN(c.position) FROM theme_cards tc
    JOIN cards c ON c.retro_id = tc.retro_id AND c.id = tc.card_id
    WHERE tc.retro_id = themes.retro_id AND tc.theme_id = themes.id
)
WHERE themes.retro_id = sqlc.arg(retro_id) AND themes.id = sqlc.arg(theme_id);

-- name: UpdateThemeTitle :execrows
UPDATE themes SET title = sqlc.arg(title)
WHERE retro_id = sqlc.arg(retro_id) AND id = sqlc.arg(theme_id);
