package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsolidatedSchemaMatchesMigrationChain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	migrationDB := openTestDatabase(t, "migration-chain.db")
	provider, err := newMigrationProvider(migrationDB)
	require.NoError(t, err, "new migration provider")
	_, err = provider.Up(ctx)
	require.NoError(t, err, "apply migration chain")

	schemaDB := openTestDatabase(t, "consolidated-schema.db")
	require.NoError(t, Migrate(ctx, schemaDB), "initialize from schema.sql")

	fromMigrations, err := readNormalizedSchema(ctx, migrationDB)
	require.NoError(t, err, "read migration schema")
	fromSchema, err := readNormalizedSchema(ctx, schemaDB)
	require.NoError(t, err, "read consolidated schema")
	diff := cmp.Diff(fromMigrations, fromSchema)
	require.Empty(t, diff, "schema mismatch (-migration chain +schema.sql)")

	migrationVersions, err := readMigrationVersions(ctx, migrationDB)
	require.NoError(t, err, "read migration-chain Goose versions")
	schemaVersions, err := readMigrationVersions(ctx, schemaDB)
	require.NoError(t, err, "read bootstrap Goose versions")
	diff = cmp.Diff(migrationVersions, schemaVersions)
	require.Empty(t, diff, "Goose versions differ (-migration chain +schema.sql), ignoring timestamps")
}

func TestSchemaBootstrapMarksMigrationsAndIsIdempotent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openTestDatabase(t, "schema-bootstrap.db")
	provider, err := newMigrationProvider(db)
	require.NoError(t, err, "new migration provider")
	require.NoError(t, Migrate(ctx, db), "initialize from schema.sql")

	before, err := readMigrationVersions(ctx, db)
	require.NoError(t, err, "read migration versions")
	assert.Len(t, before, len(provider.ListSources())+1)
	for _, version := range before {
		assert.True(t, version.Applied, "Goose version %d should be marked applied", version.ID)
	}

	require.NoError(t, Migrate(ctx, db), "restart migration")
	after, err := readMigrationVersions(ctx, db)
	require.NoError(t, err, "read migration versions after restart")
	diff := cmp.Diff(before, after)
	require.Empty(t, diff, "restart changed Goose migration state (-before +after)")
}

func TestMemberTitleAboutMigrationPreservesExistingMembershipData(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openTestDatabase(t, "member-profile-migration.db")
	provider, err := newMigrationProvider(db)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 2)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
INSERT INTO teams (id, name, created_at) VALUES ('team', 'Team', '2026-01-01T00:00:00Z');
INSERT INTO accounts (id, email, key_salt, created_at) VALUES ('account', 'a@example.test', zeroblob(32), '2026-01-01T00:00:00Z');
INSERT INTO team_members (id, team_id, account_id, display_name, position, is_admin) VALUES ('member', 'team', 'account', 'Alex', 0, 1);`)
	require.NoError(t, err)
	_, err = provider.Up(ctx)
	require.NoError(t, err)
	var name, jobTitle, about string
	var admin int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT display_name, is_admin, job_title, about FROM team_members WHERE id = 'member'`).Scan(&name, &admin, &jobTitle, &about))
	assert.Equal(t, "Alex", name)
	assert.Equal(t, 1, admin)
	assert.Empty(t, jobTitle)
	assert.Empty(t, about)
}

func TestMemberConfluenceUserMigrationPreservesTeamAndMemberData(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openTestDatabase(t, "member-confluence-user-migration.db")
	provider, err := newMigrationProvider(db)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 5)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
