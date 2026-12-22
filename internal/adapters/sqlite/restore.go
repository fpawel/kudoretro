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
	ErrBackupSchemaTooNew  = errors.New("backup schema is newer than this KudoRetro version supports")
	errBackupIsDatabase    = errors.New("backup path must be different from DATABASE_PATH")
	errRawSQLiteNotRegular = errors.New("raw SQLite sidecar is not a regular file")
)

const (
	RestoreSaveMethodSQLite = "SQLite VACUUM INTO"
	RestoreSaveMethodRaw    = "raw file copy"
)

type RestoreResult struct {
	SaveMethod string
	SavedFiles []string
}

// RestoreDatabase атомарно заменяет базу проверенным бэкапом. Блокировка
// совпадает с блокировкой, которую сервер держит всё время своей работы.
func RestoreDatabase(ctx context.Context, databasePath, backupPath string) (result RestoreResult, returnErr error) {
	lock, lockErr := AcquireDatabaseLock(databasePath)
	if lockErr != nil {
		return RestoreResult{}, lockErr
	}
	defer func() {
		if closeErr := lock.Close(); closeErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("release database lock: %w", closeErr))
		}
	}()

	absoluteDatabasePath, pathErr := filepath.Abs(databasePath)
	if pathErr != nil {
		return RestoreResult{}, fmt.Errorf("resolve database path: %w", pathErr)
	}
	databasePath = absoluteDatabasePath
	absoluteBackupPath, pathErr := filepath.Abs(backupPath)
	if pathErr != nil {
		return RestoreResult{}, fmt.Errorf("resolve backup path: %w", pathErr)
	}
	backupPath = absoluteBackupPath
	if databasePath == backupPath {
		return RestoreResult{}, errBackupIsDatabase
	}
	sameFile, compareErr := sameExistingFile(databasePath, backupPath)
	if compareErr != nil {
		return RestoreResult{}, compareErr
	} else if sameFile {
		return RestoreResult{}, errBackupIsDatabase
	}

	if operationErr := verifyDatabaseFile(ctx, backupPath); operationErr != nil {
		return RestoreResult{}, fmt.Errorf("invalid backup: %w", operationErr)
	}
	if operationErr := verifyBackupVersion(ctx, backupPath); operationErr != nil {
		return RestoreResult{}, operationErr
	}

	if operationErr := os.MkdirAll(filepath.Dir(databasePath), 0o750); operationErr != nil {
		return RestoreResult{}, fmt.Errorf("create database directory: %w", operationErr)
	}
	tempFile, operationErr := os.CreateTemp(filepath.Dir(databasePath), ".kudoretro-restore-*.tmp")
	if operationErr != nil {
		return RestoreResult{}, fmt.Errorf("create temporary database: %w", operationErr)
	}
	tempPath := tempFile.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if _, operationErr = tempFile.Seek(0, io.SeekStart); operationErr != nil {
		_ = tempFile.Close()
		return RestoreResult{}, fmt.Errorf("prepare temporary database: %w", operationErr)
	}
	source, operationErr := os.Open(backupPath)
	if operationErr != nil {
		_ = tempFile.Close()
		return RestoreResult{}, fmt.Errorf("open backup: %w", operationErr)
	}
	_, copyErr := io.Copy(tempFile, source)
	closeSourceErr := source.Close()
	syncErr := tempFile.Sync()
	closeTempErr := tempFile.Close()
	if copyErr != nil || closeSourceErr != nil || syncErr != nil || closeTempErr != nil {
		return RestoreResult{}, fmt.Errorf("copy backup to temporary database: %w", errors.Join(copyErr, closeSourceErr, syncErr, closeTempErr))
	}
	if verifyErr := verifyDatabaseFile(ctx, tempPath); verifyErr != nil {
		return RestoreResult{}, fmt.Errorf("temporary database verification failed: %w", verifyErr)
	}
	if versionErr := verifyBackupVersion(ctx, tempPath); versionErr != nil {
		return RestoreResult{}, versionErr
	}

	stamp := time.Now().UTC().Format("20060102-150405.000000000")
	result, operationErr = saveCurrentDatabase(ctx, databasePath, stamp)
	if operationErr != nil {
		return RestoreResult{}, fmt.Errorf("save current database before restore: %w", operationErr)
	}

	if operationErr := removeSQLiteSidecars(databasePath); operationErr != nil {
		return RestoreResult{}, operationErr
	}
	if operationErr := os.Rename(tempPath, databasePath); operationErr != nil {
		return RestoreResult{}, fmt.Errorf("replace database with verified backup: %w", operationErr)
	}
	return result, nil
}

