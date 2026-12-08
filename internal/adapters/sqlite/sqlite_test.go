package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigrateEnforcesRetroScopedReferencesAndVoteTargets(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "nested", "kudoretro.db"))
	if err != nil {
		require.FailNowf(t, "Open() error = %v", "", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			assert.Failf(t, "Close() error = %v", "", err)
		}
	})

	if err := Migrate(ctx, db); err != nil {
		require.FailNowf(t, "Migrate() error = %v", "", err)
	}

	for _, teamID := range []string{"team-a", "team-b"} {
		memberID := "member-" + teamID
		retroID := "retro-" + teamID
		regularColumnID := "regular-" + teamID
		kudosColumnID := "kudos-" + teamID
		if _, err := db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES (?, ?, ?, ?)`, teamID, teamID, "hash", "2026-01-01T00:00:00Z"); err != nil {
			require.FailNowf(t, "insert team: %v", "", err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO team_members (id, team_id, display_name, email, position) VALUES (?, ?, ?, ?, ?)`, memberID, teamID, memberID, memberID+"@example.com", 0); err != nil {
			require.FailNowf(t, "insert member: %v", "", err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`, retroID, teamID, retroID, "collect", memberID, "2026-01-01T00:00:00Z"); err != nil {
			require.FailNowf(t, "insert retrospective: %v", "", err)
		}
		for _, column := range []struct {
			id, kind string
			position int
		}{{regularColumnID, "regular", 0}, {kudosColumnID, "kudos", 1}} {
			if _, err := db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES (?, ?, ?, ?, ?)`, column.id, retroID, column.id, column.kind, column.position); err != nil {
				require.FailNowf(t, "insert column: %v", "", err)
			}
		}
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES (?, ?, ?, ?, ?)`, "duplicate-position", "retro-team-a", "Duplicate", "regular", 1); err == nil {
		require.FailNow(t, "insert column at an occupied position succeeded")
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`, "invalid-phase-retro", "team-a", "invalid", "unknown", "member-team-a", "2026-01-01T00:00:00Z"); err == nil {
		require.FailNow(t, "insert retrospective with an unsupported phase succeeded")
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO team_members (id, team_id, display_name, position, email, archived_at) VALUES (?, ?, ?, ?, NULL, ?)`, "archived-member", "team-a", "Archived", 2, "2026-01-01T00:00:00Z"); err != nil {
		require.FailNowf(t, "insert archived member without a login token: %v", "", err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body, owner_tag) VALUES (?, ?, ?, ?, ?)`, "card-a", "retro-team-a", "regular-team-b", "text", "token"); err == nil {
		require.FailNow(t, "insert card with a column from another retro succeeded")
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO votes (id, team_id, retro_id, voter_member_id) VALUES (?, ?, ?, ?)`, "vote-empty", "team-a", "retro-team-a", "member-team-a"); err == nil {
		require.FailNow(t, "insert vote without a target succeeded")
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body, owner_tag) VALUES (?, ?, ?, ?, ?)`, "card-a", "retro-team-a", "regular-team-a", "text", "token"); err != nil {
		require.FailNowf(t, "insert card: %v", "", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO votes (id, team_id, retro_id, voter_member_id, card_id) VALUES (?, ?, ?, ?, ?)`, "vote-a", "team-a", "retro-team-a", "member-team-a", "card-a"); err != nil {
		require.FailNowf(t, "insert vote: %v", "", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO votes (id, team_id, retro_id, voter_member_id, card_id) VALUES (?, ?, ?, ?, ?)`, "vote-duplicate", "team-a", "retro-team-a", "member-team-a", "card-a"); err == nil {
		require.FailNow(t, "duplicate vote for the same card succeeded")
	}

	var foreignKeys int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		require.FailNowf(t, "read foreign_keys pragma: %v", "", err)
	}
	if foreignKeys != 1 {
		require.FailNowf(t, "foreign_keys pragma = %d, want 1", "", foreignKeys)
	}
	if err := NewTeamRepository(db).CreateMember(ctx, app.Member{
		ID: "duplicate-member", TeamID: "team-a", DisplayName: "Duplicate", Email: "member-team-a@example.com",
	}); !errors.Is(err, app.ErrDuplicateEmail) {
		assert.Failf(t, "CreateMember duplicate email error = %v, want ErrDuplicateEmail", "", err)
	}

	var journalMode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		require.FailNowf(t, "read journal_mode pragma: %v", "", err)
	}
	if journalMode != "wal" {
		require.FailNowf(t, "journal_mode = %q, want %q", "", journalMode, "wal")
	}
}

