package sqlite

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var (
	ErrDatabaseInUse = errors.New("database is used by another kudoretro process")
	errLockClosed    = errors.New("database lock is closed")
)

// DatabaseLock удерживает эксклюзивную блокировку рядом с файлом базы.
type DatabaseLock struct {
	file *os.File
}

// AcquireDatabaseLock немедленно завершается ошибкой, если другой процесс уже использует базу.
func AcquireDatabaseLock(databasePath string) (*DatabaseLock, error) {
	absolutePath, err := filepath.Abs(databasePath)
	if err != nil {
		return nil, fmt.Errorf("resolve database path for lock: %w", err)
	}
	if operationErr := os.MkdirAll(filepath.Dir(absolutePath), 0o750); operationErr != nil { //nolint:gosec // Путь базы задаёт администратор в конфигурации локального сервиса.
		return nil, fmt.Errorf("create database directory for lock: %w", operationErr)
	}
	file, err := os.OpenFile(absolutePath+".lock", os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // Путь базы задаёт администратор в конфигурации локального сервиса.
	if err != nil {
		return nil, fmt.Errorf("open database lock file: %w", err)
	}
	if err := lockDatabaseFile(file); err != nil {
		_ = file.Close()
		if errors.Is(err, errDatabaseLockBusy) {
			return nil, ErrDatabaseInUse
		}
		return nil, fmt.Errorf("lock database file: %w", err)
	}
	return &DatabaseLock{file: file}, nil
}

// Close освобождает блокировку и закрывает дескриптор файла.
func (lock *DatabaseLock) Close() error {
	if lock == nil || lock.file == nil {
		return errLockClosed
	}
	file := lock.file
	lock.file = nil
	unlockErr := unlockDatabaseFile(file)
	closeErr := file.Close()
	if unlockErr != nil {
		unlockErr = fmt.Errorf("unlock database file: %w", unlockErr)
	}
	if closeErr != nil {
		closeErr = fmt.Errorf("close database lock file: %w", closeErr)
	}
	return errors.Join(unlockErr, closeErr)
}
