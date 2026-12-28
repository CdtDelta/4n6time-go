package query

// QueryDialect abstracts SQL syntax differences needed for query building.
// Each database backend provides an implementation. The default is SQLite.
type QueryDialect interface {
	// Placeholder returns the parameter placeholder for the given 1-based index.
	// SQLite returns "?" (ignoring the index), PostgreSQL returns "$1", "$2", etc.
	Placeholder(index int) string

	// IDColumn returns the name of the row identifier column.
	// SQLite uses "rowid", PostgreSQL uses "id".
	IDColumn() string

	// DateBetweenSQL returns the SQL fragment for a datetime range filter.
	// paramIdx1 and paramIdx2 are the 1-based parameter indices for the two date values.
	// SQLite: "(datetime BETWEEN datetime(?) AND datetime(?))"
	// PostgreSQL would use "$N::timestamp" syntax instead.
	DateBetweenSQL(paramIdx1, paramIdx2 int) string

	// QuoteColumn returns the column name quoted appropriately for the dialect.
	// SQLite returns the name unchanged. PostgreSQL wraps reserved words
	// (user, desc, offset) in double quotes.
	QuoteColumn(name string) string

	// NoteDatetimeSQL returns the expression that reads an examiner note's
	// datetime column as "YYYY-MM-DD HH:MM:SS". SQLite stores note datetimes as
	// typed, and older notes may hold a pasted "2009-07-14T04:58:36Z", which
	// compares after every same-day space form. PostgreSQL returns the column.
	NoteDatetimeSQL(column string) string

	// OffsetSQLType returns the SQL type the notes projection casts its NULL
	// offset to. SQLite returns INTEGER (already 64-bit); PostgreSQL returns
	// BIGINT. On a PostgreSQL database whose offset is still INT, the UNION
	// resolves INT and BIGINT to BIGINT, so older databases keep working.
	OffsetSQLType() string

	// LikeSQL returns "<column> LIKE <placeholder>" for a contains match
	// that ignores case, or NOT LIKE when negate is set. The argument is a
	// pattern from LikePattern. fold is LikePattern's second result: the
	// pattern has letters outside ASCII.
	LikeSQL(field string, negate bool, placeholder string, fold bool) string
}

// sqliteQueryDialect is the default dialect, producing SQLite-compatible SQL.
type sqliteQueryDialect struct{}

func (d sqliteQueryDialect) Placeholder(index int) string   { return "?" }
func (d sqliteQueryDialect) IDColumn() string               { return "rowid" }
func (d sqliteQueryDialect) QuoteColumn(name string) string { return name }

func (d sqliteQueryDialect) DateBetweenSQL(paramIdx1, paramIdx2 int) string {
	return "(datetime BETWEEN datetime(?) AND datetime(?))"
}

func (d sqliteQueryDialect) NoteDatetimeSQL(column string) string {
	return SQLiteNoteDatetime(column)
}

func (d sqliteQueryDialect) OffsetSQLType() string { return "INTEGER" }

func (d sqliteQueryDialect) LikeSQL(field string, negate bool, placeholder string, fold bool) string {
	return SQLiteLike(d.QuoteColumn(field), negate, placeholder, fold)
}

// SQLiteLike is the SQLite LIKE expression, shared with the database
// package's dialect. SQLite's LIKE already ignores case for ASCII and
// compares numbers as text. For a pattern with letters outside ASCII the
// column goes through UnicodeLowerFunc.
func SQLiteLike(column string, negate bool, placeholder string, fold bool) string {
	op := "LIKE"
	if negate {
		op = "NOT LIKE"
	}
	if fold {
		column = UnicodeLowerFunc + "(" + column + ")"
	}
	return column + " " + op + " " + placeholder + " ESCAPE '" + LikeEscape + "'"
}

// SQLiteNoteDatetime rewrites the ISO "T" separator and "Z" suffix that a
// pasted grid timestamp carries. database.SQLiteDialect shares it.
func SQLiteNoteDatetime(column string) string {
	return "replace(replace(" + column + ", 'T', ' '), 'Z', '')"
}

// DefaultDialect is the query dialect used when none is explicitly set.
// It produces SQLite-compatible SQL.
var DefaultDialect QueryDialect = sqliteQueryDialect{}
