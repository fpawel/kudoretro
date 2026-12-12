-- name: CountCardsByColumn :many
SELECT column_id, count(*) AS card_count
FROM cards WHERE retro_id = sqlc.arg(retro_id) GROUP BY column_id;

-- name: ListRevealedCards :many
SELECT id, retro_id, column_id, body, position, vote_count FROM cards
WHERE retro_id = sqlc.arg(retro_id) ORDER BY position, id;

-- name: CardCollectionAllowed :one
SELECT EXISTS(
    SELECT 1 FROM retrospectives r JOIN retro_columns c ON c.retro_id = r.id
    JOIN team_members m ON m.team_id = r.team_id
    WHERE r.id = sqlc.arg(retro_id) AND r.phase = 'collect' AND c.id = sqlc.arg(column_id)
      AND c.kind = 'regular' AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL
);

-- name: CountCardsByRetro :one
SELECT count(*) FROM cards WHERE retro_id = sqlc.arg(retro_id);

-- name: InsertCard :exec
INSERT INTO cards (id, retro_id, column_id, body, owner_tag)
VALUES (sqlc.arg(id), sqlc.arg(retro_id), sqlc.arg(column_id), sqlc.arg(body), sqlc.arg(owner_tag));

-- name: ListCardOwnerTags :many
SELECT c.id, CAST(COALESCE(c.owner_tag, '') AS TEXT) AS owner_tag
FROM cards c JOIN retrospectives r ON r.id = c.retro_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'collect'
ORDER BY c.id;

-- name: ListOwnedCards :many
SELECT c.id, c.retro_id, c.column_id, c.body, c.position
FROM cards c JOIN retrospectives r ON r.id = c.retro_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'collect'
  AND c.id IN (sqlc.slice('ids'))
ORDER BY c.id;

-- name: UpdateOwnedCard :execrows
UPDATE cards SET body = sqlc.arg(body)
WHERE cards.retro_id = sqlc.arg(retro_id) AND cards.id = sqlc.arg(card_id) AND cards.owner_tag = sqlc.arg(owner_tag)
  AND EXISTS (
    SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
    WHERE r.id = cards.retro_id AND r.phase = 'collect'
      AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL
  );

-- name: DeleteOwnedCard :one
DELETE FROM cards
WHERE cards.retro_id = sqlc.arg(retro_id) AND cards.id = sqlc.arg(card_id) AND cards.owner_tag = sqlc.arg(owner_tag)
  AND EXISTS (
    SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
    WHERE r.id = cards.retro_id AND r.phase = 'collect'
      AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL
  )
RETURNING column_id;

-- name: GetModeratedCardPhase :one
SELECT CAST(r.phase AS TEXT)
FROM cards c JOIN retrospectives r ON r.id = c.retro_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND c.id = sqlc.arg(card_id);

-- name: DeleteModeratedCardThemeAssociation :exec
DELETE FROM theme_cards
WHERE theme_cards.retro_id = sqlc.arg(retro_id) AND theme_cards.card_id = sqlc.arg(card_id)
  AND EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id = sqlc.arg(team_id)
    AND r.id = sqlc.arg(retro_id) AND r.phase IN ('grouping', 'voting', 'discussion', 'results'));

-- name: DeleteModeratedCardVotes :exec
DELETE FROM votes
WHERE votes.retro_id = sqlc.arg(retro_id) AND votes.card_id = sqlc.arg(card_id)
  AND EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id = sqlc.arg(team_id)
    AND r.id = sqlc.arg(retro_id) AND r.phase IN ('grouping', 'voting', 'discussion', 'results'));

-- name: DeleteVotesForEmptyModeratedThemes :exec
DELETE FROM votes
WHERE votes.retro_id = sqlc.arg(retro_id)
  AND votes.theme_id IN (
    SELECT t.id FROM themes t
    WHERE t.retro_id = sqlc.arg(retro_id)
      AND NOT EXISTS (SELECT 1 FROM theme_cards tc WHERE tc.retro_id = t.retro_id AND tc.theme_id = t.id)
  )
  AND EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id = sqlc.arg(team_id)
    AND r.id = sqlc.arg(retro_id) AND r.phase IN ('grouping', 'voting', 'discussion', 'results'));

-- name: DeleteEmptyModeratedThemes :exec
DELETE FROM themes
WHERE themes.retro_id = sqlc.arg(retro_id)
  AND NOT EXISTS (SELECT 1 FROM theme_cards tc WHERE tc.retro_id = themes.retro_id AND tc.theme_id = themes.id)
  AND EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id = sqlc.arg(team_id)
    AND r.id = sqlc.arg(retro_id) AND r.phase IN ('grouping', 'voting', 'discussion', 'results'));

-- name: DeleteModeratedCard :execrows
DELETE FROM cards
WHERE cards.retro_id = sqlc.arg(retro_id) AND cards.id = sqlc.arg(card_id)
  AND EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id = sqlc.arg(team_id)
    AND r.id = sqlc.arg(retro_id) AND r.phase IN ('grouping', 'voting', 'discussion', 'results'));

-- name: ListCardIDsForReveal :many
SELECT id FROM cards WHERE retro_id = sqlc.arg(retro_id) ORDER BY id;

-- name: SetRevealedCardPosition :exec
UPDATE cards SET position = sqlc.arg(position)
WHERE retro_id = sqlc.arg(retro_id) AND id = sqlc.arg(card_id);

-- name: ClearCardOwnerTags :exec
UPDATE cards SET owner_tag = NULL WHERE retro_id = sqlc.arg(retro_id);
