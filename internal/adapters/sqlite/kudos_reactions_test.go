package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKudosReactionsArePrivateIdempotentAndPhaseBound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "kudos-reactions.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "collect")
	insertMemberFixture(ctx, t, db, "recipient", "team", "Recipient", "recipient@example.com", 1, nil)
	_, err = db.ExecContext(ctx, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, position)
		VALUES ('kudos-a', 'team', 'retro', 'kudos', 'recipient', 'Thanks', 1),
		       ('kudos-b', 'team', 'retro', 'kudos', 'member', 'Another thanks', 2)`)
	require.NoError(t, err)
	repository := NewRetroRepository(db)
	change := func(memberID, kudosID domain.ID, kind app.KudosReactionKind, reactionKey string, add bool) (bool, domain.RetroPhase, error) {
		return repository.ChangeKudosReaction(ctx, "team", "retro", memberID, kudosID, kind, reactionKey, add)
	}

	_, _, err = change("member", "kudos-a", app.KudosReactionClap, "reaction-a", true)
	require.ErrorIs(t, err, app.ErrKudosReactionUnavailable, "collect must reject reactions")
	_, err = db.ExecContext(ctx, "UPDATE retrospectives SET phase='grouping' WHERE id='retro'")
	require.NoError(t, err)
	_, _, err = change("member", "kudos-a", app.KudosReactionClap, "reaction-a", true)
	require.ErrorIs(t, err, app.ErrKudosReactionUnavailable, "grouping must reject reactions")
	_, err = db.ExecContext(ctx, "UPDATE retrospectives SET phase='results', votes_per_column=3 WHERE id='retro'")
	require.NoError(t, err)
	_, _, err = change("member", "kudos-a", app.KudosReactionClap, "reaction-a", true)
	require.ErrorIs(t, err, app.ErrKudosReactionUnavailable, "results must reject reactions")
	_, err = db.ExecContext(ctx, "UPDATE retrospectives SET phase='voting' WHERE id='retro'")
	require.NoError(t, err)

	changed, phase, err := change("member", "kudos-a", app.KudosReactionClap, "reaction-a", true)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, domain.PhaseVoting, phase)
	changed, _, err = change("member", "kudos-a", app.KudosReactionClap, "reaction-a", true)
	require.NoError(t, err)
	assert.False(t, changed, "repeating a reaction is idempotent")
	changed, _, err = change("member", "kudos-a", app.KudosReactionHeart, "reaction-a", true)
	require.NoError(t, err)
	assert.True(t, changed, "a member may use a different reaction type on one message")
	_, _, err = change("recipient", "kudos-a", app.KudosReactionClap, "recipient-key", true)
	require.ErrorIs(t, err, app.ErrKudosReactionUnavailable, "a recipient cannot react to their own kudos")
	changed, _, err = change("member", "kudos-a", app.KudosReactionFire, "missing-key", false)
	require.NoError(t, err)
	assert.False(t, changed, "removing an absent reaction is idempotent")

	var votingTotals int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM kudos_reactions WHERE retro_id='retro'").Scan(&votingTotals))
	assert.Equal(t, 2, votingTotals)
	totals, err := repository.ListKudosReactionTotals(ctx, "team", "retro", []domain.ID{"kudos-a", "kudos-b"})
	require.NoError(t, err)
	assert.Empty(t, totals, "reaction totals are hidden during voting")
	own, err := repository.ListOwnKudosReactions(ctx, "team", "retro", []app.KudosReactionLookup{{KudosID: "kudos-a", ReactionKey: "reaction-a"}})
	require.NoError(t, err)
	assert.Len(t, own, 2)

	changed, _, err = change("member", "kudos-a", app.KudosReactionClap, "reaction-a", false)
	require.NoError(t, err)
	assert.True(t, changed)
	_, err = db.ExecContext(ctx, "UPDATE retrospectives SET phase='discussion' WHERE id='retro'")
	require.NoError(t, err)
	totals, err = repository.ListKudosReactionTotals(ctx, "team", "retro", []domain.ID{"kudos-a", "kudos-b"})
	require.NoError(t, err)
	assert.Equal(t, []app.KudosReactionTotal{{KudosID: "kudos-a", Kind: app.KudosReactionHeart, Count: 1}}, totals)

	var position int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT position FROM kudos WHERE id='kudos-a'").Scan(&position))
	assert.Equal(t, 1, position, "reactions must not reorder kudos")
	_, err = db.ExecContext(ctx, "DELETE FROM kudos WHERE retro_id='retro' AND id='kudos-a'")
	require.NoError(t, err)
	var remaining int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM kudos_reactions WHERE kudos_id='kudos-a'").Scan(&remaining))
	assert.Zero(t, remaining, "deleting a kudos message cascades its reactions")
}

func TestKudosReactionSchemaRejectsUnknownKinds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "kudos-reaction-check.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "voting")
	insertMemberFixture(ctx, t, db, "recipient", "team", "Recipient", "recipient@example.com", 1, nil)
	_, err = db.ExecContext(ctx, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, position)
		VALUES ('kudos-a', 'team', 'retro', 'kudos', 'recipient', 'Thanks', 1)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO kudos_reactions (retro_id, kudos_id, kind, reaction_key)
		VALUES ('retro', 'kudos-a', 'thumbs-down', 'opaque')`)
	assert.Error(t, err)
}
