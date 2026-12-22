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

	_, err = RestoreDatabase(ctx, databasePath, backupPath)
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
			_, err := RestoreDatabase(ctx, databasePath, backupPath)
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

	_, err = RestoreDatabase(ctx, databasePath, backupPath)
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

	result, err := RestoreDatabase(ctx, databasePath, backupPath)
	require.NoError(t, err)
	require.Equal(t, RestoreSaveMethodSQLite, result.SaveMethod)
	require.Len(t, result.SavedFiles, 1)
	assertDatabaseTeamName(ctx, t, databasePath, "Backup")
	beforePath := result.SavedFiles[0]
	require.NotEmpty(t, beforePath, "current database snapshot should remain next to restored database")
	assertDatabaseTeamName(ctx, t, beforePath, "Current")

	db, err := Open(ctx, databasePath)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE teams SET name = 'Writable' WHERE id = 'restore-team'`)
	require.NoError(t, err, "restored database accepts writes")
	require.NoError(t, db.Close())
}

func TestRestoreDatabaseFallsBackToRawCopyForCorruptCurrentDatabase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	databasePath := filepath.Join(dir, "current.db")
	backupPath := filepath.Join(dir, "backup.db")
	createRestoreTestDatabase(ctx, t, backupPath, "Backup")
	rawFiles := map[string][]byte{
		"":     []byte("corrupt current database bytes"),
		"-wal": []byte("raw wal bytes"),
		"-shm": []byte("raw shm bytes"),
	}
	for suffix, contents := range rawFiles {
		require.NoError(t, os.WriteFile(databasePath+suffix, contents, 0o600))
	}

	result, err := RestoreDatabase(ctx, databasePath, backupPath)
	require.NoError(t, err)
	require.Equal(t, RestoreSaveMethodRaw, result.SaveMethod)
	require.Len(t, result.SavedFiles, len(rawFiles))
	stamp := strings.TrimPrefix(result.SavedFiles[0], databasePath+".before-restore-")
	require.NotEmpty(t, stamp)
	for suffix, expected := range rawFiles {
		data, readErr := os.ReadFile(databasePath + suffix + ".before-restore-" + stamp)
		require.NoError(t, readErr)
		assert.Equal(t, expected, data)
	}
	assertDatabaseTeamName(ctx, t, databasePath, "Backup")
	db, err := Open(ctx, databasePath)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE teams SET name = 'Writable after corrupt restore' WHERE id = 'restore-team'`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
}

func TestRestoreDatabaseAcceptsOlderSchemaAndStartupAppliesMigrations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	databasePath := filepath.Join(dir, "current.db")
	backupPath := filepath.Join(dir, "backup-v2.db")
	createRestoreTestDatabase(ctx, t, databasePath, "Current")
	db, err := Open(ctx, backupPath)
	require.NoError(t, err)
	provider, err := newMigrationProvider(db)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 2)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, created_at) VALUES ('old-schema-team', 'Data from migration 00002', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	result, err := RestoreDatabase(ctx, databasePath, backupPath)
	require.NoError(t, err)
	require.Equal(t, RestoreSaveMethodSQLite, result.SaveMethod)
	upgraded, err := Open(ctx, databasePath)
	require.NoError(t, err)
	require.NoError(t, Migrate(ctx, upgraded), "server startup applies pending migrations")
	var teamName string
	require.NoError(t, upgraded.QueryRowContext(ctx, `SELECT name FROM teams WHERE id = 'old-schema-team'`).Scan(&teamName))
	assert.Equal(t, "Data from migration 00002", teamName)
	version, err := newMigrationProvider(upgraded)
	require.NoError(t, err)
	dbVersion, err := version.GetDBVersion(ctx)
	require.NoError(t, err)
	var latest int64
	for _, source := range version.ListSources() {
		latest = max(latest, source.Version)
	}
	assert.Equal(t, latest, dbVersion)
	require.NoError(t, upgraded.Close())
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
