package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVotingBudgetIsAtomicAndVotesAreErasedAfterDiscussionStarts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "voting.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "retro", "collect")
	var unstartedBudget sql.NullInt64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT votes_per_participant FROM retrospectives WHERE id='retro'").Scan(&unstartedBudget))
	assert.False(t, unstartedBudget.Valid)
	r := NewRetroRepository(db)
	require.NoError(t, r.CreateCard(ctx, "member", "quota-a", &domain.Card{ID: "card-a", RetroID: "retro", ColumnID: "regular", Body: "A", OwnerTag: "owner-a"}))
	require.NoError(t, r.CreateCard(ctx, "member", "quota-b", &domain.Card{ID: "card-b", RetroID: "retro", ColumnID: "regular", Body: "B", OwnerTag: "owner-b"}))
	_, err = db.ExecContext(ctx, "UPDATE retrospectives SET phase='grouping' WHERE id='retro'")
	require.NoError(t, err)
	require.NoError(t, r.StartVoting(ctx, "team", "retro", 1))

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, entry := range []app.VoteEntry{{Kind: app.VoteCard, ID: "card-a"}, {Kind: app.VoteCard, ID: "card-b"}} {
		wg.Add(1)
		go func(entry app.VoteEntry) {
			defer wg.Done()
			results <- r.ChangeVote(ctx, "team", "retro", "member", "opaque-voter-key", entry, true)
		}(entry)
	}
	wg.Wait()
	close(results)
	var succeeded, limited int
	for result := range results {
		if result == nil {
			succeeded++
			continue
		}
		if errors.Is(result, app.ErrVoteBudgetExceeded) {
			limited++
		}
	}
	assert.Equal(t, 1, succeeded)
	assert.Equal(t, 1, limited)
	status, err := r.VotingStatus(ctx, "team", "retro", "member", "opaque-voter-key", false)
	require.NoError(t, err)
	assert.Equal(t, 1, status.Used)
	assert.Equal(t, 1, status.Budget)

	require.NoError(t, r.FinishVoting(ctx, "team", "retro"))
	var voteRows int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM votes WHERE retro_id='retro'").Scan(&voteRows))
	assert.Zero(t, voteRows)
	board, err := r.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	require.Len(t, board.Cards, 2)
	assert.NotNil(t, board.Cards[0].VoteCount)
	assert.Equal(t, 1, *board.Cards[0].VoteCount+*board.Cards[1].VoteCount)
}

func TestVotingRejectsGroupedCardsKudosAndInvalidPhases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "voting-validation.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "retro", "voting")
	_, err = db.ExecContext(ctx, "INSERT INTO cards (id, retro_id, column_id, body, position) VALUES ('card', 'retro', 'regular', 'card', 0)")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO themes (id, retro_id, column_id, title, position) VALUES ('theme', 'retro', 'regular', '', 0)")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO theme_cards (retro_id, card_id, theme_id) VALUES ('retro', 'card', 'theme')")
	require.NoError(t, err)
	r := NewRetroRepository(db)
	require.ErrorIs(t, r.ChangeVote(ctx, "team", "retro", "member", "key", app.VoteEntry{Kind: app.VoteCard, ID: "card"}, true), app.ErrNotFound)
	require.ErrorIs(t, r.ChangeVote(ctx, "team", "retro", "member", "key", app.VoteEntry{Kind: app.VoteCard, ID: "kudos-entry"}, true), app.ErrNotFound)
	themeVote := app.VoteEntry{Kind: app.VoteTheme, ID: "theme"}
	require.NoError(t, r.ChangeVote(ctx, "team", "retro", "member", "key", themeVote, true))
	require.NoError(t, r.ChangeVote(ctx, "team", "retro", "member", "key", themeVote, true))
	status, err := r.VotingStatus(ctx, "team", "retro", "member", "key", false)
	require.NoError(t, err)
	assert.Equal(t, 2, status.OwnVotes[themeVote])
	require.NoError(t, r.ChangeVote(ctx, "team", "retro", "member", "key", themeVote, false))
	status, err = r.VotingStatus(ctx, "team", "retro", "member", "key", false)
	require.NoError(t, err)
	assert.Equal(t, 1, status.OwnVotes[themeVote])
	_, err = db.ExecContext(ctx, "UPDATE retrospectives SET phase='discussion' WHERE id='retro'")
	require.NoError(t, err)
	require.ErrorIs(t, r.ChangeVote(ctx, "team", "retro", "member", "key", app.VoteEntry{Kind: app.VoteTheme, ID: "theme"}, true), app.ErrNotFound)
}

func insertVotingFixture(t *testing.T, db *sql.DB, retroID, phase string) {
	t.Helper()
	ctx := context.Background()
	_, err := db.ExecContext(ctx, "INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES ('team', 'Team', 'hash', ?)", formatTime(time.Now()))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO team_members (id, team_id, display_name, email, position) VALUES ('member', 'team', 'Member', 'member@example.com', 0)")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO retrospectives (id, team_id, title, phase, votes_per_participant, facilitator_member_id, created_at) VALUES (?, 'team', 'Retro', ?, CASE WHEN ?='voting' THEN 3 ELSE NULL END, 'member', ?)", retroID, phase, phase, formatTime(time.Now()))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES ('regular', ?, 'Regular', 'regular', 0), ('kudos', ?, 'Kudos', 'kudos', 1)", retroID, retroID)
	require.NoError(t, err)
}