func TestMemberEmailChangesAndArchiveDeletePendingRequests(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "profile.db"))
	if err != nil {
		require.FailNowf(t, "Open() error = %v", "", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := Migrate(ctx, db); err != nil {
		require.FailNowf(t, "Migrate() error = %v", "", err)
	}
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
	if err := repository.CreateEmailChangeRequest(ctx, request); err != nil {
		require.FailNowf(t, "CreateEmailChangeRequest() error = %v", "", err)
	}
	request.ID, request.TokenHash = "replacement", "hash-replacement"
	if err := repository.CreateEmailChangeRequest(ctx, request); err != nil {
		require.FailNowf(t, "CreateEmailChangeRequest() replacement error = %v", "", err)
	}
	var tokenHash string
	if err := db.QueryRowContext(ctx, `SELECT token_hash FROM email_change_requests WHERE member_id = 'member'`).Scan(&tokenHash); err != nil || tokenHash != "hash-replacement" {
		require.FailNowf(t, "replacement token hash = %q, err=%v", "", tokenHash, err)
	}
	if err := repository.UpdateMember(ctx, "team", "member", "Member", "updated@example.com"); err != nil {
		require.FailNowf(t, "UpdateMember() error = %v", "", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM email_change_requests WHERE member_id = 'member'`).Scan(&count); err != nil || count != 0 {
		require.FailNowf(t, "pending requests after admin email edit = %d, err=%v", "", count, err)
	}
	request.ID, request.TokenHash = "request-two", "hash-two"
	if err := repository.CreateEmailChangeRequest(ctx, request); err != nil {
		require.FailNowf(t, "CreateEmailChangeRequest() after edit error = %v", "", err)
	}
	if err := repository.ArchiveMember(ctx, "team", "member", time.Now()); err != nil {
		require.FailNowf(t, "ArchiveMember() error = %v", "", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM email_change_requests WHERE member_id = 'member'`).Scan(&count); err != nil || count != 0 {
		require.FailNowf(t, "pending requests after archive = %d, err=%v", "", count, err)
	}
}

func TestMigrateDoesNotCreateSequentialIDColumns(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "kudoretro.db"))
	if err != nil {
		require.FailNowf(t, "Open() error = %v", "", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			assert.Failf(t, "Close() error = %v", "", err)
		}
	})
	if err := Migrate(context.Background(), db); err != nil {
		require.FailNowf(t, "Migrate() error = %v", "", err)
	}

	for _, table := range []string{"teams", "team_members", "retrospectives", "retro_columns", "cards", "themes", "votes", "kudos", "action_items"} {
		var createSQL string
		if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&createSQL); err != nil {
			require.FailNowf(t, "read schema for %s: %v", "", table, err)
		}
		upperSQL := strings.ToUpper(createSQL)
		if !strings.Contains(upperSQL, "ID TEXT PRIMARY KEY") {
			assert.Failf(t, "schema for %s does not use a text primary key", "", table)
		}
		if strings.Contains(upperSQL, "AUTOINCREMENT") {
			assert.Failf(t, "schema for %s uses AUTOINCREMENT", "", table)
		}
		if !strings.Contains(upperSQL, "WITHOUT ROWID") {
			assert.Failf(t, "schema for %s does not declare WITHOUT ROWID", "", table)
		}
	}
	var tokenHashType string
	if err := db.QueryRow(`SELECT type FROM pragma_table_info('login_tokens') WHERE name = 'token_hash'`).Scan(&tokenHashType); err != nil {
		require.FailNowf(t, "read login token key type: %v", "", err)
	}
	if tokenHashType != "TEXT" {
		assert.Failf(t, "login_tokens.token_hash type = %q, want TEXT", "", tokenHashType)
	}
}
