package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeleteModeratedCardCleansVotingStateAcrossRevealedPhases(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"grouping", "voting", "discussion", "results"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db, err := Open(ctx, filepath.Join(t.TempDir(), "moderation.db"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			require.NoError(t, Migrate(ctx, db))
			insertVotingFixture(t, db, phase)
			_, err = db.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body, position, vote_count)
				VALUES ('grouped', 'retro', 'regular', 'Remove me', 0, CASE WHEN ? IN ('discussion', 'results') THEN 1 ELSE NULL END),
				       ('other', 'retro', 'regular', 'Keep me', 1, 0)`, phase)
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, `INSERT INTO themes (id, retro_id, column_id, title, position, vote_count)
				VALUES ('theme', 'retro', 'regular', 'Only card', 0, CASE WHEN ? IN ('discussion', 'results') THEN 1 ELSE NULL END);
				INSERT INTO theme_cards (retro_id, card_id, theme_id) VALUES ('retro', 'grouped', 'theme')`, phase)
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id, card_id)
				VALUES ('retro', 'card-voter', 'regular', 'grouped')`)
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id, theme_id)
				VALUES ('retro', 'theme-voter', 'regular', 'theme')`)
			require.NoError(t, err)
			if phase == "voting" {
				status, statusErr := NewRetroRepository(db).VotingStatus(ctx, "team", "retro", "member", "card-voter", false)
				require.NoError(t, statusErr)
				assert.Equal(t, 1, status.UsedByColumn["regular"])
			}

			err = NewRetroRepository(db).DeleteModeratedEntry(ctx, "team", "retro", "grouped", app.ModeratedCard)
			require.NoError(t, err)
			assertSQLCount(t, db, "SELECT count(*) FROM cards WHERE id='grouped'", 0)
			assertSQLCount(t, db, "SELECT count(*) FROM themes WHERE id='theme'", 0)
			assertSQLCount(t, db, "SELECT count(*) FROM theme_cards WHERE card_id='grouped'", 0)
			assertSQLCount(t, db, "SELECT count(*) FROM votes WHERE card_id='grouped' OR theme_id='theme'", 0)
			assertSQLCount(t, db, "SELECT count(*) FROM cards WHERE id='other'", 1)
			if phase == "voting" {
				status, statusErr := NewRetroRepository(db).VotingStatus(ctx, "team", "retro", "member", "card-voter", false)
				require.NoError(t, statusErr)
				assert.Zero(t, status.UsedByColumn["regular"], "deleting an entry returns the voter's budget")
			}
		})
	}
}

func TestDeleteModeratedKudosRemovesMessageReactionsAndLastRecipientVotes(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"discussion", "results"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db, err := Open(ctx, filepath.Join(t.TempDir(), "moderated-kudos.db"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			require.NoError(t, Migrate(ctx, db))
			insertVotingFixture(t, db, phase)
			insertMemberFixture(ctx, t, db, "recipient", "team", "Recipient", "recipient@example.com", 1, nil)
			_, err = db.ExecContext(ctx, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, position)
				VALUES ('kudos-a', 'team', 'retro', 'kudos', 'recipient', 'Remove me', 0)`)
			require.NoError(t, err)
			if phase == "discussion" {
				_, err = db.ExecContext(ctx, `INSERT INTO kudos_reactions (retro_id, kudos_id, kind, reaction_key)
					VALUES ('retro', 'kudos-a', 'heart', 'opaque-key')`)
			} else {
				_, err = db.ExecContext(ctx, `INSERT INTO kudos_reaction_totals (retro_id, kudos_id, kind, reaction_count)
					VALUES ('retro', 'kudos-a', 'heart', 2)`)
			}
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, `INSERT INTO kudos_vote_totals (retro_id, recipient_member_id, vote_count) VALUES ('retro', 'recipient', 1)`)
			require.NoError(t, err)

			require.NoError(t, NewRetroRepository(db).DeleteModeratedEntry(ctx, "team", "retro", "kudos-a", app.ModeratedKudos))
			assertSQLCount(t, db, "SELECT count(*) FROM kudos WHERE id='kudos-a'", 0)
			assertSQLCount(t, db, "SELECT count(*) FROM kudos_reactions WHERE kudos_id='kudos-a'", 0)
			assertSQLCount(t, db, "SELECT count(*) FROM kudos_reaction_totals WHERE kudos_id='kudos-a'", 0)
			assertSQLCount(t, db, "SELECT count(*) FROM kudos_votes WHERE recipient_member_id='recipient'", 0)
			assertSQLCount(t, db, "SELECT count(*) FROM kudos_vote_totals WHERE recipient_member_id='recipient'", 0)
		})
	}
}

func TestDeleteModeratedKudosKeepsRecipientVotesWhenMessagesRemain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "moderated-kudos-remaining.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "results")
	insertMemberFixture(ctx, t, db, "recipient", "team", "Recipient", "recipient@example.com", 1, nil)
	_, err = db.ExecContext(ctx, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, position)
		VALUES ('kudos-a', 'team', 'retro', 'kudos', 'recipient', 'Remove me', 0),
		       ('kudos-b', 'team', 'retro', 'kudos', 'recipient', 'Keep me', 1);
		INSERT INTO kudos_vote_totals (retro_id, recipient_member_id, vote_count) VALUES ('retro', 'recipient', 1)`)
	require.NoError(t, err)
	require.NoError(t, NewRetroRepository(db).DeleteModeratedEntry(ctx, "team", "retro", "kudos-a", app.ModeratedKudos))
	assertSQLCount(t, db, "SELECT count(*) FROM kudos WHERE recipient_member_id='recipient'", 1)
	assertSQLCount(t, db, "SELECT count(*) FROM kudos_vote_totals WHERE recipient_member_id='recipient'", 1)
}

func TestDeleteModeratedEntryRejectsCollectAndMissingRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "moderated-unavailable.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "collect")
	_, err = db.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body) VALUES ('card', 'retro', 'regular', 'Keep me')`)
	require.NoError(t, err)
	repository := NewRetroRepository(db)
	require.ErrorIs(t, repository.DeleteModeratedEntry(ctx, "team", "retro", "card", app.ModeratedCard), app.ErrModeratedEntryUnavailable)
	require.ErrorIs(t, repository.DeleteModeratedEntry(ctx, "team", "retro", "missing", app.ModeratedCard), app.ErrModeratedEntryNotFound)
	require.ErrorIs(t, repository.DeleteModeratedEntry(ctx, "team", "retro", "missing", app.ModeratedKudos), app.ErrModeratedEntryNotFound)
	assertSQLCount(t, db, "SELECT count(*) FROM cards WHERE id='card'", 1)
}

func assertSQLCount(t *testing.T, db *sql.DB, query string, expected int) {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRowContext(context.Background(), query).Scan(&count))
	assert.Equal(t, expected, count, query)
}
