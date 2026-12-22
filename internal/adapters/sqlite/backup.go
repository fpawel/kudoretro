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
	"sync"
	"time"
)

const (
	// BackupCheckInterval задаёт период проверки необходимости нового бэкапа.
	BackupCheckInterval = time.Hour
	backupMaxAge        = 24 * time.Hour
	backupCopies        = 14
	backupPrefix        = "kudoretro-"
	backupSuffix        = ".db"
)

var (
	errBackupWorkerInvalidConfig = errors.New("SQLite backup worker configuration is invalid")
	errBackupWorkerAlreadyRun    = errors.New("SQLite backup worker has already run")
)

type BackupWorker struct {
	db            *sql.DB
	dir           string
	interval      time.Duration
	now           func() time.Time
	mu            sync.Mutex
	cancel        context.CancelFunc
	done          chan struct{}
	runStarted    bool
	stopRequested bool
}

// NewBackupWorker создаёт компонент фонового резервного копирования без запуска работы.
func NewBackupWorker(db *sql.DB, dir string, interval time.Duration, now func() time.Time) *BackupWorker {
	return &BackupWorker{db: db, dir: dir, interval: interval, now: now, done: make(chan struct{})}
}

// Name возвращает имя компонента резервного копирования.
func (*BackupWorker) Name() string { return "sqlite_backup" }

// Run выполняет стартовый бэкап и затем проверяет срок его актуальности по таймеру.
func (worker *BackupWorker) Run(ctx context.Context) error {
	worker.mu.Lock()
	if worker.runStarted {
		worker.mu.Unlock()
		return errBackupWorkerAlreadyRun
	}
	worker.runStarted = true
	if worker.stopRequested {
		worker.mu.Unlock()
		close(worker.done)
		return nil
	}
	workerCtx, cancel := context.WithCancel(ctx)
	worker.cancel = cancel
	worker.mu.Unlock()
	defer close(worker.done)

	if worker.interval <= 0 || worker.now == nil || worker.db == nil {
		return errBackupWorkerInvalidConfig
	}
	if err := os.MkdirAll(worker.dir, 0o750); err != nil {
		return fmt.Errorf("create SQLite backup directory: %w", err)
	}
	if cleanupErr := removeTemporaryBackups(worker.dir); cleanupErr != nil {
		slog.WarnContext(ctx, "Failed to remove stale SQLite backup files", "reason", cleanupErr)
	}
	worker.runBackupIfDue(workerCtx)
	ticker := time.NewTicker(worker.interval)
	defer ticker.Stop()
	for {
		select {
		case <-workerCtx.Done():
			return nil
		case <-ticker.C:
			worker.runBackupIfDue(workerCtx)
		}
	}
}

// Stop отменяет фоновый цикл и ждёт завершения текущего бэкапа.
func (worker *BackupWorker) Stop(ctx context.Context) error {
	worker.mu.Lock()
	worker.stopRequested = true
	cancel := worker.cancel
	runStarted := worker.runStarted
	worker.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	if !runStarted {
		return nil
	}
	select {
	case <-worker.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for SQLite backup worker: %w", ctx.Err())
	}
}

func (worker *BackupWorker) runBackupIfDue(ctx context.Context) {
	if err := os.MkdirAll(worker.dir, 0o750); err != nil {
		slog.ErrorContext(ctx, "Failed to create SQLite backup directory", "reason", err)
		return
	}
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

func writeDatabaseSnapshot(ctx context.Context, sourcePath, destinationPath string) error {
	db, err := openReadOnly(ctx, sourcePath)
	if err != nil {
		return err
	}
	if verifyErr := VerifyIntegrity(ctx, db); verifyErr != nil {
		closeErr := db.Close()
		return errors.Join(fmt.Errorf("verify current database before snapshot: %w", verifyErr), closeErr)
	}
	connection, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return fmt.Errorf("get current database connection: %w", err)
	}
	//nolint:gosec // VACUUM INTO не принимает параметр, путь экранируется для SQL-литерала.
	query := "VACUUM INTO '" + strings.ReplaceAll(filepath.ToSlash(destinationPath), "'", "''") + "'"
	_, snapshotErr := connection.ExecContext(ctx, query)
	closeConnectionErr := connection.Close()
	closeDBErr := db.Close()
	if snapshotErr != nil || closeConnectionErr != nil || closeDBErr != nil {
		_ = os.Remove(destinationPath)
		return fmt.Errorf("snapshot current database: %w", errors.Join(snapshotErr, closeConnectionErr, closeDBErr))
	}
	if err := os.Chmod(destinationPath, 0o600); err != nil {
		_ = os.Remove(destinationPath)
		return fmt.Errorf("protect current database snapshot: %w", err)
	}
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
