package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	backupCheckInterval = time.Hour
	backupMaxAge        = 24 * time.Hour
	backupCopies        = 14
	backupPrefix        = "kudoretro-"
	backupSuffix        = ".db"
)

var (
	errBackupWorkerStopped = errors.New("SQLite backup worker is stopped")
)

type BackupWorker struct {
	db     *sql.DB
	dir    string
	cancel context.CancelFunc
	done   chan struct{}
	now    func() time.Time
}

// StartBackupWorker создаёт каталог, при необходимости делает бэкап и запускает ежечасную проверку.
func StartBackupWorker(ctx context.Context, db *sql.DB, dir string) (*BackupWorker, error) {
	return startBackupWorker(ctx, db, dir, time.Now)
}

func startBackupWorker(ctx context.Context, db *sql.DB, dir string, now func() time.Time) (*BackupWorker, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create SQLite backup directory: %w", err)
	}
	if err := removeTemporaryBackups(dir); err != nil {
		slog.WarnContext(ctx, "Failed to remove stale SQLite backup files", "reason", err)
	}
	workerCtx, cancel := context.WithCancel(ctx)
	worker := &BackupWorker{db: db, dir: dir, cancel: cancel, done: make(chan struct{}), now: now}
	worker.runBackupIfDue(ctx)
	go worker.run(workerCtx)
	return worker, nil
}

func (worker *BackupWorker) run(ctx context.Context) {
	defer close(worker.done)
	ticker := time.NewTicker(backupCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			worker.runBackupIfDue(ctx)
		}
	}
}

// Shutdown останавливает проверки и ждёт завершения или отмены текущего бэкапа.
func (worker *BackupWorker) Shutdown(ctx context.Context) error {
	if worker == nil {
		return errBackupWorkerStopped
	}
	worker.cancel()
	select {
	case <-worker.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for SQLite backup worker: %w", ctx.Err())
	}
}

func (worker *BackupWorker) runBackupIfDue(ctx context.Context) {
	backups, err := listBackups(worker.dir)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to inspect SQLite backups", "reason", err)
		return
	}
	if len(backups) > 0 && worker.now().UTC().Sub(backups[len(backups)-1].timestamp) < backupMaxAge {
		return
	}
	if err := worker.createBackup(ctx); err != nil {
		slog.ErrorContext(ctx, "Failed to create SQLite backup", "reason", err)
	}
}

func (worker *BackupWorker) createBackup(ctx context.Context) error {
	stamp := worker.now().UTC()
	filename := backupPrefix + stamp.Format("20060102-150405") + backupSuffix
	finalPath := filepath.Join(worker.dir, filename)
	tempFile, err := os.CreateTemp(worker.dir, ".kudoretro-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary SQLite backup file: %w", err)
	}
	temporaryPath := tempFile.Name()
	if operationErr := tempFile.Close(); operationErr != nil {
		_ = os.Remove(temporaryPath)
		return fmt.Errorf("close temporary SQLite backup file: %w", operationErr)
	}
	if operationErr := os.Remove(temporaryPath); operationErr != nil {
		return fmt.Errorf("prepare temporary SQLite backup file: %w", operationErr)
	}
	defer func() {
		_ = os.Remove(temporaryPath)
	}()

	connection, err := worker.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("get SQLite connection for backup: %w", err)
	}
	query := "VACUUM INTO '" + strings.ReplaceAll(temporaryPath, "'", "''") + "'" //nolint:gosec // Апострофы в пути экранируются перед вставкой в литерал VACUUM INTO.
	_, vacuumErr := connection.ExecContext(ctx, query)
	closeErr := connection.Close()
	if vacuumErr != nil {
		return fmt.Errorf("run VACUUM INTO: %w", vacuumErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close SQLite backup connection: %w", closeErr)
	}
	if operationErr := os.Rename(temporaryPath, finalPath); operationErr != nil {
		return fmt.Errorf("publish SQLite backup: %w", operationErr)
	}
	info, err := os.Stat(finalPath)
	if err != nil {
		return fmt.Errorf("stat SQLite backup: %w", err)
	}
	if err := rotateBackups(worker.dir); err != nil {
		return fmt.Errorf("rotate SQLite backups: %w", err)
	}
	slog.InfoContext(ctx, "SQLite backup created", "file", filename, "size_bytes", info.Size())
	return nil
}

type backupFile struct {
	name      string
	timestamp time.Time
}

func listBackups(dir string) ([]backupFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read SQLite backup directory: %w", err)
	}
	backups := make([]backupFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, backupPrefix) || !strings.HasSuffix(name, backupSuffix) {
			continue
		}
		stamp := strings.TrimSuffix(strings.TrimPrefix(name, backupPrefix), backupSuffix)
		timestamp, err := time.Parse("20060102-150405", stamp)
		if err != nil {
			continue
		}
		backups = append(backups, backupFile{name: name, timestamp: timestamp.UTC()})
	}
	sort.Slice(backups, func(i, j int) bool {
		if backups[i].timestamp.Equal(backups[j].timestamp) {
			return backups[i].name < backups[j].name
		}
		return backups[i].timestamp.Before(backups[j].timestamp)
	})
	return backups, nil
}

func rotateBackups(dir string) error {
	backups, err := listBackups(dir)
	if err != nil {
		return err
	}
	for _, backup := range backups[:max(0, len(backups)-backupCopies)] {
		if err := os.Remove(filepath.Join(dir, backup.name)); err != nil {
			return fmt.Errorf("remove old SQLite backup %s: %w", backup.name, err)
		}
	}
	return nil
}

func removeTemporaryBackups(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read SQLite backup directory: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), ".kudoretro-") || !strings.HasSuffix(entry.Name(), ".tmp") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			return fmt.Errorf("remove stale temporary SQLite backup %s: %w", entry.Name(), err)
		}
	}
	return nil
}
