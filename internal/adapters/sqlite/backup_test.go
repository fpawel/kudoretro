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
)

func TestBackupCreatesOpenableCopyAndRemovesTemporaryFiles(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "source.db")
	db, err := Open(ctx, databasePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES ('team-id', 'Example', 'hash', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	backupDir := filepath.Join(t.TempDir(), "backups")
	worker, err := StartBackupWorker(ctx, db, backupDir)
	if err != nil {
		t.Fatalf("StartBackupWorker() error = %v", err)
	}
	if err := worker.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close source database: %v", err)
	}

	backups, err := listBackups(backupDir)
	if err != nil {
		t.Fatalf("listBackups() error = %v", err)
	}
	if len(backups) != 1 {
		t.Fatalf("backup count = %d, want 1", len(backups))
	}
	if !strings.HasPrefix(backups[0].name, "kudoretro-") || !strings.HasSuffix(backups[0].name, ".db") {
		t.Errorf("backup filename = %q, want kudoretro-YYYYMMDD-HHMMSS.db", backups[0].name)
	}
	backupDB, err := Open(ctx, filepath.Join(backupDir, backups[0].name))
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer func() {
		if err := backupDB.Close(); err != nil {
			t.Errorf("close backup database: %v", err)
		}
	}()
	var teamName string
	if err := backupDB.QueryRowContext(ctx, `SELECT name FROM teams WHERE id = 'team-id'`).Scan(&teamName); err != nil {
		t.Fatalf("read team from backup: %v", err)
	}
	if teamName != "Example" {
		t.Errorf("team name in backup = %q, want Example", teamName)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatalf("read backup directory: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("temporary backup file remains: %s", entry.Name())
		}
	}
}

func TestBackupRotationKeepsFourteenFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	for index := 0; index < backupCopies; index++ {
		name := backupPrefix + now.Add(-time.Duration(backupCopies-index)*backupMaxAge).Format("20060102-150405") + backupSuffix
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old backup"), 0o600); err != nil {
			t.Fatalf("write old backup: %v", err)
		}
	}
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "source.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	}()
	worker, err := StartBackupWorker(context.Background(), db, dir)
	if err != nil {
		t.Fatalf("StartBackupWorker() error = %v", err)
	}
	if err := worker.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
	backups, err := listBackups(dir)
	if err != nil {
		t.Fatalf("listBackups() error = %v", err)
	}
	if len(backups) != backupCopies {
		t.Fatalf("backup count = %d, want %d", len(backups), backupCopies)
	}
}

func TestBackupCheckRunsHourlyAndCreatesAfterTwentyFourHours(t *testing.T) {
	if backupCheckInterval != time.Hour {
		t.Fatalf("backupCheckInterval = %s, want %s", backupCheckInterval, time.Hour)
	}
	ctx := context.Background()
	startedAt := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)
	currentTime := startedAt
	backupDir := t.TempDir()
	lastBackup := backupPrefix + startedAt.Add(-23*time.Hour).Format("20060102-150405") + backupSuffix
	if err := os.WriteFile(filepath.Join(backupDir, lastBackup), []byte("previous backup"), 0o600); err != nil {
		t.Fatalf("write previous backup: %v", err)
	}
	db, err := Open(ctx, filepath.Join(t.TempDir(), "source.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	}()
	worker, err := startBackupWorker(ctx, db, backupDir, func() time.Time { return currentTime })
	if err != nil {
		t.Fatalf("startBackupWorker() error = %v", err)
	}
	defer func() {
		if err := worker.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown() error = %v", err)
		}
	}()
	backups, err := listBackups(backupDir)
	if err != nil {
		t.Fatalf("listBackups() after startup = %v", err)
	}
	if len(backups) != 1 {
		t.Fatalf("startup backup count = %d, want 1 while latest is 23 hours old", len(backups))
	}

	currentTime = startedAt.Add(backupCheckInterval)
	worker.runBackupIfDue(ctx)
	backups, err = listBackups(backupDir)
	if err != nil {
		t.Fatalf("listBackups() after hourly check = %v", err)
	}
	if len(backups) != 2 {
		t.Fatalf("backup count after one hour = %d, want 2", len(backups))
	}
	if backups[1].timestamp != currentTime {
		t.Errorf("new backup timestamp = %s, want %s", backups[1].timestamp, currentTime)
	}
}

func TestIntegrityCheckRejectsCorruptDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "corrupt.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE sample (id TEXT PRIMARY KEY) WITHOUT ROWID`); err != nil {
		t.Fatalf("create sample table: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open database for corruption: %v", err)
	}
	if _, err := file.WriteAt([]byte{0}, 100); err != nil {
		t.Fatalf("corrupt database page: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close corrupted database: %v", err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("reopen corrupted database: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("close corrupted database handle: %v", err)
		}
	}()
	if err := VerifyIntegrity(ctx, db); err == nil {
		t.Fatal("VerifyIntegrity() succeeded for corrupt database")
	} else if !errors.Is(err, ErrIntegrityCheckFailed) {
		t.Fatalf("VerifyIntegrity() error = %v, want ErrIntegrityCheckFailed with findings", err)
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
		t.Fatalf("AcquireDatabaseLock() error = %v", err)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	}()
	command := exec.Command(os.Args[0], "-test.run=^TestDatabaseLockHelper$")
	command.Env = append(os.Environ(), "KUDORETRO_LOCK_HELPER=1", "KUDORETRO_LOCK_PATH="+path)
	output, err := command.CombinedOutput()
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) || exitError.ExitCode() != 23 {
		t.Fatalf("second process exit = %v, output = %s; want exit 23 for ErrDatabaseInUse", err, output)
	}
}
