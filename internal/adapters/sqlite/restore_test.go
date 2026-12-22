package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRestoreDatabaseRejectsRunningService(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	databasePath := filepath.Join(dir, "current.db")
	backupPath := filepath.Join(dir, "backup.db")
	createRestoreTestDatabase(ctx, t, databasePath, "Current")
	createRestoreTestDatabase(ctx, t, backupPath, "Backup")
	lock, err := AcquireDatabaseLock(databasePath)
	require.NoError(t, err)
	defer func() { assert.NoError(t, lock.Close()) }()

	err = RestoreDatabase(ctx, databasePath, backupPath)
	require.ErrorIs(t, err, ErrDatabaseInUse)
	assertDatabaseTeamName(ctx, t, databasePath, "Current")
}

func TestRestoreDatabaseRejectsInvalidFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, test := range []struct {
		name string
		data []byte
	}{
		{name: "not SQLite", data: []byte("not a database")},
		{name: "broken SQLite", data: []byte("SQLite format 3\x00broken")},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			databasePath := filepath.Join(dir, "current.db")
			backupPath := filepath.Join(dir, "backup.db")
			createRestoreTestDatabase(ctx, t, databasePath, "Current")
			require.NoError(t, os.WriteFile(backupPath, test.data, 0o600))
			err := RestoreDatabase(ctx, databasePath, backupPath)
			require.Error(t, err)
			assertDatabaseTeamName(ctx, t, databasePath, "Current")
		})
	}
}

func TestRestoreDatabaseRejectsBackupWithNewerSchema(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	databasePath := filepath.Join(dir, "current.db")
	backupPath := filepath.Join(dir, "backup.db")
	createRestoreTestDatabase(ctx, t, databasePath, "Current")
	createRestoreTestDatabase(ctx, t, backupPath, "Backup")
	db, err := Open(ctx, backupPath)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (999, 1)`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	err = RestoreDatabase(ctx, databasePath, backupPath)
	require.ErrorIs(t, err, ErrBackupSchemaTooNew)
	assertDatabaseTeamName(ctx, t, databasePath, "Current")
}

func TestRestoreDatabaseSavesCurrentDatabaseAndRestoredDatabaseIsWritable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	databasePath := filepath.Join(dir, "current.db")
	backupPath := filepath.Join(dir, "backup.db")
	createRestoreTestDatabase(ctx, t, databasePath, "Current")
	createRestoreTestDatabase(ctx, t, backupPath, "Backup")

	require.NoError(t, RestoreDatabase(ctx, databasePath, backupPath))
	assertDatabaseTeamName(ctx, t, databasePath, "Backup")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var beforePath string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "current.db.before-restore-") {
			beforePath = filepath.Join(dir, entry.Name())
			break
		}
	}
	require.NotEmpty(t, beforePath, "current database snapshot should remain next to restored database")
	assertDatabaseTeamName(ctx, t, beforePath, "Current")

	db, err := Open(ctx, databasePath)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE teams SET name = 'Writable' WHERE id = 'restore-team'`)
	require.NoError(t, err, "restored database accepts writes")
	require.NoError(t, db.Close())
}

func createRestoreTestDatabase(ctx context.Context, t *testing.T, path, teamName string) {
	t.Helper()
	db, err := Open(ctx, path)
	require.NoError(t, err)
	require.NoError(t, Migrate(ctx, db))
	_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, created_at) VALUES ('restore-team', ?, '2026-01-01T00:00:00Z')`, teamName)
	require.NoError(t, err)
	require.NoError(t, db.Close())
}

func assertDatabaseTeamName(ctx context.Context, t *testing.T, path, expected string) {
	t.Helper()
	db, err := Open(ctx, path)
	require.NoError(t, err)
	defer func() { assert.NoError(t, db.Close()) }()
	var actual string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT name FROM teams WHERE id = 'restore-team'`).Scan(&actual))
	assert.Equal(t, expected, actual)
}
