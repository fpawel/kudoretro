-- name: InsertRetrospective :execrows
INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at)
SELECT sqlc.arg(id), sqlc.arg(team_id), sqlc.arg(title), sqlc.arg(phase), sqlc.arg(facilitator_member_id), sqlc.arg(created_at)
WHERE EXISTS (
    SELECT 1 FROM team_members
    WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(facilitator_member_id) AND archived_at IS NULL
);

-- name: HasUnfinishedRetrospective :one
SELECT EXISTS (SELECT 1 FROM retrospectives WHERE team_id = sqlc.arg(team_id) AND phase <> 'results');

-- name: GetVoteCountForRetro :one
SELECT (SELECT count(*) FROM votes WHERE votes.retro_id=sqlc.arg(vote_retro_id))
     + (SELECT count(*) FROM kudos_votes WHERE kudos_votes.retro_id=sqlc.arg(vote_retro_id));

-- name: CountActionItemsForRetro :one
SELECT count(*) FROM action_items WHERE retro_id=sqlc.arg(retro_id);

-- name: GuardRetrospectiveDeletion :execrows
UPDATE retrospectives SET phase=retrospectives.phase
WHERE retrospectives.team_id=sqlc.arg(team_id) AND retrospectives.id=sqlc.arg(retro_id) AND retrospectives.phase IN ('collect','grouping')
  AND NOT EXISTS (SELECT 1 FROM votes WHERE votes.retro_id=retrospectives.id)
  AND NOT EXISTS (SELECT 1 FROM kudos_votes WHERE kudos_votes.retro_id=retrospectives.id)
  AND NOT EXISTS (SELECT 1 FROM action_items WHERE action_items.retro_id=retrospectives.id);

-- name: DeleteRetroVotesForDeletion :exec
DELETE FROM votes WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroKudosVotesForDeletion :exec
DELETE FROM kudos_votes WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroKudosVoteTotalsForDeletion :exec
DELETE FROM kudos_vote_totals WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroVotingDoneForDeletion :exec
DELETE FROM voting_done WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroMemberKeysForDeletion :exec
DELETE FROM retro_member_keys WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroKudosReactionsForDeletion :exec
DELETE FROM kudos_reactions WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroKudosReactionTotalsForDeletion :exec
DELETE FROM kudos_reaction_totals WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroThemeCardsForDeletion :exec
DELETE FROM theme_cards WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroThemesForDeletion :exec
DELETE FROM themes WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroCardsForDeletion :exec
DELETE FROM cards WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroKudosForDeletion :exec
DELETE FROM kudos WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroEntryQuotaForDeletion :exec
DELETE FROM entry_quota WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroKudosPairsForDeletion :exec
DELETE FROM kudos_pair WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetroColumnsForDeletion :exec
DELETE FROM retro_columns WHERE retro_id=sqlc.arg(retro_id);
-- name: DeleteRetrospectiveRowForDeletion :execrows
DELETE FROM retrospectives WHERE team_id=sqlc.arg(team_id) AND id=sqlc.arg(retro_id);

-- name: InsertRetroColumn :exec
INSERT INTO retro_columns (id, retro_id, title, title_key, kind, position)
VALUES (sqlc.arg(id), sqlc.arg(retro_id), sqlc.narg(title), sqlc.narg(title_key), sqlc.arg(kind), sqlc.arg(position));

-- name: ListRetrospectives :many
SELECT r.id, r.team_id, r.title, r.phase, r.facilitator_member_id, r.created_at,
       CAST(COALESCE(card_counts.card_count, 0) AS INTEGER) AS card_count,
       CAST(COALESCE(kudos_counts.kudos_count, 0) AS INTEGER) AS kudos_count,
       CAST(COALESCE(vote_counts.vote_count, 0) AS INTEGER) AS vote_count,
       CAST(COALESCE(action_counts.action_item_count, 0) AS INTEGER) AS action_item_count,
       CAST(COALESCE(action_counts.completed_count, 0) AS INTEGER) AS completed_action_item_count,
       m.id AS member_id, m.team_id AS member_team_id, m.account_id, m.display_name,
       CAST(COALESCE(m.avatar_color, '') AS TEXT) AS avatar_color, m.position, m.archived_at, m.is_admin,
       CAST(COALESCE(avatars.updated_at, '') AS TEXT) AS avatar_updated_at
