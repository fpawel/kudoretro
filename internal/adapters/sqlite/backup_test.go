package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
	worker := NewBackupWorker(db, backupDir, time.Hour, time.Now)
	runDone := runBackupWorker(ctx, t, worker)
	waitForBackupCount(t, backupDir, 1)
	require.NoError(t, worker.Stop(ctx), "Stop backup worker")
	require.NoError(t, <-runDone, "Run backup worker")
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
	newBackup := backupPrefix + now.Format("20060102-150405") + backupSuffix
	worker := NewBackupWorker(db, dir, time.Hour, func() time.Time { return now })
	runDone := runBackupWorker(context.Background(), t, worker)
	waitForBackupFile(t, dir, newBackup)
	waitForBackupCount(t, dir, backupCopies)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, worker.Stop(ctx), "Stop backup worker")
	require.NoError(t, <-runDone, "Run backup worker")
	backups, err := listBackups(dir)
	require.NoError(t, err, "list backups")
	assert.Len(t, backups, backupCopies)
}

func TestBackupCheckRunsHourlyAndCreatesAfterTwentyFourHours(t *testing.T) {
	t.Parallel()
	assert.Equal(t, time.Hour, BackupCheckInterval)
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
	var nowMu sync.Mutex
	initialCheckDone := make(chan struct{})
	var initialCheckOnce sync.Once
	now := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		initialCheckOnce.Do(func() { close(initialCheckDone) })
		return currentTime
	}
	worker := NewBackupWorker(db, backupDir, 10*time.Millisecond, now)
	runDone := runBackupWorker(ctx, t, worker)
	defer func() {
		assert.NoError(t, worker.Stop(ctx), "stop backup worker")
		assert.NoError(t, <-runDone, "Run backup worker")
	}()
	backups, err := listBackups(backupDir)
	require.NoError(t, err, "list backups after startup")
	require.Len(t, backups, 1, "startup should retain the backup from 23 hours ago")
	select {
	case <-initialCheckDone:
	case <-time.After(time.Second):
		require.FailNow(t, "initial backup age check did not run")
	}

	nowMu.Lock()
	currentTime = startedAt.Add(BackupCheckInterval)
	expectedBackupTime := currentTime
	nowMu.Unlock()
	waitForBackupCount(t, backupDir, 2)
	backups, err = listBackups(backupDir)
	require.NoError(t, err, "list backups after hourly check")
	require.Len(t, backups, 2)
	assert.Equal(t, expectedBackupTime, backups[1].timestamp)
}

func TestBackupWorkerStopWaitsForCurrentBackup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	startedAt := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)
	backupDir := t.TempDir()
	lastBackup := backupPrefix + startedAt.Add(-23*time.Hour).Format("20060102-150405") + backupSuffix
	require.NoError(t, os.WriteFile(filepath.Join(backupDir, lastBackup), []byte("previous backup"), 0o600))
	db, err := Open(ctx, filepath.Join(t.TempDir(), "source.db"))
	require.NoError(t, err, "Open database")
	defer func() { assert.NoError(t, db.Close(), "close database") }()

	var nowMu sync.Mutex
	currentTime := startedAt
	var calls int
	backupStarted := make(chan struct{})
	releaseBackup := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseBackup) }) }
	defer release()
	now := func() time.Time {
		nowMu.Lock()
		calls++
		call := calls
		value := currentTime
		nowMu.Unlock()
		if call == 3 {
			close(backupStarted)
			<-releaseBackup
		}
		return value
	}
	worker := NewBackupWorker(db, backupDir, 10*time.Millisecond, now)
	runDone := runBackupWorker(ctx, t, worker)
	// Дождаться первичной проверки времени, затем продвинуть его до границы суток.
	deadline := time.After(time.Second)
	for {
		nowMu.Lock()
		initialCheckDone := calls >= 1
		nowMu.Unlock()
		if initialCheckDone {
			break
		}
		select {
		case <-deadline:
			require.FailNow(t, "initial backup check did not start")
		case <-time.After(time.Millisecond):
		}
	}
	nowMu.Lock()
	currentTime = startedAt.Add(time.Hour)
	nowMu.Unlock()
	select {
	case <-backupStarted:
	case <-time.After(time.Second):
		require.FailNow(t, "scheduled backup did not start")
	}
	stopDone := make(chan error, 1)
	go func() { stopDone <- worker.Stop(context.Background()) }()
	select {
	case err := <-stopDone:
		require.FailNow(t, "Stop returned while the backup was still running", err)
	case <-time.After(10 * time.Millisecond):
	}
	release()
	require.NoError(t, <-stopDone, "Stop should wait for backup completion")
	require.NoError(t, <-runDone, "Run should stop cleanly")
}

func TestBackupWorkerRunFailsWhenBackupDirectoryCannotBeCreated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "source.db"))
	require.NoError(t, err, "Open database")
	defer func() { assert.NoError(t, database.Close(), "close database") }()
	backupParent := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(backupParent, []byte("file"), 0o600), "create blocking file")
	worker := NewBackupWorker(database, filepath.Join(backupParent, "backups"), time.Hour, time.Now)

	err = worker.Run(ctx)
	require.ErrorContains(t, err, "create SQLite backup directory")
	require.NoError(t, worker.Stop(ctx), "Stop failed worker")
}

func runBackupWorker(ctx context.Context, t *testing.T, worker *BackupWorker) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	return done
}

func waitForBackupCount(t *testing.T, dir string, count int) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer deadline.Stop()
	defer ticker.Stop()
	for {
		if _, err := os.Stat(dir); err == nil {
			backups, listErr := listBackups(dir)
			require.NoError(t, listErr, "list backups while waiting")
			if len(backups) == count {
				return
			}
		}
		select {
		case <-deadline.C:
			require.FailNow(t, "timed out waiting for backups")
		case <-ticker.C:
		}
	}
}

func waitForBackupFile(t *testing.T, dir, filename string) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer deadline.Stop()
	defer ticker.Stop()
	for {
		if _, err := os.Stat(filepath.Join(dir, filename)); err == nil {
			return
		}
		select {
		case <-deadline.C:
			require.FailNow(t, "timed out waiting for backup", filename)
		case <-ticker.C:
		}
	}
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
