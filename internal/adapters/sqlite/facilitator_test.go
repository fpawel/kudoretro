package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/stretchr/testify/require"
)

func TestReassignFacilitatorConditions(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name      string
		phase     string
		archived  bool
		otherTeam bool
		wantError error
	}{
		{name: "results retro", phase: "results", wantError: app.ErrRetroResults},
		{name: "archived member", phase: "grouping", archived: true, wantError: app.ErrFacilitatorUnavailable},
		{name: "member from another team", phase: "grouping", otherTeam: true, wantError: app.ErrFacilitatorUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db, err := Open(ctx, filepath.Join(t.TempDir(), "facilitator.db"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			require.NoError(t, Migrate(ctx, db))
			insertVotingFixture(t, db, test.phase)
			targetTeam := "team"
			if test.otherTeam {
				targetTeam = "other-team"
				_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, created_at) VALUES (?, 'Other team', '2026-01-01T00:00:00Z')`, targetTeam)
				require.NoError(t, err)
			}
			var archivedAt any
			if test.archived {
				archivedAt = "2026-01-01T00:00:00Z"
			}
			insertMemberFixture(ctx, t, db, "target", targetTeam, "Target", "target@example.test", 1, archivedAt)

			_, err = NewRetroRepository(db).ReassignFacilitator(ctx, "team", "retro", "target")
			require.ErrorIs(t, err, test.wantError)
			assertSQLCount(t, db, `SELECT count(*) FROM retrospectives WHERE id='retro' AND facilitator_member_id='member'`, 1)
		})
	}
}

func TestReassignFacilitatorUpdatesAndSameFacilitatorIsNoop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "facilitator-success.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "collect")
	insertMemberFixture(ctx, t, db, "target", "team", "Target", "target@example.test", 1, nil)
	repository := NewRetroRepository(db)

	previous, err := repository.ReassignFacilitator(ctx, "team", "retro", "member")
	require.NoError(t, err)
	require.Equal(t, "member", string(previous))
	assertSQLCount(t, db, `SELECT count(*) FROM retrospectives WHERE id='retro' AND facilitator_member_id='member'`, 1)

	previous, err = repository.ReassignFacilitator(ctx, "team", "retro", "target")
	require.NoError(t, err)
	require.Equal(t, "member", string(previous))
	assertSQLCount(t, db, `SELECT count(*) FROM retrospectives WHERE id='retro' AND facilitator_member_id='target'`, 1)
}

func TestReassignFacilitatorMissingRetro(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "facilitator-missing.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "grouping")
	_, err = NewRetroRepository(db).ReassignFacilitator(ctx, "team", "missing", "member")
	require.ErrorIs(t, err, app.ErrNotFound)
}

func TestReassignFacilitatorSameMemberInResultsIsNoop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "facilitator-results-noop.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "results")
	previous, err := NewRetroRepository(db).ReassignFacilitator(ctx, "team", "retro", "member")
	require.NoError(t, err)
	require.Equal(t, "member", string(previous))
}
