package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestOneUnfinishedRetroMigrationRejectsExistingConflicts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "legacy.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	provider, err := newMigrationProvider(db)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 1)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, created_at) VALUES ('team', 'Demo Team', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	insertMemberFixture(ctx, t, db, "member", "team", "Member", "member@example.test", 0, nil)
	for index := 1; index <= 2; index++ {
		_, err = db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at)
			VALUES (?, 'team', ?, 'collect', 'member', ?)`, fmt.Sprintf("retro-%d", index), fmt.Sprintf("Retro %d", index), fmt.Sprintf("2026-01-0%dT00:00:00Z", index))
		require.NoError(t, err)
	}

	err = Migrate(ctx, db)
	require.ErrorIs(t, err, ErrUnfinishedRetroConflict)
	require.ErrorContains(t, err, "Demo Team: 2 retrospectives")
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM retrospectives WHERE phase <> 'results'`).Scan(&count))
	require.Equal(t, 2, count, "the migration must leave both retrospectives untouched")
	var hasIndex bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type='index' AND name='retrospectives_one_unfinished_per_team')`).Scan(&hasIndex))
	require.False(t, hasIndex, "a failed migration must not create the index")
}

func TestRetroInsertMapsUniqueUnfinishedIndexToApplicationError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openTestDatabase(t, "one-unfinished-retro-insert.db")
	require.NoError(t, Migrate(ctx, db))
	_, err := db.ExecContext(ctx, `INSERT INTO teams (id, name, created_at) VALUES ('team', 'Demo Team', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	insertMemberFixture(ctx, t, db, "member", "team", "Member", "member@example.test", 0, nil)
	repository := NewRetroRepository(db)
	columns := []domain.RetroColumn{
		{ID: "well", TitleKey: "column.went_well", Kind: domain.ColumnRegular},
		{ID: "improve", TitleKey: "column.improve", Kind: domain.ColumnRegular},
		{ID: "kudos", TitleKey: "column.kudos", Kind: domain.ColumnKudos},
	}
	for index, title := range []string{"First", "Second"} {
		retro := domain.Retrospective{
			ID: domain.ID(fmt.Sprintf("retro-%d", index)), TeamID: "team", Title: title,
			Phase: domain.PhaseCollect, FacilitatorMemberID: "member", CreatedAt: time.Now().UTC(),
		}
		retroColumns := append([]domain.RetroColumn(nil), columns...)
		for columnIndex := range retroColumns {
			retroColumns[columnIndex].ID = domain.ID(fmt.Sprintf("%s-%d", retroColumns[columnIndex].ID, index))
			retroColumns[columnIndex].Position = columnIndex
		}
		err := repository.CreateRetrospective(ctx, &retro, retroColumns)
		if index == 0 {
			require.NoError(t, err)
			continue
		}
		require.ErrorIs(t, err, app.ErrUnfinishedRetro)
		require.NotContains(t, err.Error(), "constraint failed", "raw SQLite errors must not cross the repository boundary")
	}
}

func TestOneUnfinishedRetroMigrationAppliesOnCleanDatabase(t *testing.T) {
	t.Parallel()
	db := openTestDatabase(t, "one-unfinished-retro-clean.db")
	require.NoError(t, Migrate(context.Background(), db))
	var hasIndex bool
	require.NoError(t, db.QueryRowContext(context.Background(), `SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type='index' AND name='retrospectives_one_unfinished_per_team')`).Scan(&hasIndex))
	require.True(t, hasIndex)
}
