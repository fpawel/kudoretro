package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupCreatesOpenableCopyAndRemovesTemporaryFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "source.db")
	db, err := Open(ctx, databasePath)
	require.NoError(t, err, "Open database")
	require.NoError(t, Migrate(ctx, db), "Migrate database")
	_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES ('team-id', 'Example', 'hash', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err, "insert team")
	backupDir := filepath.Join(t.TempDir(), "backups")
	worker, err := StartBackupWorker(ctx, db, backupDir)
	require.NoError(t, err, "StartBackupWorker")
	require.NoError(t, worker.Shutdown(ctx), "Shutdown backup worker")
	require.NoError(t, db.Close(), "close source database")

	backups, err := listBackups(backupDir)
	require.NoError(t, err, "list backups")
	require.Len(t, backups, 1)
	assert.True(t, strings.HasPrefix(backups[0].name, "kudoretro-"), "backup filename should use kudoretro-YYYYMMDD-HHMMSS.db")
	assert.True(t, strings.HasSuffix(backups[0].name, ".db"), "backup filename should use kudoretro-YYYYMMDD-HHMMSS.db")
	backupDB, err := Open(ctx, filepath.Join(backupDir, backups[0].name))
	require.NoError(t, err, "open backup")
	defer func() {
		assert.NoError(t, backupDB.Close(), "close backup database")
	}()
	var teamName string
	require.NoError(t, backupDB.QueryRowContext(ctx, `SELECT name FROM teams WHERE id = 'team-id'`).Scan(&teamName), "read team from backup")
	assert.Equal(t, "Example", teamName)
	entries, err := os.ReadDir(backupDir)
	require.NoError(t, err, "read backup directory")
	for _, entry := range entries {
		assert.False(t, strings.HasSuffix(entry.Name(), ".tmp"), "temporary backup file should not remain: %s", entry.Name())
	}
}

func TestBackupRotationKeepsFourteenFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now().UTC()
	for index := 0; index < backupCopies; index++ {
		name := backupPrefix + now.Add(-time.Duration(backupCopies-index)*backupMaxAge).Format("20060102-150405") + backupSuffix
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("old backup"), 0o600), "write old backup")
	}
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "source.db"))
	require.NoError(t, err, "Open database")
	defer func() {
		if operationErr := db.Close(); operationErr != nil {
			assert.NoError(t, operationErr, "database should close")
		}
	}()
	worker, err := StartBackupWorker(context.Background(), db, dir)
	require.NoError(t, err, "StartBackupWorker")
	require.NoError(t, worker.Shutdown(context.Background()), "Shutdown backup worker")
	backups, err := listBackups(dir)
	require.NoError(t, err, "list backups")
	assert.Len(t, backups, backupCopies)
}

func TestBackupCheckRunsHourlyAndCreatesAfterTwentyFourHours(t *testing.T) {
	t.Parallel()
	assert.Equal(t, time.Hour, backupCheckInterval)
	ctx := context.Background()
	startedAt := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)
	currentTime := startedAt
	backupDir := t.TempDir()
	lastBackup := backupPrefix + startedAt.Add(-23*time.Hour).Format("20060102-150405") + backupSuffix
	require.NoError(t, os.WriteFile(filepath.Join(backupDir, lastBackup), []byte("previous backup"), 0o600), "write previous backup")
	db, err := Open(ctx, filepath.Join(t.TempDir(), "source.db"))
	require.NoError(t, err, "Open database")
	defer func() {
		if operationErr := db.Close(); operationErr != nil {
			assert.NoError(t, operationErr, "database should close")
		}
	}()
	worker, err := startBackupWorker(ctx, db, backupDir, func() time.Time { return currentTime })
	require.NoError(t, err, "start backup worker")
	defer func() {
		assert.NoError(t, worker.Shutdown(ctx), "shutdown backup worker")
	}()
	backups, err := listBackups(backupDir)
	require.NoError(t, err, "list backups after startup")
	require.Len(t, backups, 1, "startup should retain the backup from 23 hours ago")

	currentTime = startedAt.Add(backupCheckInterval)
	worker.runBackupIfDue(ctx)
	backups, err = listBackups(backupDir)
	require.NoError(t, err, "list backups after hourly check")
	require.Len(t, backups, 2)
	assert.Equal(t, currentTime, backups[1].timestamp)
}

func TestIntegrityCheckRejectsCorruptDatabase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "corrupt.db")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err, "open database")
	_, err = db.ExecContext(ctx, `CREATE TABLE sample (id TEXT PRIMARY KEY) WITHOUT ROWID`)
	require.NoError(t, err, "create sample table")
	require.NoError(t, db.Close(), "close database")
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	require.NoError(t, err, "open database for corruption")
	_, err = file.WriteAt([]byte{0}, 100)
	require.NoError(t, err, "corrupt database page")
	require.NoError(t, file.Close(), "close corrupted database")
	db, err = sql.Open("sqlite", path)
	require.NoError(t, err, "reopen corrupted database")
	defer func() {
		assert.NoError(t, db.Close(), "close corrupted database handle")
	}()
	require.ErrorIs(t, VerifyIntegrity(ctx, db), ErrIntegrityCheckFailed)
}

func TestDatabaseLockHelper(t *testing.T) {
	t.Parallel()
	if os.Getenv("KUDORETRO_LOCK_HELPER") != "1" {
		return
	}
	_, err := AcquireDatabaseLock(os.Getenv("KUDORETRO_LOCK_PATH"))
	if errors.Is(err, ErrDatabaseInUse) {
		os.Exit(23)
	}
	if err != nil {
		os.Exit(24)
	}
	os.Exit(0)
}

func TestDatabaseLockRejectsSecondProcess(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "database.db")
	lock, err := AcquireDatabaseLock(path)
	require.NoError(t, err, "database lock should be acquired")
	defer func() {
		if operationErr := lock.Close(); operationErr != nil {
			assert.NoError(t, operationErr, "database lock should close")
		}
	}()
	command := exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestDatabaseLockHelper$") //nolint:gosec // Тест запускает собственный тестовый бинарник, а не внешнюю команду.
	command.Env = append(os.Environ(), "KUDORETRO_LOCK_HELPER=1", "KUDORETRO_LOCK_PATH="+path)
	output, err := command.CombinedOutput()
	var exitError *exec.ExitError
	require.ErrorAs(t, err, &exitError, "second process should detect the held lock")
	require.Equal(t, 23, exitError.ExitCode(), "process output: %s", output)
}
