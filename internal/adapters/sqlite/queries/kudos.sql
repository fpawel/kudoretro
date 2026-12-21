-- name: ListRevealedKudos :many
SELECT k.id, k.retro_id, k.column_id, k.recipient_member_id, m.display_name,
       CAST(COALESCE(m.avatar_color, '') AS TEXT) AS recipient_color, k.message, k.position,
       CAST(COALESCE(v.vote_count, 0) AS INTEGER) AS vote_count
FROM kudos k JOIN team_members m ON m.team_id = sqlc.arg(team_id) AND m.id = k.recipient_member_id
LEFT JOIN kudos_vote_totals v ON v.retro_id = k.retro_id AND v.recipient_member_id = k.recipient_member_id
WHERE k.retro_id = sqlc.arg(retro_id) ORDER BY k.position, k.id;

-- name: ListMemberSummaryKudos :many
SELECT k.retro_id, r.title AS retro_title, r.created_at AS retro_created_at,
       k.message, CAST(COUNT(*) OVER (PARTITION BY k.retro_id) AS INTEGER) AS retro_kudos_count
FROM kudos k
JOIN retrospectives r ON r.team_id = k.team_id AND r.id = k.retro_id
WHERE k.team_id = sqlc.arg(team_id) AND k.recipient_member_id = sqlc.arg(member_id)
  AND r.phase <> 'collect'
ORDER BY r.created_at DESC, r.id DESC, k.position, k.id;

-- name: KudosCollectionAllowed :one
SELECT EXISTS(
    SELECT 1 FROM retrospectives r JOIN retro_columns c ON c.retro_id = r.id
    JOIN team_members sender ON sender.team_id = r.team_id AND sender.id = sqlc.arg(sender_id) AND sender.archived_at IS NULL
    JOIN team_members recipient ON recipient.team_id = r.team_id AND recipient.id = sqlc.arg(recipient_id) AND recipient.archived_at IS NULL
    WHERE r.id = sqlc.arg(retro_id) AND r.phase = 'collect' AND c.id = sqlc.arg(column_id)
      AND c.kind = 'kudos' AND sender.id <> recipient.id
);

-- name: CountKudosForRetro :one
SELECT count(*) FROM kudos WHERE retro_id = sqlc.arg(retro_id);

-- name: InsertKudos :exec
INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, owner_tag)
SELECT sqlc.arg(id), r.team_id, sqlc.arg(retro_id), sqlc.arg(column_id), sqlc.arg(recipient_id),
       sqlc.arg(message), sqlc.arg(owner_tag)
FROM retrospectives r WHERE r.id = sqlc.arg(retro_id);

-- name: ListKudosOwnerTags :many
SELECT k.id, CAST(COALESCE(k.owner_tag, '') AS TEXT) AS owner_tag
FROM kudos k JOIN retrospectives r ON r.id = k.retro_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'collect'
ORDER BY k.id;

-- name: ListOwnedKudos :many
SELECT k.id, k.retro_id, k.column_id, k.recipient_member_id, m.display_name,
       CAST(COALESCE(m.avatar_color, '') AS TEXT) AS recipient_color, k.message, k.position,
       CAST(0 AS INTEGER) AS vote_count
FROM kudos k JOIN retrospectives r ON r.id = k.retro_id
JOIN team_members m ON m.id = k.recipient_member_id AND m.team_id = r.team_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'collect'
  AND k.id IN (sqlc.slice('ids'))
ORDER BY k.id;

-- name: FindOwnedKudosForUpdate :one
SELECT k.recipient_member_id FROM kudos k JOIN retrospectives r ON r.id = k.retro_id
JOIN retro_columns c ON c.retro_id = r.id AND c.id = k.column_id AND c.kind = 'kudos'
JOIN team_members sender ON sender.team_id = r.team_id AND sender.id = sqlc.arg(member_id) AND sender.archived_at IS NULL
WHERE r.id = sqlc.arg(retro_id) AND r.phase = 'collect' AND k.id = sqlc.arg(kudos_id)
  AND k.owner_tag = sqlc.arg(owner_tag);

