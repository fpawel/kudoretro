package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES (?, ?, ?, ?)`, teamID, teamID, "hash", "2026-01-01T00:00:00Z")
		require.NoError(t, err, "insert team")
		_, err = db.ExecContext(ctx, `INSERT INTO team_members (id, team_id, display_name, email, position) VALUES (?, ?, ?, ?, ?)`, memberID, teamID, memberID, memberID+"@example.com", 0)
		require.NoError(t, err, "insert member")
		_, err = db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`, retroID, teamID, retroID, "collect", memberID, "2026-01-01T00:00:00Z")
		require.NoError(t, err, "insert retrospective")
		for _, column := range []struct {
			id, kind string
			position int
		}{{regularColumnID, "regular", 0}, {kudosColumnID, "kudos", 1}} {
			_, err = db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES (?, ?, ?, ?, ?)`, column.id, retroID, column.id, column.kind, column.position)
			require.NoError(t, err, "insert column")
		}
	}

	_, insertErr := db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES (?, ?, ?, ?, ?)`, "duplicate-position", "retro-team-a", "Duplicate", "regular", 1)
	require.Error(t, insertErr, "insert column at an occupied position")

	_, insertErr = db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`, "invalid-phase-retro", "team-a", "invalid", "unknown", "member-team-a", "2026-01-01T00:00:00Z")
	require.Error(t, insertErr, "insert retrospective with an unsupported phase")

	_, err = db.ExecContext(ctx, `INSERT INTO team_members (id, team_id, display_name, position, email, archived_at) VALUES (?, ?, ?, ?, NULL, ?)`, "archived-member", "team-a", "Archived", 2, "2026-01-01T00:00:00Z")
	require.NoError(t, err, "insert archived member without a login token")

	_, insertErr = db.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body, owner_tag) VALUES (?, ?, ?, ?, ?)`, "card-a", "retro-team-a", "regular-team-b", "text", "token")
	require.Error(t, insertErr, "insert card with a column from another retro")

	_, insertErr = db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id) VALUES (?, ?, ?)`, "retro-team-a", "anonymous-key", "regular-team-a")
	require.Error(t, insertErr, "insert vote without a target")

	_, err = db.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body, owner_tag) VALUES (?, ?, ?, ?, ?)`, "card-a", "retro-team-a", "regular-team-a", "text", "token")
	require.NoError(t, err, "insert card")
	_, err = db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id, card_id) VALUES (?, ?, ?, ?)`, "retro-team-a", "anonymous-key", "regular-team-a", "card-a")
	require.NoError(t, err, "insert vote")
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

func TestMemberEmailChangesAndArchiveDeletePendingRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "profile.db"))
	require.NoError(t, err, "open profile database")
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db), "migrate profile database")
	if _, err := db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES ('team', 'Team', 'hash', ?)`, "2026-01-01T00:00:00Z"); err != nil {
		require.NoError(t, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO team_members (id, team_id, display_name, email, position) VALUES ('member', 'team', 'Member', 'member@example.com', 0)`); err != nil {
		require.NoError(t, err)
	}
	repository := NewTeamRepository(db)
	request := app.EmailChangeRequest{
		ID: "request", TeamID: "team", MemberID: "member", NewEmail: "new@example.com",
		TokenHash: "hash-one", ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now(),
	}
	require.NoError(t, repository.CreateEmailChangeRequest(ctx, &request), "create email change request")
	request.ID, request.TokenHash = "replacement", "hash-replacement"
	require.NoError(t, repository.CreateEmailChangeRequest(ctx, &request), "replace email change request")
	var tokenHash string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT token_hash FROM email_change_requests WHERE member_id = 'member'`).Scan(&tokenHash))
	assert.Equal(t, "hash-replacement", tokenHash)
	require.NoError(t, repository.UpdateMember(ctx, "team", "member", "Member", "updated@example.com"), "update member")
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM email_change_requests WHERE member_id = 'member'`).Scan(&count))
	assert.Zero(t, count)
	request.ID, request.TokenHash = "request-two", "hash-two"
	require.NoError(t, repository.CreateEmailChangeRequest(ctx, &request), "create pending email change")
	require.NoError(t, repository.ArchiveMember(ctx, "team", "member", time.Now()), "archive member")
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM email_change_requests WHERE member_id = 'member'`).Scan(&count))
	assert.Zero(t, count)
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
	var tokenHashType string
	require.NoError(t, db.QueryRowContext(context.Background(), `SELECT type FROM pragma_table_info('login_tokens') WHERE name = 'token_hash'`).Scan(&tokenHashType), "read login token key type")
	assert.Equal(t, "TEXT", tokenHashType)
}
