package query

import (
	"fmt"
	"strings"
)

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

	// AnyLikeSQL returns one expression that is true when the LikePattern
	// pattern matches in any of fields, ignoring case as LikeSQL does. The
	// fields are joined with AnyLikeSeparator, a character no pattern typed
	// by a person holds, so a match cannot run from one field into the next.
	AnyLikeSQL(fields []string, placeholder string, fold bool) string
}

// AnyLikeSeparator is the ASCII unit separator, as a character code.
const AnyLikeSeparator = 31

// SQLiteAnyLike is AnyLikeSQL for SQLite, over quoted column names.
// concat_ws skips NULL columns, which a LIKE would not match either.
func SQLiteAnyLike(columns []string, placeholder string, fold bool) string {
	joined := fmt.Sprintf("concat_ws(char(%d), %s)", AnyLikeSeparator, strings.Join(columns, ", "))
	return SQLiteLike(joined, false, placeholder, fold)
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

// UnindexedColumn uses SQLite's unary plus, which leaves the value alone and
// keeps the planner from using the column's index.
func (d sqliteQueryDialect) UnindexedColumn(col string) string { return "+" + col }

// UnindexedSortColumn: any column, by the unary plus.
func (d sqliteQueryDialect) UnindexedSortColumn(field string) (string, bool) {
	return d.UnindexedColumn(d.QuoteColumn(field)), true
}

func (d sqliteQueryDialect) AnyLikeSQL(fields []string, placeholder string, fold bool) string {
	cols := make([]string, len(fields))
	for i, f := range fields {
		cols[i] = d.QuoteColumn(f)
	}
	return SQLiteAnyLike(cols, placeholder, fold)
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