-- name: UpdateOwnedKudos :execrows
UPDATE kudos SET recipient_member_id = sqlc.arg(recipient_id), message = sqlc.arg(message)
WHERE kudos.retro_id = sqlc.arg(retro_id) AND kudos.id = sqlc.arg(kudos_id) AND kudos.owner_tag = sqlc.arg(owner_tag)
  AND recipient_member_id = sqlc.arg(old_recipient_id)
  AND EXISTS (
    SELECT 1 FROM retrospectives r
    JOIN retro_columns c ON c.retro_id = r.id AND c.id = kudos.column_id AND c.kind = 'kudos'
    JOIN team_members m ON m.team_id = r.team_id AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL
    JOIN team_members recipient ON recipient.team_id = r.team_id AND recipient.id = sqlc.arg(recipient_id)
      AND recipient.archived_at IS NULL
    WHERE r.id = kudos.retro_id AND r.phase = 'collect' AND m.id <> recipient.id
  );

-- name: DeleteOwnedKudos :one
DELETE FROM kudos
WHERE kudos.retro_id = sqlc.arg(retro_id) AND kudos.id = sqlc.arg(kudos_id) AND kudos.owner_tag = sqlc.arg(owner_tag)
  AND EXISTS (
    SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
    WHERE r.id = kudos.retro_id AND r.phase = 'collect'
      AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL
  )
RETURNING column_id, recipient_member_id;

-- name: GetModeratedKudos :one
SELECT CAST(r.phase AS TEXT) AS phase, k.recipient_member_id
FROM kudos k JOIN retrospectives r ON r.id = k.retro_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND k.id = sqlc.arg(kudos_id);

-- name: DeleteModeratedKudos :execrows
DELETE FROM kudos
WHERE kudos.team_id = sqlc.arg(team_id) AND kudos.retro_id = sqlc.arg(retro_id) AND kudos.id = sqlc.arg(kudos_id)
  AND EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id = kudos.team_id
    AND r.id = kudos.retro_id AND r.phase IN ('grouping', 'voting', 'discussion', 'results'));

-- name: DeleteVotesForRemovedKudosRecipient :exec
DELETE FROM kudos_votes
WHERE kudos_votes.retro_id = sqlc.arg(retro_id) AND kudos_votes.recipient_member_id = sqlc.arg(recipient_id)
  AND NOT EXISTS (SELECT 1 FROM kudos k WHERE k.retro_id = sqlc.arg(retro_id)
    AND k.recipient_member_id = sqlc.arg(recipient_id))
  AND EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id = sqlc.arg(team_id)
    AND r.id = sqlc.arg(retro_id) AND r.phase IN ('grouping', 'voting', 'discussion', 'results'));

-- name: DeleteVoteTotalsForRemovedKudosRecipient :exec
DELETE FROM kudos_vote_totals
WHERE kudos_vote_totals.retro_id = sqlc.arg(retro_id) AND kudos_vote_totals.recipient_member_id = sqlc.arg(recipient_id)
  AND NOT EXISTS (SELECT 1 FROM kudos k WHERE k.retro_id = sqlc.arg(retro_id)
    AND k.recipient_member_id = sqlc.arg(recipient_id))
  AND EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id = sqlc.arg(team_id)
    AND r.id = sqlc.arg(retro_id) AND r.phase IN ('grouping', 'voting', 'discussion', 'results'));

-- name: InsertKudosPair :execrows
INSERT INTO kudos_pair (retro_id, pair_key)
VALUES (sqlc.arg(retro_id), sqlc.arg(pair_key))
ON CONFLICT (retro_id, pair_key) DO NOTHING;

-- name: DeleteKudosPair :execrows
DELETE FROM kudos_pair WHERE retro_id = sqlc.arg(retro_id) AND pair_key = sqlc.arg(pair_key);

-- name: ListKudosIDsForReveal :many
SELECT id FROM kudos WHERE retro_id = sqlc.arg(retro_id) ORDER BY id;

-- name: SetRevealedKudosPosition :exec
UPDATE kudos SET position = sqlc.arg(position)
WHERE retro_id = sqlc.arg(retro_id) AND id = sqlc.arg(kudos_id);

-- name: ClearKudosOwnerTags :exec
UPDATE kudos SET owner_tag = NULL WHERE retro_id = sqlc.arg(retro_id);

-- name: ClearKudosPairs :exec
DELETE FROM kudos_pair WHERE retro_id = sqlc.arg(retro_id);

-- name: ValidateKudosReaction :one
SELECT CAST(r.phase AS TEXT)
FROM retrospectives r
JOIN team_members m ON m.team_id = r.team_id AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL
JOIN kudos k ON k.retro_id = r.id AND k.id = sqlc.arg(kudos_id)
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id)
  AND r.phase IN ('voting', 'discussion') AND k.recipient_member_id <> m.id
  AND (r.phase <> 'voting' OR NOT EXISTS (
    SELECT 1 FROM voting_done d WHERE d.retro_id = r.id AND d.member_id = m.id
  ));

