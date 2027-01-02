-- name: GetVotingRetro :one
SELECT phase, votes_per_column FROM retrospectives
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id);

-- name: StartVoting :execrows
UPDATE retrospectives
SET phase = 'voting', votes_per_column = sqlc.arg(budget), timer_phase = '', timer_theme_id = '', timer_end_at_ms = 0, timer_remaining_ms = 0
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'grouping';

-- name: ValidateVotingMember :one
SELECT EXISTS(SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND m.id = sqlc.arg(member_id) AND m.archived_at IS NULL);

-- name: ValidateVotingCard :one
SELECT CAST(c.column_id AS TEXT) FROM cards c
JOIN retrospectives r ON r.id = c.retro_id
JOIN retro_columns rc ON rc.retro_id = c.retro_id AND rc.id = c.column_id AND rc.kind = 'regular'
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND c.id = sqlc.arg(card_id)
  AND NOT EXISTS (SELECT 1 FROM theme_cards tc WHERE tc.retro_id = c.retro_id AND tc.card_id = c.id);

-- name: ValidateVotingTheme :one
SELECT CAST(t.column_id AS TEXT) FROM themes t
JOIN retrospectives r ON r.id = t.retro_id
JOIN retro_columns rc ON rc.retro_id = t.retro_id AND rc.id = t.column_id AND rc.kind = 'regular'
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting' AND t.id = sqlc.arg(theme_id);

-- name: ValidateVotingKudosRecipient :one
SELECT EXISTS(SELECT 1 FROM retrospectives r
JOIN team_members voter ON voter.team_id = r.team_id AND voter.id = sqlc.arg(member_id) AND voter.archived_at IS NULL
JOIN team_members recipient ON recipient.team_id = r.team_id AND recipient.id = sqlc.arg(recipient_id)
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND recipient.id <> voter.id
  AND EXISTS (SELECT 1 FROM kudos k WHERE k.retro_id = r.id AND k.recipient_member_id = recipient.id));

-- name: GetVotingBudget :one
SELECT CAST(votes_per_column AS INTEGER) FROM retrospectives
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'voting';

-- name: GetVoteTotal :one
SELECT CAST(count(*) AS INTEGER) FROM votes
WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND column_id = sqlc.arg(column_id);

-- name: InsertCardVote :exec
INSERT INTO votes (retro_id, voter_key, column_id, card_id, theme_id)
VALUES (sqlc.arg(retro_id), sqlc.arg(voter_key), sqlc.arg(column_id), sqlc.arg(card_id), NULL)
ON CONFLICT DO NOTHING;

-- name: InsertThemeVote :exec
INSERT INTO votes (retro_id, voter_key, column_id, card_id, theme_id)
VALUES (sqlc.arg(retro_id), sqlc.arg(voter_key), sqlc.arg(column_id), NULL, sqlc.arg(theme_id))
ON CONFLICT DO NOTHING;

-- name: DeleteCardVote :execrows
DELETE FROM votes WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND card_id = sqlc.arg(card_id);

-- name: DeleteThemeVote :execrows
DELETE FROM votes WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key) AND theme_id = sqlc.arg(theme_id);

-- name: ListOwnVotes :many
SELECT CAST(CASE WHEN card_id IS NOT NULL THEN 'card' ELSE 'theme' END AS TEXT) AS kind,
       CAST(COALESCE(card_id, theme_id) AS TEXT) AS entry_id, column_id
FROM votes WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key);

-- name: CountEligibleKudosRecipients :one
SELECT CAST(count(DISTINCT k.recipient_member_id) AS INTEGER)
FROM kudos k JOIN retrospectives r ON r.id = k.retro_id
WHERE r.team_id = sqlc.arg(team_id) AND r.id = sqlc.arg(retro_id) AND r.phase = 'voting'
  AND k.recipient_member_id <> sqlc.arg(member_id);

-- name: ListOwnKudosVotes :many
SELECT recipient_member_id FROM kudos_votes
WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key);

-- name: CountOwnKudosVotes :one
SELECT CAST(count(*) AS INTEGER) FROM kudos_votes
WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key);

-- name: InsertKudosVote :execrows
INSERT INTO kudos_votes (retro_id, voter_key, recipient_member_id)
VALUES (sqlc.arg(retro_id), sqlc.arg(voter_key), sqlc.arg(recipient_id))
ON CONFLICT DO NOTHING;

-- name: DeleteKudosVote :execrows
DELETE FROM kudos_votes WHERE retro_id = sqlc.arg(retro_id) AND voter_key = sqlc.arg(voter_key)
  AND recipient_member_id = sqlc.arg(recipient_id);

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
SELECT CAST(count(*) AS INTEGER)
FROM voting_done d
JOIN retrospectives r ON r.id = d.retro_id
JOIN team_members m ON m.team_id = r.team_id AND m.id = d.member_id
WHERE d.retro_id = sqlc.arg(retro_id) AND m.archived_at IS NULL;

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
UPDATE retrospectives
SET phase = 'discussion', timer_phase = '', timer_theme_id = '', timer_end_at_ms = 0, timer_remaining_ms = 0
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id) AND phase = 'voting';

-- name: StoreCardVoteCounts :exec
UPDATE cards SET vote_count = CAST(COALESCE((SELECT count(*) FROM votes v WHERE v.retro_id = cards.retro_id AND v.card_id = cards.id), 0) AS INTEGER)
WHERE cards.retro_id = sqlc.arg(retro_id);

-- name: StoreThemeVoteCounts :exec
UPDATE themes SET vote_count = CAST(COALESCE((SELECT count(*) FROM votes v WHERE v.retro_id = themes.retro_id AND v.theme_id = themes.id), 0) AS INTEGER)
WHERE themes.retro_id = sqlc.arg(retro_id);

-- name: StoreKudosVoteTotals :exec
INSERT INTO kudos_vote_totals (retro_id, recipient_member_id, vote_count)
SELECT kv.retro_id, kv.recipient_member_id, CAST(count(*) AS INTEGER)
FROM kudos_votes kv WHERE kv.retro_id = sqlc.arg(retro_id)
GROUP BY kv.retro_id, kv.recipient_member_id;

-- name: DeleteRetroVotes :exec
DELETE FROM votes WHERE retro_id = sqlc.arg(retro_id);

-- name: DeleteRetroKudosVotes :exec
DELETE FROM kudos_votes WHERE retro_id = sqlc.arg(retro_id);

-- name: DeleteVotingDone :exec
DELETE FROM voting_done WHERE retro_id = sqlc.arg(retro_id);

-- name: DeleteRetroMemberKeys :exec
DELETE FROM retro_member_keys WHERE retro_id = sqlc.arg(retro_id);