FROM retrospectives r
JOIN team_members m ON m.team_id = r.team_id AND m.id = r.facilitator_member_id
LEFT JOIN member_avatars avatars ON avatars.team_id = m.team_id AND avatars.member_id = m.id
LEFT JOIN (SELECT retro_id, count(*) AS card_count FROM cards GROUP BY retro_id) card_counts ON card_counts.retro_id = r.id
LEFT JOIN (SELECT retro_id, count(*) AS kudos_count FROM kudos GROUP BY retro_id) kudos_counts ON kudos_counts.retro_id = r.id
LEFT JOIN (
    SELECT retro_id, sum(vote_count) AS vote_count
    FROM (
        SELECT retro_id, count(*) AS vote_count FROM votes GROUP BY retro_id
        UNION ALL
        SELECT retro_id, count(*) AS vote_count FROM kudos_votes GROUP BY retro_id
    )
    GROUP BY retro_id
) vote_counts ON vote_counts.retro_id = r.id
LEFT JOIN (SELECT retro_id, count(*) AS action_item_count, sum(completed) AS completed_count FROM action_items GROUP BY retro_id) action_counts ON action_counts.retro_id = r.id
WHERE r.team_id = sqlc.arg(team_id) ORDER BY r.created_at DESC, r.id;

-- name: GetRetrospective :one
SELECT id, team_id, title, phase, facilitator_member_id, created_at
FROM retrospectives WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id);

-- name: GetRetroTimer :one
SELECT timer_phase, timer_theme_id, timer_end_at_ms, timer_remaining_ms
FROM retrospectives WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(retro_id);

-- name: StartRetroTimer :execrows
UPDATE retrospectives
SET timer_phase = sqlc.arg(timer_phase),
    timer_theme_id = sqlc.arg(theme_id),
    timer_end_at_ms = sqlc.arg(end_at_ms),
    timer_remaining_ms = 0
WHERE retrospectives.team_id = sqlc.arg(team_id) AND retrospectives.id = sqlc.arg(retro_id)
  AND retrospectives.facilitator_member_id = sqlc.arg(member_id)
  AND retrospectives.phase = sqlc.arg(timer_phase) AND retrospectives.phase IN ('collect', 'discussion')
  AND ((retrospectives.phase = 'collect' AND sqlc.arg(theme_id) = '') OR (retrospectives.phase = 'discussion' AND EXISTS (
      SELECT 1 FROM themes WHERE themes.retro_id = retrospectives.id AND themes.id = sqlc.arg(theme_id)
  )));

-- name: PauseRetroTimer :execrows
UPDATE retrospectives
SET timer_remaining_ms = MAX(0, timer_end_at_ms - sqlc.arg(now_ms)), timer_end_at_ms = 0
WHERE retrospectives.team_id = sqlc.arg(team_id) AND retrospectives.id = sqlc.arg(retro_id)
  AND retrospectives.facilitator_member_id = sqlc.arg(member_id)
  AND retrospectives.timer_phase = retrospectives.phase AND retrospectives.timer_phase IN ('collect', 'discussion') AND retrospectives.timer_end_at_ms > 0;

-- name: ResumeRetroTimer :execrows
UPDATE retrospectives
SET timer_end_at_ms = sqlc.arg(now_ms) + timer_remaining_ms, timer_remaining_ms = 0
WHERE retrospectives.team_id = sqlc.arg(team_id) AND retrospectives.id = sqlc.arg(retro_id)
  AND retrospectives.facilitator_member_id = sqlc.arg(member_id)
  AND retrospectives.timer_phase = retrospectives.phase AND retrospectives.timer_phase IN ('collect', 'discussion')
  AND retrospectives.timer_end_at_ms = 0 AND retrospectives.timer_remaining_ms > 0;

-- name: AddMinuteToRetroTimer :execrows
UPDATE retrospectives
SET timer_end_at_ms = CASE WHEN timer_end_at_ms > 0 THEN MAX(timer_end_at_ms, CAST(sqlc.arg(now_ms) AS INTEGER)) + 60000 ELSE 0 END,
    timer_remaining_ms = CASE WHEN timer_end_at_ms = 0 THEN timer_remaining_ms + 60000 ELSE 0 END
WHERE retrospectives.team_id = sqlc.arg(team_id) AND retrospectives.id = sqlc.arg(retro_id)
  AND retrospectives.facilitator_member_id = sqlc.arg(member_id)
  AND retrospectives.timer_phase = retrospectives.phase AND retrospectives.timer_phase IN ('collect', 'discussion');

-- name: StopRetroTimer :execrows
UPDATE retrospectives
SET timer_phase = '', timer_theme_id = '', timer_end_at_ms = 0, timer_remaining_ms = 0
WHERE retrospectives.team_id = sqlc.arg(team_id) AND retrospectives.id = sqlc.arg(retro_id)
  AND retrospectives.facilitator_member_id = sqlc.arg(member_id)
  AND retrospectives.timer_phase = retrospectives.phase AND retrospectives.timer_phase IN ('collect', 'discussion');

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
UPDATE retrospectives
SET phase = 'grouping', timer_phase = '', timer_theme_id = '', timer_end_at_ms = 0, timer_remaining_ms = 0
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
