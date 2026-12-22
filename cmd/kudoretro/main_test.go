package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	"github.com/stretchr/testify/require"
)

func TestFreshDatabaseCanMigrateSeedAndStart(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fresh.db")
	backupPath := filepath.Join(t.TempDir(), "backups")
	listenConfig := net.ListenConfig{}
	listener, err := listenConfig.Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err, "reserve HTTP port")
	address := listener.Addr().String()
	require.NoError(t, listener.Close(), "release HTTP port")

	t.Setenv("DATABASE_PATH", databasePath)
	t.Setenv("BACKUP_DIR", backupPath)
	t.Setenv("COOKIE_SECRET", "fresh-database-test-secret-with-more-than-32-bytes")
	t.Setenv("BASE_URL", "http://"+address)
	t.Setenv("HTTP_ADDR", address)

	db, err := sqlite.Open(context.Background(), databasePath)
	require.NoError(t, err, "open empty database")
	require.NoError(t, sqlite.Migrate(context.Background(), db), "initialize empty database from migrations")
	require.NoError(t, db.Close(), "close migrated database")

	require.NoError(t, runCommand(context.Background(), []string{"team", "seed-demo", "--name", "Fresh Database", "--members", "2"}), "seed demo team")

	// В отдельном процессе проверяем запуск сервера и останавливаем его, не затрагивая тестовый процесс.
	processContext, cancelProcess := context.WithCancel(context.Background())
	server := exec.CommandContext(processContext, os.Args[0], "-test.run=^TestFreshDatabaseApplicationHelper$") // #nosec G204 G702 -- запускается только текущий бинарник тестов с фиксированным аргументом.
	server.Env = append(os.Environ(), "KUDORETRO_FRESH_DATABASE_HELPER=1")
	server.Stdout = io.Discard
	server.Stderr = io.Discard
	require.NoError(t, server.Start(), "start application")
	t.Cleanup(func() {
		defer cancelProcess()
		if server.ProcessState != nil && server.ProcessState.Exited() {
			return
		}
		if err := server.Process.Signal(syscall.SIGTERM); err != nil {
			t.Errorf("signal test application to stop: %v", err)
		}
		if err := server.Wait(); err != nil {
			t.Errorf("wait for test application shutdown: %v", err)
		}
	})

	client := &http.Client{Timeout: time.Second}
	require.Eventually(t, func() bool {
		requestURL := url.URL{Scheme: "http", Host: address, Path: "/login"}
		request, requestErr := http.NewRequestWithContext(context.Background(), http.MethodGet, requestURL.String(), http.NoBody)
		if requestErr != nil {
			return false
		}
		response, requestErr := client.Do(request)
		if requestErr != nil {
			return false
		}
		defer func() {
			if closeErr := response.Body.Close(); closeErr != nil {
				t.Errorf("close test application response: %v", closeErr)
			}
		}()
		return response.StatusCode == http.StatusOK
	}, 10*time.Second, 100*time.Millisecond, "fresh database app should serve the login page")
	require.NoError(t, server.Process.Signal(syscall.SIGTERM), "stop application")
	require.NoError(t, server.Wait(), "wait for application shutdown")
	cancelProcess()
}

func TestFreshDatabaseApplicationHelper(t *testing.T) {
	t.Parallel()
	if os.Getenv("KUDORETRO_FRESH_DATABASE_HELPER") != "1" {
		return
	}
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

//nolint:paralleltest // Тест временно перенаправляет общий stdout.
func TestVersionCommandPrintsBuildVersion(t *testing.T) {
	previousVersion := version
	version = "0.1.0-test"
	t.Cleanup(func() { version = previousVersion })

	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	previousStdout := os.Stdout
	os.Stdout = writer
	t.Cleanup(func() { os.Stdout = previousStdout })

	require.NoError(t, runCommand(context.Background(), []string{"version"}))
	require.NoError(t, writer.Close())
	os.Stdout = previousStdout
	output, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	require.Equal(t, "0.1.0-test\n", string(output))
}

func TestRestoreCommandExplainsThatServiceMustBeStopped(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "current.db")
	t.Setenv("DATABASE_PATH", databasePath)
	lock, err := sqlite.AcquireDatabaseLock(databasePath)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, lock.Close()) })

	err = runCommand(context.Background(), []string{"restore", filepath.Join(t.TempDir(), "backup.db")})
	require.Error(t, err)
	require.Contains(t, err.Error(), "stop the service", "error should tell the operator to stop the service")
}

func TestRestoreCommandPrintsSaveMethodAndPath(t *testing.T) {
	dir := t.TempDir()
	databasePath := filepath.Join(dir, "current.db")
	backupPath := filepath.Join(dir, "backup.db")
	createCommandTestDatabase(t, databasePath, "Current")
	createCommandTestDatabase(t, backupPath, "Backup")
	t.Setenv("DATABASE_PATH", databasePath)

	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	previousStdout := os.Stdout
	os.Stdout = writer
	operationErr := runCommand(context.Background(), []string{"restore", backupPath})
	require.NoError(t, writer.Close())
	os.Stdout = previousStdout
	require.NoError(t, operationErr)
	output, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	require.Contains(t, string(output), "SQLite VACUUM INTO")
	require.Contains(t, string(output), databasePath+".before-restore-")
}

func createCommandTestDatabase(t *testing.T, path, teamName string) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, path)
	require.NoError(t, err)
	require.NoError(t, sqlite.Migrate(ctx, db))
	_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, created_at) VALUES (?, ?, '2026-01-01T00:00:00Z')`, teamName, teamName)
	require.NoError(t, err)
	require.NoError(t, db.Close())
}
