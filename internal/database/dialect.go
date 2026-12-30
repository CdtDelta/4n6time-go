package database

// Dialect abstracts all database-specific SQL generation.
// Each database backend (SQLite, PostgreSQL, etc.) implements this interface.
// The Placeholder, IDColumn, and DateBetweenSQL methods match the query.QueryDialect
// interface through Go structural typing, so a Dialect can also serve as a QueryDialect.
type Dialect interface {
	// DriverName returns the database/sql driver name (e.g. "sqlite", "postgres").
	DriverName() string

	// DSN returns the data source name for opening a connection.
	// For SQLite this is the file path; for PostgreSQL it would be a connection string.
	DSN(pathOrConnStr string) string

	// Placeholder returns the parameter placeholder for the given 1-based index.
	// SQLite: "?" (ignoring index), PostgreSQL: "$1", "$2", etc.
	Placeholder(index int) string

	// IDColumn returns the row identifier column name.
	// SQLite: "rowid" (implicit), PostgreSQL: "id" (explicit serial).
	IDColumn() string

	// DateBetweenSQL returns the SQL fragment for a datetime range filter.
	// paramIdx1 and paramIdx2 are the 1-based parameter indices.
	DateBetweenSQL(paramIdx1, paramIdx2 int) string

	// NoteDatetimeSQL reads an examiner note's datetime column as
	// "YYYY-MM-DD HH:MM:SS". It matches query.QueryDialect.NoteDatetimeSQL.
	NoteDatetimeSQL(column string) string

	// OffsetSQLType is the SQL type of log2timeline.offset in new databases.
	// It matches query.QueryDialect.OffsetSQLType.
	OffsetSQLType() string

	// LikeSQL returns a case-insensitive contains match on a column. It
	// matches query.QueryDialect.LikeSQL.
	LikeSQL(field string, negate bool, placeholder string, fold bool) string
	AnyLikeSQL(fields []string, placeholder string, fold bool) string

	// DateFormatSQL returns a SQL expression that formats/truncates a datetime column.
	// SQLite uses strftime; PostgreSQL uses to_char or date_trunc.
	DateFormatSQL(column, format string) string

	// SchemaCheckColumnSQL returns a SQL query that counts how many times a column
	// appears in a table's schema. Used for migration checks.
	// SQLite queries pragma_table_info; PostgreSQL queries information_schema.
	SchemaCheckColumnSQL(table, column string) string

	// CreateTableSQL returns the DDL for the main log2timeline event table.
	CreateTableSQL() string

	// CreateMetadataTableSQL returns DDL for a metadata frequency table.
	CreateMetadataTableSQL(tableName, columnName string) string

	// CreateTagsTableSQL returns DDL for the l2t_tags table.
	CreateTagsTableSQL() string

	// CreateSavedQueryTableSQL returns DDL for the l2t_saved_query table.
	CreateSavedQueryTableSQL() string

	// CreateDiskTableSQL returns DDL for the l2t_disk configuration table.
	CreateDiskTableSQL() string

	// InsertDefaultDiskSQL returns the INSERT statement for the default disk config row.
	InsertDefaultDiskSQL() string

	// CreateIndexSQL returns DDL to create an index on a table column.
	CreateIndexSQL(indexName, tableName, column string) string

	// DropIndexSQL returns DDL to drop an index by name.
	DropIndexSQL(indexName string) string

	// InsertEventSQL returns the parameterized INSERT statement for a single event.
	// The statement has 31 columns and 31 placeholders.
	InsertEventSQL() string

	// QuoteColumn returns the column name quoted appropriately for the dialect.
	// SQLite returns the name unchanged. PostgreSQL wraps reserved words in double quotes.
	// This matches query.QueryDialect.QuoteColumn for structural typing.
	QuoteColumn(name string) string

	// CreateExaminerNotesTableSQL returns DDL for the examiner_notes table.
	// Examiner notes are manually created timeline entries that appear alongside
	// evidence events in the grid using a UNION ALL with negative IDs.
	CreateExaminerNotesTableSQL() string

	// InsertExaminerNoteSQL returns the parameterized INSERT statement for a single examiner note.
	InsertExaminerNoteSQL() string

	// CreateTabSessionsTableSQL returns DDL for the l2t_tab_sessions table.
	// This table stores at most one row: the serialized tab session JSON.
	CreateTabSessionsTableSQL() string

	// CreateImportsTableSQL returns DDL for the l2t_imports table, which records
	// one row per import run. Events reference a row through log2timeline.import_id.
	CreateImportsTableSQL() string

	// InsertImportSQL returns the parameterized INSERT for a new l2t_imports row
	// with columns (filename, label, format, imported_at, event_count, status).
	// PostgreSQL appends RETURNING id; SQLite callers read LastInsertId instead.
	InsertImportSQL() string

	// AddImportErrorColumnSQL returns the ALTER that adds l2t_imports.error_message
	// to a table created before v0.19.0. The migration runs it only when
	// SchemaCheckColumnSQL finds no column. PostgreSQL also uses ADD COLUMN IF
	// NOT EXISTS, so two connections migrating at once cannot fail on it.
	AddImportErrorColumnSQL() string

	// CreateStatsTableSQL returns DDL for l2t_stats, a key and 64-bit integer
	// value table for cached statistics. Its one row today is event_count, the
	// number of evidence rows in log2timeline (see stats.go).
	CreateStatsTableSQL() string
}