-- name: InsertKudosReaction :execrows
INSERT INTO kudos_reactions (retro_id, kudos_id, kind, reaction_key)
SELECT r.id, k.id, CAST(sqlc.arg(kind) AS TEXT), sqlc.arg(reaction_key)
FROM retrospectives r
JOIN team_members m ON m.team_id = r.team_id AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL
JOIN kudos k ON k.retro_id = r.id AND k.id = sqlc.arg(kudos_id)
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id)
  AND r.phase IN ('voting', 'discussion') AND k.recipient_member_id <> m.id
  AND (r.phase <> 'voting' OR NOT EXISTS (
    SELECT 1 FROM voting_done d WHERE d.retro_id = r.id AND d.member_id = m.id
  ))
ON CONFLICT DO NOTHING;

-- name: DeleteKudosReaction :execrows
DELETE FROM kudos_reactions
WHERE kudos_reactions.retro_id = sqlc.arg(retro_id) AND kudos_reactions.kudos_id = sqlc.arg(kudos_id)
  AND kudos_reactions.kind = CAST(sqlc.arg(kind) AS TEXT)
  AND kudos_reactions.reaction_key = sqlc.arg(reaction_key)
  AND EXISTS (
    SELECT 1 FROM retrospectives r
    JOIN team_members m ON m.team_id = r.team_id AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL
    JOIN kudos k ON k.retro_id = r.id AND k.id = kudos_reactions.kudos_id
    WHERE r.team_id = sqlc.arg(team_id) AND r.id = kudos_reactions.retro_id
      AND r.phase IN ('voting', 'discussion') AND k.recipient_member_id <> m.id
      AND (r.phase <> 'voting' OR NOT EXISTS (
        SELECT 1 FROM voting_done d WHERE d.retro_id = r.id AND d.member_id = m.id
      ))
  );

-- name: ListOwnKudosReactions :many
SELECT kr.kudos_id, CAST(kr.kind AS TEXT) AS kind, kr.reaction_key
FROM kudos_reactions kr
JOIN retrospectives r ON r.id = kr.retro_id
WHERE r.team_id = sqlc.arg(team_id) AND kr.retro_id = sqlc.arg(retro_id)
  AND kr.kudos_id IN (sqlc.slice('kudos_ids'))
  AND kr.reaction_key IN (sqlc.slice('reaction_keys'))
ORDER BY kr.kudos_id, kr.kind, kr.reaction_key;

-- name: ListKudosReactionTotals :many
SELECT totals.kudos_id, totals.kind, totals.reaction_count
FROM (
    SELECT kr.kudos_id, CAST(kr.kind AS TEXT) AS kind, CAST(count(*) AS INTEGER) AS reaction_count
    FROM kudos_reactions kr
    JOIN retrospectives r ON r.id = kr.retro_id AND r.phase = 'discussion'
    WHERE r.team_id = sqlc.arg(team_id) AND kr.retro_id = sqlc.arg(retro_id)
    GROUP BY kr.kudos_id, kr.kind
    UNION ALL
    SELECT totals.kudos_id, CAST(totals.kind AS TEXT) AS kind, totals.reaction_count
    FROM kudos_reaction_totals totals
    JOIN retrospectives r ON r.id = totals.retro_id AND r.phase = 'results'
    WHERE r.team_id = sqlc.arg(team_id) AND totals.retro_id = sqlc.arg(retro_id)
) totals
WHERE totals.kudos_id IN (sqlc.slice('kudos_ids'))
ORDER BY totals.kudos_id, totals.kind;

-- name: SaveKudosReactionTotals :exec
INSERT INTO kudos_reaction_totals (retro_id, kudos_id, kind, reaction_count)
SELECT reactions.retro_id, reactions.kudos_id, CAST(reactions.kind AS TEXT), CAST(count(*) AS INTEGER)
FROM kudos_reactions reactions
JOIN retrospectives r ON r.id = reactions.retro_id AND r.team_id = sqlc.arg(team_id) AND r.phase = 'results'
WHERE reactions.retro_id = sqlc.arg(retro_id)
GROUP BY reactions.retro_id, reactions.kudos_id, reactions.kind;

-- name: DeleteKudosReactionsForResults :exec
DELETE FROM kudos_reactions
WHERE retro_id = sqlc.arg(retro_id);
