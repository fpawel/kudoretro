package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/require"
)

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
