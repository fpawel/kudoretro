package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

var (
	ErrBackupSchemaTooNew = errors.New("backup schema is newer than this KudoRetro version supports")
	errBackupIsDatabase   = errors.New("backup path must be different from DATABASE_PATH")
)

// RestoreDatabase атомарно заменяет базу проверенным бэкапом. Блокировка
// совпадает с блокировкой, которую сервер держит всё время своей работы.
func RestoreDatabase(ctx context.Context, databasePath, backupPath string) (returnErr error) {
	lock, lockErr := AcquireDatabaseLock(databasePath)
	if lockErr != nil {
		return lockErr
	}
	defer func() {
		if closeErr := lock.Close(); closeErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("release database lock: %w", closeErr))
		}
	}()

	absoluteDatabasePath, pathErr := filepath.Abs(databasePath)
	if pathErr != nil {
		return fmt.Errorf("resolve database path: %w", pathErr)
	}
	databasePath = absoluteDatabasePath
	absoluteBackupPath, pathErr := filepath.Abs(backupPath)
	if pathErr != nil {
		return fmt.Errorf("resolve backup path: %w", pathErr)
	}
	backupPath = absoluteBackupPath
	if databasePath == backupPath {
		return errBackupIsDatabase
	}
	sameFile, compareErr := sameExistingFile(databasePath, backupPath)
	if compareErr != nil {
		return compareErr
	} else if sameFile {
		return errBackupIsDatabase
	}

	if operationErr := verifyDatabaseFile(ctx, backupPath); operationErr != nil {
		return fmt.Errorf("invalid backup: %w", operationErr)
	}
	if operationErr := verifyBackupVersion(ctx, backupPath); operationErr != nil {
		return operationErr
	}

	if operationErr := os.MkdirAll(filepath.Dir(databasePath), 0o750); operationErr != nil {
		return fmt.Errorf("create database directory: %w", operationErr)
	}
	tempFile, operationErr := os.CreateTemp(filepath.Dir(databasePath), ".kudoretro-restore-*.tmp")
	if operationErr != nil {
		return fmt.Errorf("create temporary database: %w", operationErr)
	}
	tempPath := tempFile.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if _, operationErr = tempFile.Seek(0, io.SeekStart); operationErr != nil {
		_ = tempFile.Close()
		return fmt.Errorf("prepare temporary database: %w", operationErr)
	}
	source, operationErr := os.Open(backupPath)
	if operationErr != nil {
		_ = tempFile.Close()
		return fmt.Errorf("open backup: %w", operationErr)
	}
	_, copyErr := io.Copy(tempFile, source)
	closeSourceErr := source.Close()
	syncErr := tempFile.Sync()
	closeTempErr := tempFile.Close()
	if copyErr != nil || closeSourceErr != nil || syncErr != nil || closeTempErr != nil {
		return fmt.Errorf("copy backup to temporary database: %w", errors.Join(copyErr, closeSourceErr, syncErr, closeTempErr))
	}
	if operationErr := verifyDatabaseFile(ctx, tempPath); operationErr != nil {
		return fmt.Errorf("temporary database verification failed: %w", operationErr)
	}
	if operationErr := verifyBackupVersion(ctx, tempPath); operationErr != nil {
		return operationErr
	}

	beforePath := databasePath + ".before-restore-" + time.Now().UTC().Format("20060102-150405.000000000")
	if _, statErr := os.Stat(databasePath); statErr == nil {
		if snapshotErr := writeDatabaseSnapshot(ctx, databasePath, beforePath); snapshotErr != nil {
			return fmt.Errorf("save current database before restore: %w", snapshotErr)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("inspect current database: %w", statErr)
	}

	if operationErr := removeSQLiteSidecars(databasePath); operationErr != nil {
		return operationErr
	}
	if operationErr := os.Rename(tempPath, databasePath); operationErr != nil {
		return fmt.Errorf("replace database with verified backup: %w", operationErr)
	}
	return nil
}

func verifyDatabaseFile(ctx context.Context, path string) error {
	db, err := openReadOnly(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := VerifyIntegrity(ctx, db); err != nil {
		return err
	}
	if err := verifySchemaRelease(ctx, db); err != nil {
		return err
	}
	return nil
}

func verifyBackupVersion(ctx context.Context, path string) error {
	db, err := openReadOnly(ctx, path)
	if err != nil {
		return fmt.Errorf("open SQLite backup to check schema version: %w", err)
	}
	defer func() { _ = db.Close() }()
	provider, err := newMigrationProvider(db)
	if err != nil {
		return err
	}
	version, err := provider.GetDBVersion(ctx)
	if err != nil {
		return fmt.Errorf("read backup schema version: %w", err)
	}
	var latest int64
	for _, source := range provider.ListSources() {
		if source.Version > latest {
			latest = source.Version
		}
	}
	if version > latest {
		return fmt.Errorf("%w: backup has migration %d, this version supports up to %d", ErrBackupSchemaTooNew, version, latest)
	}
	return nil
}

func openReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve SQLite file path: %w", err)
	}
	databaseURL := url.URL{Scheme: "file", Path: absolutePath}
	query := databaseURL.Query()
	query.Set("mode", "ro")
	query.Add("_pragma", "busy_timeout(5000)")
	databaseURL.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", databaseURL.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite file: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("file is not a readable SQLite database: %w", err)
	}
	return db, nil
}

func removeSQLiteSidecars(databasePath string) error {
	for _, suffix := range []string{"-wal", "-shm"} {
		path := databasePath + suffix
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove stale SQLite sidecar %s: %w", suffix, err)
		}
	}
	return nil
}

func sameExistingFile(firstPath, secondPath string) (bool, error) {
	first, err := os.Stat(firstPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect DATABASE_PATH: %w", err)
	}
	second, err := os.Stat(secondPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect backup path: %w", err)
	}
	return os.SameFile(first, second), nil
}