func saveCurrentDatabase(ctx context.Context, databasePath, stamp string) (RestoreResult, error) {
	rawResult, err := saveRawDatabaseFiles(databasePath, stamp)
	if err != nil || len(rawResult.SavedFiles) == 0 {
		return rawResult, err
	}
	info, err := os.Stat(databasePath)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return rawResult, nil
	}
	if err != nil {
		return RestoreResult{}, fmt.Errorf("inspect current database: %w", err)
	}

	beforePath := databasePath + ".before-restore-" + stamp
	snapshotPath := beforePath + ".snapshot"
	if err := writeDatabaseSnapshot(ctx, databasePath, snapshotPath); err != nil {
		_ = os.Remove(snapshotPath)
		//nolint:nilerr // Повреждённую базу сохраняем побайтово и продолжаем восстановление.
		return rawResult, nil
	}
	if err := os.Rename(snapshotPath, beforePath); err != nil {
		_ = os.Remove(snapshotPath)
		//nolint:nilerr // Сырые копии уже сохранены, если снимок нельзя переименовать.
		return rawResult, nil
	}
	for _, path := range rawResult.SavedFiles {
		if path != beforePath {
			_ = os.Remove(path)
		}
	}
	return RestoreResult{SaveMethod: RestoreSaveMethodSQLite, SavedFiles: []string{beforePath}}, nil
}

func saveRawDatabaseFiles(databasePath, stamp string) (RestoreResult, error) {
	savedFiles := make([]string, 0, 3)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		sourcePath := databasePath + suffix
		info, err := os.Stat(sourcePath)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			removeCreatedFiles(savedFiles)
			return RestoreResult{}, fmt.Errorf("inspect raw SQLite file %s: %w", suffix, err)
		}
		if !info.Mode().IsRegular() {
			removeCreatedFiles(savedFiles)
			return RestoreResult{}, fmt.Errorf("%w: %s", errRawSQLiteNotRegular, suffix)
		}
		destinationPath := sourcePath + ".before-restore-" + stamp
		if err := copyRawFile(sourcePath, destinationPath); err != nil {
			removeCreatedFiles(savedFiles)
			return RestoreResult{}, fmt.Errorf("copy raw SQLite file %s: %w", suffix, err)
		}
		savedFiles = append(savedFiles, destinationPath)
	}
	result := RestoreResult{SavedFiles: savedFiles}
	if len(savedFiles) > 0 {
		result.SaveMethod = RestoreSaveMethodRaw
	}
	return result, nil
}

func copyRawFile(sourcePath, destinationPath string) error {
	source, err := os.Open(sourcePath)
	if err != nil {
		return fmt.Errorf("open raw SQLite file: %w", err)
	}
	destination, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = source.Close()
		return fmt.Errorf("create raw SQLite copy: %w", err)
	}
	_, copyErr := io.Copy(destination, source)
	closeSourceErr := source.Close()
	syncErr := destination.Sync()
	closeDestinationErr := destination.Close()
	if copyErr != nil || closeSourceErr != nil || syncErr != nil || closeDestinationErr != nil {
		_ = os.Remove(destinationPath)
		return errors.Join(copyErr, closeSourceErr, syncErr, closeDestinationErr)
	}
	return nil
}

func removeCreatedFiles(paths []string) {
	for _, path := range paths {
		_ = os.Remove(path)
	}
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
