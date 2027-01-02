package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetroTimerPersistsAndPhaseTransitionsClearIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "retro-timer.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "collect")
	repository := NewRetroRepository(db)

	const startAt = int64(2_000_000_000_000)
	require.NoError(t, repository.StartRetroTimer(ctx, "team", "retro", "member", domain.PhaseCollect, "", startAt+180_000))
	board, err := repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, domain.RetroTimer{Phase: domain.PhaseCollect, EndAtMillis: startAt + 180_000}, board.Retro.Timer)

	require.NoError(t, repository.PauseRetroTimer(ctx, "team", "retro", "member", startAt+20_000))
	board, err = repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, int64(160_000), board.Retro.Timer.RemainingMillis)
	assert.Zero(t, board.Retro.Timer.EndAtMillis)

	require.NoError(t, repository.AddMinuteToRetroTimer(ctx, "team", "retro", "member", startAt+25_000))
	board, err = repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, int64(220_000), board.Retro.Timer.RemainingMillis)

	require.NoError(t, repository.ResumeRetroTimer(ctx, "team", "retro", "member", startAt+25_000))
	board, err = repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, startAt+245_000, board.Retro.Timer.EndAtMillis)

	require.NoError(t, repository.AddMinuteToRetroTimer(ctx, "team", "retro", "member", startAt+30_000))
	board, err = repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, startAt+305_000, board.Retro.Timer.EndAtMillis)

	require.NoError(t, repository.StopRetroTimer(ctx, "team", "retro", "member"))
	board, err = repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, domain.RetroTimer{}, board.Retro.Timer)

	require.NoError(t, repository.StartRetroTimer(ctx, "team", "retro", "member", domain.PhaseCollect, "", startAt+180_000))
	require.NoError(t, repository.RevealCards(ctx, "team", "retro", func([]domain.ID) error { return nil }))
	board, err = repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, domain.PhaseGrouping, board.Retro.Phase)
	assert.Equal(t, domain.RetroTimer{}, board.Retro.Timer)

	require.NoError(t, repository.StartVoting(ctx, "team", "retro", 3))
	require.NoError(t, repository.FinishVoting(ctx, "team", "retro"))
	board, err = repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, domain.PhaseDiscussion, board.Retro.Phase)
	assert.Equal(t, domain.RetroTimer{}, board.Retro.Timer)

	_, err = db.ExecContext(ctx, `INSERT INTO themes (id, retro_id, column_id, title, position) VALUES ('theme', 'retro', 'regular', 'Theme', 0)`)
	require.NoError(t, err)
	require.NoError(t, repository.StartRetroTimer(ctx, "team", "retro", "member", domain.PhaseDiscussion, "theme", startAt+300_000))
	board, err = repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, "theme", string(board.Retro.Timer.ThemeID))
	require.NoError(t, repository.FinishDiscussion(ctx, "team", "retro"))
	board, err = repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	assert.Equal(t, domain.PhaseResults, board.Retro.Phase)
	assert.Equal(t, domain.RetroTimer{}, board.Retro.Timer)
}