INSERT INTO teams (id, name, created_at, confluence_mentions_enabled) VALUES ('team', 'Team', '2026-01-01T00:00:00Z', 1);
INSERT INTO accounts (id, email, key_salt, created_at) VALUES ('account', 'a@example.test', zeroblob(32), '2026-01-01T00:00:00Z');
INSERT INTO team_members (id, team_id, account_id, display_name, position, is_admin, job_title, about) VALUES ('member', 'team', 'account', 'Alex', 0, 1, 'Engineer', 'About Alex');`)
	require.NoError(t, err)
	_, err = provider.Up(ctx)
	require.NoError(t, err)
	var name, jobTitle, about, confluenceUser string
	var admin int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT display_name, is_admin, job_title, about, confluence_user FROM team_members WHERE id = 'member'`).Scan(&name, &admin, &jobTitle, &about, &confluenceUser))
	assert.Equal(t, "Alex", name)
	assert.Equal(t, 1, admin)
	assert.Equal(t, "Engineer", jobTitle)
	assert.Equal(t, "About Alex", about)
	assert.Empty(t, confluenceUser)
	var columnCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('teams') WHERE name = 'confluence_mentions_enabled'`).Scan(&columnCount))
	assert.Zero(t, columnCount)
}

func TestSchemaComparatorIgnoresColumnDDLOrder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	altered := openTestDatabase(t, "altered-column.db")
	_, err := altered.ExecContext(ctx, `CREATE TABLE sample (id TEXT PRIMARY KEY, tail TEXT)`)
	require.NoError(t, err, "create initial table")
	_, err = altered.ExecContext(ctx, `ALTER TABLE sample ADD COLUMN middle TEXT CHECK (middle <> 'bad')`)
	require.NoError(t, err, "add column")
	_, err = altered.ExecContext(ctx, `CREATE INDEX sample_middle_idx ON sample (middle)`)
	require.NoError(t, err, "create regular index on added column")
	_, err = altered.ExecContext(ctx, `CREATE UNIQUE INDEX sample_middle_unique_idx ON sample (middle)`)
	require.NoError(t, err, "create unique index on added column")

	declared := openTestDatabase(t, "declared-column.db")
	_, err = declared.ExecContext(ctx, `CREATE TABLE sample (id TEXT PRIMARY KEY, middle TEXT CHECK (middle <> 'bad'), tail TEXT)`)
	require.NoError(t, err, "create table with inline column")
	_, err = declared.ExecContext(ctx, `CREATE INDEX sample_middle_idx ON sample (middle)`)
	require.NoError(t, err, "create regular index on inline column")
	_, err = declared.ExecContext(ctx, `CREATE UNIQUE INDEX sample_middle_unique_idx ON sample (middle)`)
	require.NoError(t, err, "create unique index on inline column")

	alteredSchema, err := readNormalizedSchema(ctx, altered)
	require.NoError(t, err, "read altered schema")
	declaredSchema, err := readNormalizedSchema(ctx, declared)
	require.NoError(t, err, "read declared schema")
	diff := cmp.Diff(alteredSchema, declaredSchema)
	require.Empty(t, diff, "equivalent schemas differ (-ALTER TABLE +inline column)")
}

func TestSchemaComparatorIgnoresAutoIndexNames(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	first := openTestDatabase(t, "first-auto-index.db")
	_, err := first.ExecContext(ctx, `CREATE TABLE sample (a TEXT, b TEXT, UNIQUE (a), UNIQUE (b))`)
	require.NoError(t, err, "create first table")
	second := openTestDatabase(t, "second-auto-index.db")
	_, err = second.ExecContext(ctx, `CREATE TABLE sample (a TEXT, b TEXT, UNIQUE (b), UNIQUE (a))`)
	require.NoError(t, err, "create second table")

	firstSchema, err := readNormalizedSchema(ctx, first)
	require.NoError(t, err, "read first schema")
	secondSchema, err := readNormalizedSchema(ctx, second)
	require.NoError(t, err, "read second schema")
	diff := cmp.Diff(firstSchema, secondSchema)
	require.Empty(t, diff, "equivalent auto-index schemas differ (-first +second)")
}

func TestSchemaComparatorDetectsDifferentChecks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	first := openTestDatabase(t, "first-check.db")
	_, err := first.ExecContext(ctx, `CREATE TABLE sample (value TEXT CHECK (value <> 'bad'))`)
	require.NoError(t, err, "create first table")

	second := openTestDatabase(t, "second-check.db")
	_, err = second.ExecContext(ctx, `CREATE TABLE sample (value TEXT CHECK (value <> 'worse'))`)
	require.NoError(t, err, "create second table")

	firstSchema, err := readNormalizedSchema(ctx, first)
	require.NoError(t, err, "read first schema")
	secondSchema, err := readNormalizedSchema(ctx, second)
	require.NoError(t, err, "read second schema")
	diff := cmp.Diff(firstSchema, secondSchema)
	require.NotEmpty(t, diff, "schemas with different CHECK expressions compared equal")
	assert.Contains(t, diff, "bad")
	assert.Contains(t, diff, "worse")
}

func openTestDatabase(t *testing.T, name string) *sql.DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), name))
	require.NoError(t, err, "open test database")
	t.Cleanup(func() {
		assert.NoError(t, db.Close(), "close test database")
	})
	return db
}

type migrationVersion struct {
	ID      int64
	Applied bool
}

func readMigrationVersions(ctx context.Context, db *sql.DB) (versions []migrationVersion, returnErr error) {
	rows, err := db.QueryContext(ctx, `SELECT version_id, is_applied FROM goose_db_version ORDER BY version_id`)
	if err != nil {
		return nil, fmt.Errorf("query Goose version table: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close Goose version rows: %w", err))
		}
	}()

	for rows.Next() {
		var version migrationVersion
		if err := rows.Scan(&version.ID, &version.Applied); err != nil {
			return nil, fmt.Errorf("scan Goose version: %w", err)
		}
		versions = append(versions, version)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Goose versions: %w", err)
	}
	return versions, nil
}

type normalizedSchema struct {
	Tables []normalizedTable
}

type normalizedTable struct {
	Name         string
	Kind         string
	WithoutRowID bool
	Strict       bool
	Columns      []normalizedColumn
	Indexes      []normalizedIndex
	ForeignKeys  []normalizedForeignKey
	Checks       []string
}

type normalizedColumn struct {
	Name    string
	Type    string
	NotNull bool
	Default sql.NullString
	Primary int
	Hidden  int
}

type normalizedIndex struct {
	Name    string
	Unique  bool
	Origin  string
	Partial bool
	SQL     string
	Columns []normalizedIndexColumn
}

type normalizedIndexColumn struct {
	Sequence   int
	Name       sql.NullString
	Descending bool
	Collation  string
	Key        bool
}

type normalizedForeignKey struct {
	Table    string
	OnUpdate string
	OnDelete string
	Match    string
	Columns  []normalizedForeignKeyColumn
}

type normalizedForeignKeyColumn struct {
	Sequence int
	From     string
	To       string
}

type schemaMasterObject struct {
	Type  string
	Name  string
	Table string
	SQL   string
}

type tableListEntry struct {
	Kind         string
	WithoutRowID bool
	Strict       bool
}

func readNormalizedSchema(ctx context.Context, db *sql.DB) (schema normalizedSchema, returnErr error) {
	rows, err := db.QueryContext(ctx, `SELECT type, name, tbl_name, COALESCE(sql, '')
		FROM sqlite_master
		WHERE type IN ('table', 'index') AND tbl_name NOT LIKE 'sqlite_%'
		ORDER BY type, name`)
	if err != nil {
		return normalizedSchema{}, fmt.Errorf("read sqlite_master: %w", err)
	}
	defer func() {
		if operationErr := rows.Close(); operationErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close sqlite_master rows: %w", operationErr))
		}
	}()

	var objects []schemaMasterObject
	for rows.Next() {
		var object schemaMasterObject
		if operationErr := rows.Scan(&object.Type, &object.Name, &object.Table, &object.SQL); operationErr != nil {
			return normalizedSchema{}, fmt.Errorf("scan sqlite_master object: %w", operationErr)
		}
		objects = append(objects, object)
	}
	if operationErr := rows.Err(); operationErr != nil {
		return normalizedSchema{}, fmt.Errorf("iterate sqlite_master: %w", operationErr)
	}
	if shadowErr324 := rows.Close(); shadowErr324 != nil {
		return normalizedSchema{}, fmt.Errorf("close sqlite_master rows: %w", shadowErr324)
	}

	var tableNames []string
	masterSQL := make(map[string]string, len(objects))
	for _, object := range objects {
		masterSQL[object.Type+":"+object.Name] = object.SQL
		if object.Type == "table" {
			tableNames = append(tableNames, object.Name)
		}
	}
	sort.Strings(tableNames)

	tableList, err := readTableList(ctx, db)
	if err != nil {
		return normalizedSchema{}, err
	}

	schema = normalizedSchema{Tables: make([]normalizedTable, 0, len(tableNames))}
	for _, tableName := range tableNames {
		listEntry, ok := tableList[tableName]
		if !ok {
			return normalizedSchema{}, fmt.Errorf("table %q is missing from PRAGMA table_list", tableName)
		}
		table := normalizedTable{
			Name:         tableName,
			Kind:         listEntry.Kind,
			WithoutRowID: listEntry.WithoutRowID,
			Strict:       listEntry.Strict,
			Checks:       extractChecks(masterSQL["table:"+tableName]),
		}
		quotedTable := quoteIdentifier(tableName)
		if table.Columns, err = readTableXInfo(ctx, db, quotedTable); err != nil {
			return normalizedSchema{}, err
		}
		if table.Indexes, err = readIndexInfo(ctx, db, quotedTable, masterSQL); err != nil {
			return normalizedSchema{}, err
		}
		if table.ForeignKeys, err = readForeignKeyInfo(ctx, db, quotedTable); err != nil {
			return normalizedSchema{}, err
		}
		schema.Tables = append(schema.Tables, table)
	}
	return schema, nil
}

func readTableList(ctx context.Context, db *sql.DB) (entries map[string]tableListEntry, returnErr error) {
	rows, err := db.QueryContext(ctx, "PRAGMA table_list")
	if err != nil {
		return nil, fmt.Errorf("read table_list: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close table_list rows: %w", err))
		}
	}()

	entries = make(map[string]tableListEntry)
	for rows.Next() {
		var schemaName, tableName, kind string
		var columnCount int
		var entry tableListEntry
		if err := rows.Scan(&schemaName, &tableName, &kind, &columnCount, &entry.WithoutRowID, &entry.Strict); err != nil {
			return nil, fmt.Errorf("scan table_list: %w", err)
		}
		if schemaName == "main" {
			entry.Kind = kind
			entries[tableName] = entry
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate table_list: %w", err)
	}
	return entries, nil
}

func readTableXInfo(ctx context.Context, db *sql.DB, quotedTable string) (columns []normalizedColumn, returnErr error) {
	rows, err := db.QueryContext(ctx, "PRAGMA table_xinfo("+quotedTable+")")
	if err != nil {
		return nil, fmt.Errorf("read table_xinfo for %s: %w", quotedTable, err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close table_xinfo rows for %s: %w", quotedTable, err))
		}
	}()

	var columnRows []normalizedColumn
	for rows.Next() {
		var sequence int
		var column normalizedColumn
		if err := rows.Scan(&sequence, &column.Name, &column.Type, &column.NotNull, &column.Default, &column.Primary, &column.Hidden); err != nil {
			return nil, fmt.Errorf("scan table_xinfo for %s: %w", quotedTable, err)
		}
		columnRows = append(columnRows, column)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate table_xinfo for %s: %w", quotedTable, err)
	}
	sort.Slice(columnRows, func(i, j int) bool { return columnRows[i].Name < columnRows[j].Name })
	return columnRows, nil
}

func readIndexInfo(ctx context.Context, db *sql.DB, quotedTable string, masterSQL map[string]string) (indexes []normalizedIndex, returnErr error) {
	rows, err := db.QueryContext(ctx, "PRAGMA index_list("+quotedTable+")")
	if err != nil {
		return nil, fmt.Errorf("read index_list for %s: %w", quotedTable, err)
	}
	defer func() {
		if operationErr := rows.Close(); operationErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close index_list rows for %s: %w", quotedTable, operationErr))
		}
	}()

	var indexRows []normalizedIndex
	for rows.Next() {
		var index normalizedIndex
		var sequence int
		if operationErr := rows.Scan(&sequence, &index.Name, &index.Unique, &index.Origin, &index.Partial); operationErr != nil {
			return nil, fmt.Errorf("scan index_list for %s: %w", quotedTable, operationErr)
		}
		indexName := index.Name
		if index.Origin != "c" {
			index.Name = ""
		}
		if index.Partial {
			index.SQL = normalizeSQL(masterSQL["index:"+indexName])
		}
		indexRows = append(indexRows, index)
	}
	if operationErr := rows.Err(); operationErr != nil {
		return nil, fmt.Errorf("iterate index_list for %s: %w", quotedTable, operationErr)
	}
	if shadowErr458 := rows.Close(); shadowErr458 != nil {
		return nil, fmt.Errorf("close index_list for %s: %w", quotedTable, shadowErr458)
	}
	for i := range indexRows {
		if indexRows[i].Columns, err = readIndexXInfo(ctx, db, indexRows[i].Name); err != nil {
			return nil, err
		}
	}
	sort.Slice(indexRows, func(i, j int) bool {
		return normalizedIndexSortKey(&indexRows[i]) < normalizedIndexSortKey(&indexRows[j])
	})
	return indexRows, nil
}

func readIndexXInfo(ctx context.Context, db *sql.DB, indexName string) (columns []normalizedIndexColumn, returnErr error) {
	rows, err := db.QueryContext(ctx, "PRAGMA index_xinfo("+quoteIdentifier(indexName)+")")
	if err != nil {
		return nil, fmt.Errorf("read index_xinfo for %s: %w", indexName, err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close index_xinfo rows for %s: %w", indexName, err))
		}
	}()

	var columnRows []normalizedIndexColumn
	for rows.Next() {
		var sequence, ignoredColumnID int
		var column normalizedIndexColumn
		if err := rows.Scan(&sequence, &ignoredColumnID, &column.Name, &column.Descending, &column.Collation, &column.Key); err != nil {
			return nil, fmt.Errorf("scan index_xinfo for %s: %w", indexName, err)
		}
		column.Sequence = sequence
		columnRows = append(columnRows, column)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate index_xinfo for %s: %w", indexName, err)
	}
	return columnRows, nil
}

func normalizedIndexSortKey(index *normalizedIndex) string {
	var key strings.Builder
	fmt.Fprintf(&key, "%t\x00%s\x00%s\x00%t\x00%s", index.Unique, index.Origin, index.Name, index.Partial, index.SQL)
	for _, column := range index.Columns {
		fmt.Fprintf(&key, "\x00%d\x00%s\x00%t\x00%s\x00%t", column.Sequence, column.Name.String, column.Descending, column.Collation, column.Key)
	}
	return key.String()
}

func readForeignKeyInfo(ctx context.Context, db *sql.DB, quotedTable string) (foreignKeys []normalizedForeignKey, returnErr error) {
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_list("+quotedTable+")")
	if err != nil {
		return nil, fmt.Errorf("read foreign_key_list for %s: %w", quotedTable, err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close foreign_key_list rows for %s: %w", quotedTable, err))
		}
	}()

	byID := make(map[int]*normalizedForeignKey)
	for rows.Next() {
		var id int
		var column normalizedForeignKeyColumn
		var foreignKey normalizedForeignKey
		if err := rows.Scan(&id, &column.Sequence, &foreignKey.Table, &column.From, &column.To, &foreignKey.OnUpdate, &foreignKey.OnDelete, &foreignKey.Match); err != nil {
			return nil, fmt.Errorf("scan foreign_key_list for %s: %w", quotedTable, err)
		}
		entry, ok := byID[id]
		if !ok {
			entry = &foreignKey
			byID[id] = entry
		}
		entry.Columns = append(entry.Columns, column)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate foreign_key_list for %s: %w", quotedTable, err)
	}

	foreignKeys = make([]normalizedForeignKey, 0, len(byID))
	for _, foreignKey := range byID {
		sort.Slice(foreignKey.Columns, func(i, j int) bool { return foreignKey.Columns[i].Sequence < foreignKey.Columns[j].Sequence })
		foreignKeys = append(foreignKeys, *foreignKey)
	}
	sort.Slice(foreignKeys, func(i, j int) bool {
		return foreignKeySortKey(&foreignKeys[i]) < foreignKeySortKey(&foreignKeys[j])
	})
	return foreignKeys, nil
}

func foreignKeySortKey(foreignKey *normalizedForeignKey) string {
	var key strings.Builder
	fmt.Fprintf(&key, "%s\x00%s\x00%s\x00%s", foreignKey.Table, foreignKey.OnUpdate, foreignKey.OnDelete, foreignKey.Match)
	for _, column := range foreignKey.Columns {
		fmt.Fprintf(&key, "\x00%d\x00%s\x00%s", column.Sequence, column.From, column.To)
	}
	return key.String()
}

func extractChecks(statement string) []string {
	var checks []string
	for offset := 0; offset < len(statement); {
		keywordStart := findKeyword(statement, offset, "CHECK")
		if keywordStart < 0 {
			break
		}
		expressionStart := keywordStart + len("CHECK")
		for expressionStart < len(statement) && isSQLWhitespace(statement[expressionStart]) {
			expressionStart++
		}
		if expressionStart >= len(statement) || statement[expressionStart] != '(' {
			offset = expressionStart
			continue
		}
		expressionEnd, ok := findBalancedParenthesis(statement, expressionStart)
		if !ok {
			break
		}
		checks = append(checks, normalizeSQL(statement[expressionStart+1:expressionEnd-1]))
		offset = expressionEnd
	}
	sort.Strings(checks)
	return checks
}

func findKeyword(statement string, offset int, keyword string) int {
	for i := offset; i < len(statement); {
		if next, ok := skipSQLComment(statement, i); ok {
			i = next
			continue
		}
		if next, ok := skipQuotedSQL(statement, i); ok {
			i = next
			continue
		}
		if !isSQLIdentifierByte(statement[i]) {
			i++
			continue
		}
		start := i
		for i < len(statement) && isSQLIdentifierByte(statement[i]) {
			i++
		}
		if strings.EqualFold(statement[start:i], keyword) {
			return start
		}
	}
	return -1
}

func findBalancedParenthesis(statement string, start int) (int, bool) {
	depth := 0
	for i := start; i < len(statement); {
		if next, ok := skipSQLComment(statement, i); ok {
			i = next
			continue
		}
		if next, ok := skipQuotedSQL(statement, i); ok {
			i = next
			continue
		}
		switch statement[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
		i++
	}
	return 0, false
}

func skipQuotedSQL(statement string, start int) (int, bool) {
	if start >= len(statement) {
		return start, false
	}
	closing := statement[start]
	switch closing {
	case '\'', '"', '`':
	case '[':
		closing = ']'
	default:
		return start, false
	}
	for i := start + 1; i < len(statement); i++ {
		if statement[i] == closing {
			if i+1 < len(statement) && statement[i+1] == closing {
				i++
				continue
			}
			return i + 1, true
		}
	}
	return len(statement), true
}

