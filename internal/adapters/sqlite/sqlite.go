package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/pressly/goose/v3"
	goosedb "github.com/pressly/goose/v3/database"
)

var (
	//go:embed migrations/*.sql schema/schema.sql
	embeddedFiles              embed.FS
	ErrIntegrityCheckFailed    = errors.New("SQLite integrity check failed")
	ErrPreReleaseDatabase      = errors.New("database was created by a pre-v0.1.0 test build; recreate it, data cannot be migrated")
	ErrUnfinishedRetroConflict = errors.New("multiple unfinished retrospectives exist for a team")
)

// Open открывает SQLite с WAL, внешними ключами и ограничением на соединения.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	if operationErr := os.MkdirAll(filepath.Dir(absolutePath), 0o750); operationErr != nil {
		return nil, fmt.Errorf("create database directory: %w", operationErr)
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

// integrityCheck возвращает первые результаты integrity_check. Проверка выполняется до миграций.
func integrityCheck(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return nil, fmt.Errorf("run SQLite integrity_check: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	var findings []string
	for rows.Next() {
		var finding string
		if err := rows.Scan(&finding); err != nil {
			return nil, fmt.Errorf("read SQLite integrity_check result: %w", err)
		}
		findings = append(findings, finding)
		if len(findings) == 10 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate SQLite integrity_check results: %w", err)
	}
	return findings, nil
}

// VerifyIntegrity возвращает ошибку с первыми результатами проверки, если база повреждена.
func VerifyIntegrity(ctx context.Context, db *sql.DB) error {
	findings, err := integrityCheck(ctx, db)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrIntegrityCheckFailed, err)
	}
	if len(findings) == 1 && findings[0] == "ok" {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrIntegrityCheckFailed, strings.Join(findings, "; "))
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
	if !pristine {
		if err := verifySchemaRelease(ctx, db); err != nil {
			return err
		}
		if err := checkUnfinishedRetroConflicts(ctx, db); err != nil {
			return err
		}
	}
	if pristine {
		if err := initializeFromSchema(ctx, db, provider); err != nil {
			return fmt.Errorf("initialize SQLite schema: %w", err)
		}
	} else if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply SQLite migrations: %w", err)
	}

	if err := verifySchemaRelease(ctx, db); err != nil {
		return err
	}
	return nil
}

func checkUnfinishedRetroConflicts(ctx context.Context, db *sql.DB) error {
	var hasRetrospectives bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='retrospectives')`).Scan(&hasRetrospectives); err != nil {
		return fmt.Errorf("check retrospective table before migrations: %w", err)
	}
	if !hasRetrospectives {
		return nil
	}
	rows, err := db.QueryContext(ctx, `SELECT t.name, count(*)
		FROM retrospectives r JOIN teams t ON t.id=r.team_id
		WHERE r.phase <> 'results'
		GROUP BY r.team_id HAVING count(*) > 1
		ORDER BY t.name, t.id`)
	if err != nil {
		return fmt.Errorf("check unfinished retrospective conflicts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var conflicts []string
	for rows.Next() {
		var teamName string
		var count int
		if err := rows.Scan(&teamName, &count); err != nil {
			return fmt.Errorf("read unfinished retrospective conflict: %w", err)
		}
		conflicts = append(conflicts, fmt.Sprintf("%s: %d retrospectives", teamName, count))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate unfinished retrospective conflicts: %w", err)
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("%w: %s. Finish or safely resolve the extra retrospectives before upgrading; the migration does not change them", ErrUnfinishedRetroConflict, strings.Join(conflicts, "; "))
	}
	return nil
}

func verifySchemaRelease(ctx context.Context, db *sql.DB) error {
	var hasReleaseTable bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'schema_release')`).Scan(&hasReleaseTable); err != nil {
		return fmt.Errorf("check database schema release marker: %w", err)
	}
	if !hasReleaseTable {
		return fmt.Errorf("%w: база создана тестовой сборкой до v0.1.0, её нужно пересоздать, данные не переносятся", ErrPreReleaseDatabase)
	}
	var rowCount int
	var version string
	if err := db.QueryRowContext(ctx, `SELECT count(*), COALESCE(max(version), '') FROM schema_release`).Scan(&rowCount, &version); err != nil {
		return fmt.Errorf("read database schema release marker: %w", err)
	}
	if rowCount != 1 || version != "v0.1.0" {
		return fmt.Errorf("%w: база создана тестовой сборкой до v0.1.0, её нужно пересоздать, данные не переносятся", ErrPreReleaseDatabase)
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
		return false, fmt.Errorf("check user tables: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'goose_db_version'
	)`).Scan(&hasVersionTable); err != nil {
		return false, fmt.Errorf("check goose version table: %w", err)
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

	if _, operationErr := tx.ExecContext(ctx, string(schema)); operationErr != nil {
		return fmt.Errorf("execute consolidated schema: %w", operationErr)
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
