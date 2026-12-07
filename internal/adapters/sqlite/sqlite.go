package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"github.com/pressly/goose/v3"
	goosedb "github.com/pressly/goose/v3/database"
)

var (
	//go:embed migrations/*.sql schema/schema.sql
	embeddedFiles embed.FS
)

// Open открывает SQLite с WAL, внешними ключами и ограничением на соединения.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(absolutePath), 0o750); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	databaseURL := url.URL{Scheme: "file", Path: absolutePath}
	query := databaseURL.Query()
	query.Set("_pragma", "journal_mode(WAL)")
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "busy_timeout(5000)")
	query.Set("mode", "rwc")
	databaseURL.RawQuery = query.Encode()

	db, err := sql.Open("sqlite", databaseURL.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite database: %w", err)
	}
	db.SetMaxOpenConns(1)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping SQLite database: %w", err)
	}
	return db, nil
}

// Migrate инициализирует пустую базу из актуальной схемы или докатывает миграции.
func Migrate(ctx context.Context, db *sql.DB) error {
	provider, err := newMigrationProvider(db)
	if err != nil {
		return err
	}

	pristine, err := isPristineDatabase(ctx, db)
	if err != nil {
		return fmt.Errorf("inspect SQLite database: %w", err)
	}
	if pristine {
		if err := initializeFromSchema(ctx, db, provider); err != nil {
			return fmt.Errorf("initialize SQLite schema: %w", err)
		}
		return nil
	}

	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply SQLite migrations: %w", err)
	}
	return nil
}

func newMigrationProvider(db *sql.DB) (*goose.Provider, error) {
	migrations, err := fs.Sub(embeddedFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("open embedded migrations: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrations)
	if err != nil {
		return nil, fmt.Errorf("create migration provider: %w", err)
	}
	return provider, nil
}

func isPristineDatabase(ctx context.Context, db *sql.DB) (bool, error) {
	var hasUserTables, hasVersionTable bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name <> 'goose_db_version'
	)`).Scan(&hasUserTables); err != nil {
		return false, err
	}
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'goose_db_version'
	)`).Scan(&hasVersionTable); err != nil {
		return false, err
	}
	return !hasUserTables && !hasVersionTable, nil
}

func initializeFromSchema(ctx context.Context, db *sql.DB, provider *goose.Provider) error {
	schema, err := embeddedFiles.ReadFile("schema/schema.sql")
	if err != nil {
		return fmt.Errorf("read embedded schema: %w", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if _, err := tx.ExecContext(ctx, string(schema)); err != nil {
		return fmt.Errorf("execute consolidated schema: %w", err)
	}
	versionStore, err := goosedb.NewStore(goose.DialectSQLite3, goose.DefaultTablename)
	if err != nil {
		return fmt.Errorf("create Goose version store: %w", err)
	}
	if err := versionStore.CreateVersionTable(ctx, tx); err != nil {
		return fmt.Errorf("create Goose version table: %w", err)
	}
	if err := versionStore.Insert(ctx, tx, goosedb.InsertRequest{Version: 0}); err != nil {
		return fmt.Errorf("record initial Goose version: %w", err)
	}
	for _, source := range provider.ListSources() {
		if err := versionStore.Insert(ctx, tx, goosedb.InsertRequest{Version: source.Version}); err != nil {
			return fmt.Errorf("record Goose migration %d: %w", source.Version, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema transaction: %w", err)
	}
	return nil
}