func skipSQLComment(statement string, start int) (int, bool) {
	if start+1 >= len(statement) {
		return start, false
	}
	if statement[start] == '-' && statement[start+1] == '-' {
		end := strings.IndexByte(statement[start+2:], '\n')
		if end < 0 {
			return len(statement), true
		}
		return start + 2 + end + 1, true
	}
	if statement[start] == '/' && statement[start+1] == '*' {
		end := strings.Index(statement[start+2:], "*/")
		if end < 0 {
			return len(statement), true
		}
		return start + 2 + end + 2, true
	}
	return start, false
}

func isSQLWhitespace(value byte) bool {
	return value == ' ' || value == '\t' || value == '\n' || value == '\r' || value == '\f'
}

func isSQLIdentifierByte(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z' || value >= '0' && value <= '9' || value == '_' || value == '$' || value >= 0x80
}

func normalizeSQL(statement string) string {
	var normalized strings.Builder
	var quote byte
	pendingSpace := false
	for i := 0; i < len(statement); i++ {
		value := statement[i]
		if quote != 0 {
			normalized.WriteByte(value)
			if value == quote {
				if i+1 < len(statement) && statement[i+1] == quote {
					normalized.WriteByte(statement[i+1])
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		if isSQLWhitespace(value) {
			pendingSpace = true
			continue
		}
		if pendingSpace && normalized.Len() > 0 {
			normalized.WriteByte(' ')
		}
		pendingSpace = false
		switch {
		case value == '[':
			quote = ']'
		case value == '\'' || value == '"' || value == '`':
			quote = value
		case value >= 'a' && value <= 'z':
			value -= 'a' - 'A'
		}
		normalized.WriteByte(value)
	}
	return strings.TrimSpace(normalized.String())
}

func quoteIdentifier(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}
