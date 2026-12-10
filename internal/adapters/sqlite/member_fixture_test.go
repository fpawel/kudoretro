package sqlite

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

func insertMemberFixture(ctx context.Context, t *testing.T, db *sql.DB, memberID, teamID, displayName, email string, position int, archivedAt any) {
	t.Helper()
	accountID := "account-" + memberID
	if email == "" {
		email = accountID + "@example.test"
	}
	_, err := db.ExecContext(ctx, `INSERT INTO accounts (id, email, key_salt, created_at) VALUES (?, ?, zeroblob(32), '2026-01-01T00:00:00Z')`, accountID, email)
	require.NoError(t, err, "insert account fixture %s", accountID)
	_, err = db.ExecContext(ctx, `INSERT INTO team_members (id, team_id, account_id, display_name, position, archived_at) VALUES (?, ?, ?, ?, ?, ?)`, memberID, teamID, accountID, displayName, position, archivedAt)
	require.NoError(t, err, "insert member fixture %s", memberID)
}
