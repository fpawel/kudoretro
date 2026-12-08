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
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "source.db")
	db, err := Open(ctx, databasePath)
	if err != nil {
		require.FailNowf(t, "Open() error = %v", "", err)
	}
	if err := Migrate(ctx, db); err != nil {
		require.FailNowf(t, "Migrate() error = %v", "", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES ('team-id', 'Example', 'hash', '2026-01-01T00:00:00Z')`); err != nil {
		require.FailNowf(t, "insert team: %v", "", err)
	}
	backupDir := filepath.Join(t.TempDir(), "backups")
	worker, err := StartBackupWorker(ctx, db, backupDir)
	if err != nil {
		require.FailNowf(t, "StartBackupWorker() error = %v", "", err)
	}
	if err := worker.Shutdown(ctx); err != nil {
		require.FailNowf(t, "Shutdown() error = %v", "", err)
	}
	if err := db.Close(); err != nil {
		require.FailNowf(t, "close source database: %v", "", err)
	}

	backups, err := listBackups(backupDir)
	if err != nil {
		require.FailNowf(t, "listBackups() error = %v", "", err)
	}
	if len(backups) != 1 {
		require.FailNowf(t, "backup count = %d, want 1", "", len(backups))
	}
	if !strings.HasPrefix(backups[0].name, "kudoretro-") || !strings.HasSuffix(backups[0].name, ".db") {
		assert.Failf(t, "backup filename = %q, want kudoretro-YYYYMMDD-HHMMSS.db", "", backups[0].name)
	}
	backupDB, err := Open(ctx, filepath.Join(backupDir, backups[0].name))
	if err != nil {
		require.FailNowf(t, "open backup: %v", "", err)
	}
	defer func() {
		if err := backupDB.Close(); err != nil {
			assert.Failf(t, "close backup database: %v", "", err)
		}
	}()
	var teamName string
	if err := backupDB.QueryRowContext(ctx, `SELECT name FROM teams WHERE id = 'team-id'`).Scan(&teamName); err != nil {
		require.FailNowf(t, "read team from backup: %v", "", err)
	}
	if teamName != "Example" {
		assert.Failf(t, "team name in backup = %q, want Example", "", teamName)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		require.FailNowf(t, "read backup directory: %v", "", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			assert.Failf(t, "temporary backup file remains: %s", "", entry.Name())
		}
	}
}

func TestBackupRotationKeepsFourteenFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	for index := 0; index < backupCopies; index++ {
		name := backupPrefix + now.Add(-time.Duration(backupCopies-index)*backupMaxAge).Format("20060102-150405") + backupSuffix
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old backup"), 0o600); err != nil {
			require.FailNowf(t, "write old backup: %v", "", err)
		}
	}
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "source.db"))
	if err != nil {
		require.FailNowf(t, "Open() error = %v", "", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			assert.Failf(t, "Close() error = %v", "", err)
		}
	}()
	worker, err := StartBackupWorker(context.Background(), db, dir)
	if err != nil {
		require.FailNowf(t, "StartBackupWorker() error = %v", "", err)
	}
	if err := worker.Shutdown(context.Background()); err != nil {
		require.FailNowf(t, "Shutdown() error = %v", "", err)
	}
	backups, err := listBackups(dir)
	if err != nil {
		require.FailNowf(t, "listBackups() error = %v", "", err)
	}
	if len(backups) != backupCopies {
		require.FailNowf(t, "backup count = %d, want %d", "", len(backups), backupCopies)
	}
}

func TestBackupCheckRunsHourlyAndCreatesAfterTwentyFourHours(t *testing.T) {
	if backupCheckInterval != time.Hour {
		require.FailNowf(t, "backupCheckInterval = %s, want %s", "", backupCheckInterval, time.Hour)
	}
	ctx := context.Background()
	startedAt := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)
	currentTime := startedAt
	backupDir := t.TempDir()
	lastBackup := backupPrefix + startedAt.Add(-23*time.Hour).Format("20060102-150405") + backupSuffix
	if err := os.WriteFile(filepath.Join(backupDir, lastBackup), []byte("previous backup"), 0o600); err != nil {
		require.FailNowf(t, "write previous backup: %v", "", err)
	}
	db, err := Open(ctx, filepath.Join(t.TempDir(), "source.db"))
	if err != nil {
		require.FailNowf(t, "Open() error = %v", "", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			assert.Failf(t, "Close() error = %v", "", err)
		}
	}()
	worker, err := startBackupWorker(ctx, db, backupDir, func() time.Time { return currentTime })
	if err != nil {
		require.FailNowf(t, "startBackupWorker() error = %v", "", err)
	}
	defer func() {
		if err := worker.Shutdown(ctx); err != nil {
			assert.Failf(t, "Shutdown() error = %v", "", err)
		}
	}()
	backups, err := listBackups(backupDir)
	if err != nil {
		require.FailNowf(t, "listBackups() after startup = %v", "", err)
	}
	if len(backups) != 1 {
		require.FailNowf(t, "startup backup count = %d, want 1 while latest is 23 hours old", "", len(backups))
	}

	currentTime = startedAt.Add(backupCheckInterval)
	worker.runBackupIfDue(ctx)
	backups, err = listBackups(backupDir)
	if err != nil {
		require.FailNowf(t, "listBackups() after hourly check = %v", "", err)
	}
	if len(backups) != 2 {
		require.FailNowf(t, "backup count after one hour = %d, want 2", "", len(backups))
	}
	if backups[1].timestamp != currentTime {
		assert.Failf(t, "new backup timestamp = %s, want %s", "", backups[1].timestamp, currentTime)
	}
}

func TestIntegrityCheckRejectsCorruptDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "corrupt.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		require.FailNowf(t, "sql.Open() error = %v", "", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE sample (id TEXT PRIMARY KEY) WITHOUT ROWID`); err != nil {
		require.FailNowf(t, "create sample table: %v", "", err)
	}
	if err := db.Close(); err != nil {
		require.FailNowf(t, "close database: %v", "", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		require.FailNowf(t, "open database for corruption: %v", "", err)
	}
	if _, err := file.WriteAt([]byte{0}, 100); err != nil {
		require.FailNowf(t, "corrupt database page: %v", "", err)
	}
	if err := file.Close(); err != nil {
		require.FailNowf(t, "close corrupted database: %v", "", err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		require.FailNowf(t, "reopen corrupted database: %v", "", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			assert.Failf(t, "close corrupted database handle: %v", "", err)
		}
	}()
	if err := VerifyIntegrity(ctx, db); err == nil {
		require.FailNow(t, "VerifyIntegrity() succeeded for corrupt database")
	} else if !errors.Is(err, ErrIntegrityCheckFailed) {
		require.FailNowf(t, "VerifyIntegrity() error = %v, want ErrIntegrityCheckFailed with findings", "", err)
	}
}

func TestDatabaseLockHelper(t *testing.T) {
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
	path := filepath.Join(t.TempDir(), "database.db")
	lock, err := AcquireDatabaseLock(path)
	if err != nil {
		require.FailNowf(t, "AcquireDatabaseLock() error = %v", "", err)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			assert.Failf(t, "Close() error = %v", "", err)
		}
	}()
	command := exec.Command(os.Args[0], "-test.run=^TestDatabaseLockHelper$")
	command.Env = append(os.Environ(), "KUDORETRO_LOCK_HELPER=1", "KUDORETRO_LOCK_PATH="+path)
	output, err := command.CombinedOutput()
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) || exitError.ExitCode() != 23 {
		require.FailNowf(t, "second process exit = %v, output = %s; want exit 23 for ErrDatabaseInUse", "", err, output)
	}
}
