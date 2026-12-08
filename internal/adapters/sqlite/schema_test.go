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
	ctx := context.Background()
	migrationDB := openTestDatabase(t, "migration-chain.db")
	provider, err := newMigrationProvider(migrationDB)
	if err != nil {
		require.FailNowf(t, "newMigrationProvider() error = %v", "", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		require.FailNowf(t, "apply migration chain: %v", "", err)
	}

	schemaDB := openTestDatabase(t, "consolidated-schema.db")
	if err := Migrate(ctx, schemaDB); err != nil {
		require.FailNowf(t, "initialize from schema.sql: %v", "", err)
	}

	fromMigrations, err := readNormalizedSchema(ctx, migrationDB)
	if err != nil {
		require.FailNowf(t, "read migration schema: %v", "", err)
	}
	fromSchema, err := readNormalizedSchema(ctx, schemaDB)
	if err != nil {
		require.FailNowf(t, "read consolidated schema: %v", "", err)
	}
	if diff := cmp.Diff(fromMigrations, fromSchema); diff != "" {
		require.FailNowf(t, "schema mismatch (-migration chain +schema.sql):\n%s", "", diff)
	}

	migrationVersions, err := readMigrationVersions(ctx, migrationDB)
	if err != nil {
		require.FailNowf(t, "read migration-chain Goose versions: %v", "", err)
	}
	schemaVersions, err := readMigrationVersions(ctx, schemaDB)
	if err != nil {
		require.FailNowf(t, "read bootstrap Goose versions: %v", "", err)
	}
	if diff := cmp.Diff(migrationVersions, schemaVersions); diff != "" {
		require.FailNowf(t, "Goose versions differ (-migration chain +schema.sql), ignoring timestamps:\n%s", "", diff)
	}
}

func TestSchemaBootstrapMarksMigrationsAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	db := openTestDatabase(t, "schema-bootstrap.db")
	provider, err := newMigrationProvider(db)
	if err != nil {
		require.FailNowf(t, "newMigrationProvider() error = %v", "", err)
	}
	if err := Migrate(ctx, db); err != nil {
		require.FailNowf(t, "initialize from schema.sql: %v", "", err)
	}

	before, err := readMigrationVersions(ctx, db)
	if err != nil {
		require.FailNowf(t, "read migration versions: %v", "", err)
	}
	if want := len(provider.ListSources()) + 1; len(before) != want {
		require.FailNowf(t, "recorded %d Goose versions, want %d including baseline version", "", len(before), want)
	}
	for _, version := range before {
		if !version.Applied {
			assert.Failf(t, "Goose version %d was not marked applied", "", version.ID)
		}
	}

	if err := Migrate(ctx, db); err != nil {
		require.FailNowf(t, "restart migration: %v", "", err)
	}
	after, err := readMigrationVersions(ctx, db)
	if err != nil {
		require.FailNowf(t, "read migration versions after restart: %v", "", err)
	}
	if diff := cmp.Diff(before, after); diff != "" {
		require.FailNowf(t, "restart changed Goose migration state (-before +after):\n%s", "", diff)
	}
}

func TestSchemaComparatorIgnoresColumnDDLOrder(t *testing.T) {
	ctx := context.Background()
	altered := openTestDatabase(t, "altered-column.db")
	if _, err := altered.ExecContext(ctx, `CREATE TABLE sample (id TEXT PRIMARY KEY, tail TEXT)`); err != nil {
		require.FailNowf(t, "create initial table: %v", "", err)
	}
	if _, err := altered.ExecContext(ctx, `ALTER TABLE sample ADD COLUMN middle TEXT CHECK (middle <> 'bad')`); err != nil {
		require.FailNowf(t, "add column: %v", "", err)
	}
	if _, err := altered.ExecContext(ctx, `CREATE INDEX sample_middle_idx ON sample (middle)`); err != nil {
		require.FailNowf(t, "create regular index on added column: %v", "", err)
	}
	if _, err := altered.ExecContext(ctx, `CREATE UNIQUE INDEX sample_middle_unique_idx ON sample (middle)`); err != nil {
		require.FailNowf(t, "create unique index on added column: %v", "", err)
	}

	declared := openTestDatabase(t, "declared-column.db")
	if _, err := declared.ExecContext(ctx, `CREATE TABLE sample (id TEXT PRIMARY KEY, middle TEXT CHECK (middle <> 'bad'), tail TEXT)`); err != nil {
		require.FailNowf(t, "create table with inline column: %v", "", err)
	}
	if _, err := declared.ExecContext(ctx, `CREATE INDEX sample_middle_idx ON sample (middle)`); err != nil {
		require.FailNowf(t, "create regular index on inline column: %v", "", err)
	}
	if _, err := declared.ExecContext(ctx, `CREATE UNIQUE INDEX sample_middle_unique_idx ON sample (middle)`); err != nil {
		require.FailNowf(t, "create unique index on inline column: %v", "", err)
	}

	alteredSchema, err := readNormalizedSchema(ctx, altered)
	if err != nil {
		require.FailNowf(t, "read altered schema: %v", "", err)
	}
	declaredSchema, err := readNormalizedSchema(ctx, declared)
	if err != nil {
		require.FailNowf(t, "read declared schema: %v", "", err)
	}
	if diff := cmp.Diff(alteredSchema, declaredSchema); diff != "" {
		require.FailNowf(t, "equivalent schemas differ (-ALTER TABLE +inline column):\n%s", "", diff)
	}
}

