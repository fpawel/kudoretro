-- name: GetVotingRetro :one
SELECT phase, votes_per_participant FROM retrospectives
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id);

-- name: CountVotingItems :one
SELECT CAST(
    (SELECT count(*) FROM themes t0 WHERE t0.retro_id = sqlc.arg(retro_id)) +
    (SELECT count(*) FROM cards c
     JOIN retro_columns rc ON rc.retro_id = c.retro_id AND rc.id = c.column_id AND rc.kind = 'regular'
     WHERE c.retro_id = sqlc.arg(retro_id)
       AND NOT EXISTS (SELECT 1 FROM theme_cards tc WHERE tc.retro_id = c.retro_id AND tc.card_id = c.id))
    AS INTEGER
);

-- name: StartVoting :execrows
UPDATE retrospectives SET phase = 'voting', votes_per_participant = sqlc.arg(budget)
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'grouping';

-- name: ValidateVotingMember :one
SELECT EXISTS(SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL);

-- name: ValidateVotingCard :one
SELECT EXISTS(SELECT 1 FROM cards c
JOIN retrospectives r ON r.id = c.retro_id
JOIN retro_columns rc ON rc.retro_id = c.retro_id AND rc.id = c.column_id AND rc.kind = 'regular'
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND c.id = sqlc.arg(card_id)
  AND NOT EXISTS (SELECT 1 FROM theme_cards tc WHERE tc.retro_id = c.retro_id AND tc.card_id = c.id));

-- name: ValidateVotingTheme :one
SELECT EXISTS(SELECT 1 FROM themes t
JOIN retrospectives r ON r.id = t.retro_id
JOIN retro_columns rc ON rc.retro_id = t.retro_id AND rc.id = t.column_id AND rc.kind = 'regular'
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting' AND t.id = sqlc.arg(theme_id));

-- name: GetVotingBudget :one
SELECT CAST(votes_per_participant AS INTEGER) FROM retrospectives
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'voting';

-- name: GetVoteTotal :one
SELECT CAST(COALESCE(sum(count), 0) AS INTEGER) FROM votes
WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key);

-- name: GetCardVote :one
SELECT count FROM votes WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND card_id = sqlc.arg(card_id);

-- name: GetThemeVote :one
SELECT count FROM votes WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND theme_id = sqlc.arg(theme_id);

-- name: InsertCardVote :exec
INSERT INTO votes (retro_id, voter_key, card_id, theme_id, count) VALUES (sqlc.arg(retro_id), sqlc.arg(voter_key), sqlc.arg(card_id), NULL, 1);

-- name: InsertThemeVote :exec
INSERT INTO votes (retro_id, voter_key, card_id, theme_id, count) VALUES (sqlc.arg(retro_id), sqlc.arg(voter_key), NULL, sqlc.arg(theme_id), 1);

-- name: IncrementCardVote :execrows
UPDATE votes SET count = count + 1 WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND card_id = sqlc.arg(card_id);

-- name: IncrementThemeVote :execrows
UPDATE votes SET count = count + 1 WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND theme_id = sqlc.arg(theme_id);

-- name: DecrementCardVote :execrows
UPDATE votes SET count = count - 1 WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND card_id = sqlc.arg(card_id) AND count > 1;

-- name: DecrementThemeVote :execrows
UPDATE votes SET count = count - 1 WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND theme_id = sqlc.arg(theme_id) AND count > 1;

-- name: DeleteCardVote :execrows
DELETE FROM votes WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND card_id = sqlc.arg(card_id) AND count = 1;

-- name: DeleteThemeVote :execrows
DELETE FROM votes WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND theme_id = sqlc.arg(theme_id) AND count = 1;

-- name: ListOwnVotes :many
SELECT CAST(CASE WHEN card_id IS NOT NULL THEN 'card' ELSE 'theme' END AS TEXT) AS kind,
       CAST(COALESCE(card_id, theme_id) AS TEXT) AS entry_id, count
FROM votes WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key);

-- name: MarkVotingDone :exec
INSERT INTO voting_done (retro_id, member_id)
SELECT sqlc.arg(retro_id), sqlc.arg(member_id)
WHERE EXISTS (SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL)
ON CONFLICT DO NOTHING;

-- name: UnmarkVotingDone :execrows
DELETE FROM voting_done WHERE retro_id = sqlc.arg(retro_id) AND member_id = sqlc.arg(member_id)
AND EXISTS (SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL);

-- name: CountVotingDone :one
SELECT CAST(count(*) AS INTEGER) FROM voting_done WHERE retro_id = sqlc.arg(retro_id);

-- name: IsVotingDone :one
SELECT EXISTS(SELECT 1 FROM voting_done WHERE retro_id = sqlc.arg(retro_id) AND member_id = sqlc.arg(member_id));

-- name: ListVotingNotDone :many
SELECT m.id, m.display_name FROM team_members m
JOIN retrospectives r ON r.team_id = m.team_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND m.archived_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM voting_done d WHERE d.retro_id = r.id AND d.member_id = m.id)
ORDER BY m.position, m.id;

-- name: CountActiveVotingMembers :one
SELECT CAST(count(*) AS INTEGER) FROM team_members WHERE team_id = sqlc.arg(team_id) AND archived_at IS NULL;

-- name: FinishVoting :execrows
UPDATE retrospectives SET phase = 'discussion'
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'voting';

-- name: StoreCardVoteCounts :exec
UPDATE cards SET vote_count = CAST(COALESCE((SELECT sum(v.count) FROM votes v WHERE v.retro_id = cards.retro_id AND v.card_id = cards.id), 0) AS INTEGER)
WHERE cards.retro_id = sqlc.arg(retro_id);

-- name: StoreThemeVoteCounts :exec
UPDATE themes SET vote_count = CAST(COALESCE((SELECT sum(v.count) FROM votes v WHERE v.retro_id = themes.retro_id AND v.theme_id = themes.id), 0) AS INTEGER)
WHERE themes.retro_id = sqlc.arg(retro_id);

-- name: DeleteRetroVotes :exec
DELETE FROM votes WHERE retro_id = sqlc.arg(retro_id);

-- name: DeleteVotingDone :exec
DELETE FROM voting_done WHERE retro_id = sqlc.arg(retro_id);
