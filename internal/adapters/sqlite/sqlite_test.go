package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigrateEnforcesRetroScopedReferencesAndVoteTargets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "nested", "kudoretro.db"))
	require.NoError(t, err, "open test database")
	t.Cleanup(func() {
		assert.NoError(t, db.Close(), "close test database")
	})

	require.NoError(t, Migrate(ctx, db), "migrate test database")

	for _, teamID := range []string{"team-a", "team-b"} {
		memberID := "member-" + teamID
		retroID := "retro-" + teamID
		regularColumnID := "regular-" + teamID
		kudosColumnID := "kudos-" + teamID
		_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, created_at) VALUES (?, ?, ?)`, teamID, teamID, "hash", "2026-01-01T00:00:00Z")
		require.NoError(t, err, "insert team")
		insertMemberFixture(ctx, t, db, memberID, teamID, memberID, memberID+"@example.com", 0, nil)
		_, err = db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`, retroID, teamID, retroID, "collect", memberID, "2026-01-01T00:00:00Z")
		require.NoError(t, err, "insert retrospective")
		for _, column := range []struct {
			id, kind string
			position int
		}{{regularColumnID, "regular", 0}, {kudosColumnID, "kudos", 1}, {"regular-other-" + teamID, "regular", 2}} {
			_, err = db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES (?, ?, ?, ?, ?)`, column.id, retroID, column.id, column.kind, column.position)
			require.NoError(t, err, "insert column")
		}
	}

	_, insertErr := db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES (?, ?, ?, ?, ?)`, "duplicate-position", "retro-team-a", "Duplicate", "regular", 1)
	require.Error(t, insertErr, "insert column at an occupied position")
	_, insertErr = db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, title_key, kind, position) VALUES ('missing-column-title', 'retro-team-a', NULL, NULL, 'regular', 10)`)
	require.Error(t, insertErr, "column must have either a title or a title key")
	_, insertErr = db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, title_key, kind, position) VALUES ('two-column-titles', 'retro-team-a', 'Custom', 'column.went_well', 'regular', 11)`)
	require.Error(t, insertErr, "column must not have both a title and a title key")

	_, insertErr = db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`, "invalid-phase-retro", "team-a", "invalid", "unknown", "member-team-a", "2026-01-01T00:00:00Z")
	require.Error(t, insertErr, "insert retrospective with an unsupported phase")
	_, insertErr = db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, "invalid-budget-retro", "team-a", "invalid", "collect", 3, "member-team-a", "2026-01-01T00:00:00Z")
	require.Error(t, insertErr, "collection and grouping retros must not have a voting budget")

	insertMemberFixture(ctx, t, db, "archived-member", "team-a", "Archived", "", 2, "2026-01-01T00:00:00Z")

	_, insertErr = db.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body, owner_tag) VALUES (?, ?, ?, ?, ?)`, "card-a", "retro-team-a", "regular-team-b", "text", "token")
	require.Error(t, insertErr, "insert card with a column from another retro")

	_, insertErr = db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id) VALUES (?, ?, ?)`, "retro-team-a", "anonymous-key", "regular-team-a")
	require.Error(t, insertErr, "insert vote without a target")

	_, err = db.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body, owner_tag) VALUES (?, ?, ?, ?, ?)`, "card-a", "retro-team-a", "regular-team-a", "text", "token")
	require.NoError(t, err, "insert card")
	_, err = db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id, card_id) VALUES (?, ?, ?, ?)`, "retro-team-a", "anonymous-key", "regular-team-a", "card-a")
	require.NoError(t, err, "insert vote")
	_, insertErr = db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id, card_id) VALUES (?, ?, ?, ?)`, "retro-team-a", "other-anonymous-key", "regular-other-team-a", "card-a")
	require.Error(t, insertErr, "a vote must reference the same column as its card")
	_, insertErr = db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id, card_id) VALUES (?, ?, ?, ?)`, "retro-team-a", "anonymous-key", "regular-team-a", "card-a")
	require.Error(t, insertErr, "duplicate vote for the same card")
	columns, err := db.QueryContext(ctx, `PRAGMA table_info(votes)`)
	require.NoError(t, err, "read votes columns")
	defer func() { assert.NoError(t, columns.Close()) }()
	voteColumns := make([]string, 0, 5)
	for columns.Next() {
		var cid, notNull, primaryKey int
		var name, dataType string
		var defaultValue sql.NullString
		require.NoError(t, columns.Scan(&cid, &name, &dataType, &notNull, &defaultValue, &primaryKey))
		voteColumns = append(voteColumns, name)
	}
	require.NoError(t, columns.Err(), "iterate votes columns")
	assert.Contains(t, voteColumns, "voter_key")
	assert.Contains(t, voteColumns, "column_id")
	assert.NotContains(t, voteColumns, "count")
	assert.NotContains(t, voteColumns, "member_id")

	var foreignKeys int
	require.NoError(t, db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys), "read foreign_keys pragma")
	assert.Equal(t, 1, foreignKeys)
	err = NewTeamRepository(db).CreateMember(ctx, &app.Member{
		ID: "duplicate-member", TeamID: "team-a", DisplayName: "Duplicate", Email: "member-team-a@example.com",
	})
	require.ErrorIs(t, err, app.ErrDuplicateEmail)

	var journalMode string
	require.NoError(t, db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode), "read journal_mode pragma")
	assert.Equal(t, "wal", journalMode)
}

func TestMigrateDoesNotCreateSequentialIDColumns(t *testing.T) {
	t.Parallel()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "kudoretro.db"))
	require.NoError(t, err, "open test database")
	t.Cleanup(func() {
		assert.NoError(t, db.Close(), "close test database")
	})
	require.NoError(t, Migrate(context.Background(), db), "migrate test database")

	for _, table := range []string{"teams", "team_members", "retrospectives", "retro_columns", "cards", "themes", "kudos", "action_items"} {
		var createSQL string
		require.NoError(t, db.QueryRowContext(context.Background(), `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&createSQL), "read schema for %s", table)
		upperSQL := strings.ToUpper(createSQL)
		assert.Contains(t, upperSQL, "ID TEXT PRIMARY KEY", "schema for %s should use a text primary key", table)
		assert.NotContains(t, upperSQL, "AUTOINCREMENT", "schema for %s should not use sequential IDs", table)
		assert.Contains(t, upperSQL, "WITHOUT ROWID", "schema for %s should not depend on rowid", table)
	}
	var votesSQL string
	require.NoError(t, db.QueryRowContext(context.Background(), `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'votes'`).Scan(&votesSQL))
	assert.NotContains(t, strings.ToLower(votesSQL), "voter_member_id")
	assert.NotContains(t, strings.ToLower(votesSQL), "created_at")
	assert.Contains(t, strings.ToLower(votesSQL), "voter_key")
	assert.NotContains(t, strings.ToLower(votesSQL), "member_id")
}

func TestMigrateRejectsDatabaseWithoutReleaseMarker(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "pre-release.db"))
	require.NoError(t, err, "open test database")
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db), "initialize database")
	_, err = db.ExecContext(ctx, `DROP TABLE schema_release`)
	require.NoError(t, err, "remove release marker to simulate a pre-release database")

	err = Migrate(ctx, db)
	require.ErrorIs(t, err, ErrPreReleaseDatabase)
	assert.Contains(t, err.Error(), "база создана тестовой сборкой до v0.1.0")
	assert.Contains(t, err.Error(), "данные не переносятся")
}