func TestSchemaComparatorIgnoresAutoIndexNames(t *testing.T) {
	ctx := context.Background()
	first := openTestDatabase(t, "first-auto-index.db")
	if _, err := first.ExecContext(ctx, `CREATE TABLE sample (a TEXT, b TEXT, UNIQUE (a), UNIQUE (b))`); err != nil {
		require.FailNowf(t, "create first table: %v", "", err)
	}
	second := openTestDatabase(t, "second-auto-index.db")
	if _, err := second.ExecContext(ctx, `CREATE TABLE sample (a TEXT, b TEXT, UNIQUE (b), UNIQUE (a))`); err != nil {
		require.FailNowf(t, "create second table: %v", "", err)
	}

	firstSchema, err := readNormalizedSchema(ctx, first)
	if err != nil {
		require.FailNowf(t, "read first schema: %v", "", err)
	}
	secondSchema, err := readNormalizedSchema(ctx, second)
	if err != nil {
		require.FailNowf(t, "read second schema: %v", "", err)
	}
	if diff := cmp.Diff(firstSchema, secondSchema); diff != "" {
		require.FailNowf(t, "equivalent auto-index schemas differ (-first +second):\n%s", "", diff)
	}
}

func TestSchemaComparatorDetectsDifferentChecks(t *testing.T) {
	ctx := context.Background()
	first := openTestDatabase(t, "first-check.db")
	if _, err := first.ExecContext(ctx, `CREATE TABLE sample (value TEXT CHECK (value <> 'bad'))`); err != nil {
		require.FailNowf(t, "create first table: %v", "", err)
	}

	second := openTestDatabase(t, "second-check.db")
	if _, err := second.ExecContext(ctx, `CREATE TABLE sample (value TEXT CHECK (value <> 'worse'))`); err != nil {
		require.FailNowf(t, "create second table: %v", "", err)
	}

	firstSchema, err := readNormalizedSchema(ctx, first)
	if err != nil {
		require.FailNowf(t, "read first schema: %v", "", err)
	}
	secondSchema, err := readNormalizedSchema(ctx, second)
	if err != nil {
		require.FailNowf(t, "read second schema: %v", "", err)
	}
	diff := cmp.Diff(firstSchema, secondSchema)
	if diff == "" {
		require.FailNow(t, "schemas with different CHECK expressions compared equal")
	}
	if !strings.Contains(diff, "bad") || !strings.Contains(diff, "worse") {
		require.FailNowf(t, "CHECK mismatch diff is not clear:\n%s", "", diff)
	}
}

func openTestDatabase(t *testing.T, name string) *sql.DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), name))
	if err != nil {
		require.FailNowf(t, "Open() error = %v", "", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			assert.Failf(t, "Close() error = %v", "", err)
		}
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
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close sqlite_master rows: %w", err))
		}
	}()

	var objects []schemaMasterObject
	for rows.Next() {
		var object schemaMasterObject
		if err := rows.Scan(&object.Type, &object.Name, &object.Table, &object.SQL); err != nil {
			return normalizedSchema{}, fmt.Errorf("scan sqlite_master object: %w", err)
		}
		objects = append(objects, object)
	}
	if err := rows.Err(); err != nil {
		return normalizedSchema{}, fmt.Errorf("iterate sqlite_master: %w", err)
	}
	if err := rows.Close(); err != nil {
		return normalizedSchema{}, fmt.Errorf("close sqlite_master rows: %w", err)
	}

	var tableNames []string
	masterSQL := make(map[string]string, len(objects))
	for _, object := range objects {
		masterSQL[object.Type+":"+object.Name] = object.SQL
		switch object.Type {
		case "table":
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
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close index_list rows for %s: %w", quotedTable, err))
		}
	}()

	var indexRows []normalizedIndex
	for rows.Next() {
		var index normalizedIndex
		var sequence int
		if err := rows.Scan(&sequence, &index.Name, &index.Unique, &index.Origin, &index.Partial); err != nil {
			return nil, fmt.Errorf("scan index_list for %s: %w", quotedTable, err)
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
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate index_list for %s: %w", quotedTable, err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close index_list for %s: %w", quotedTable, err)
	}
	for i := range indexRows {
		if indexRows[i].Columns, err = readIndexXInfo(ctx, db, indexRows[i].Name); err != nil {
			return nil, err
		}
	}
	sort.Slice(indexRows, func(i, j int) bool {
		return normalizedIndexSortKey(indexRows[i]) < normalizedIndexSortKey(indexRows[j])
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

func normalizedIndexSortKey(index normalizedIndex) string {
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
		return foreignKeySortKey(foreignKeys[i]) < foreignKeySortKey(foreignKeys[j])
	})
	return foreignKeys, nil
}

func foreignKeySortKey(foreignKey normalizedForeignKey) string {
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
		if value == '[' {
			quote = ']'
		} else if value == '\'' || value == '"' || value == '`' {
			quote = value
		} else if value >= 'a' && value <= 'z' {
			value -= 'a' - 'A'
		}
		normalized.WriteByte(value)
	}
	return strings.TrimSpace(normalized.String())
}

func quoteIdentifier(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}
