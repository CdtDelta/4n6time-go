package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/cdtdelta/4n6time/internal/model"
)

// pgCopyMinRows is the smallest batch InsertEvents sends with COPY. A single
// event, such as one added by hand, keeps the plain INSERT.
var pgCopyMinRows = 50

// PGCopyFallbackHook, when a test sets it, is called with the COPY error each
// time InsertEvents falls back to row-by-row inserts. It is nil in the
// application.
var PGCopyFallbackHook func(err error)

// SetPGCopyMinRows sets the smallest batch sent with COPY and returns a
// function restoring the previous value. Tests use it to pick the path.
func SetPGCopyMinRows(n int) (restore func()) {
	prev := pgCopyMinRows
	pgCopyMinRows = n
	return func() { pgCopyMinRows = prev }
}

// connRunner adapts a *sql.Conn inside an explicit BEGIN to sqlRunner.
type connRunner struct {
	ctx  context.Context
	conn *sql.Conn
}

func (c connRunner) Exec(query string, args ...interface{}) (sql.Result, error) {
	return c.conn.ExecContext(c.ctx, query, args...)
}

func (c connRunner) QueryRow(query string, args ...interface{}) *sql.Row {
	return c.conn.QueryRowContext(c.ctx, query, args...)
}

// pgCopyEventArgs is pgInsertEventArgs for COPY. COPY sends values in binary,
// where a TIMESTAMP must be a time and not the text an INSERT lets the
// server parse.
func pgCopyEventArgs(e *model.Event) ([]interface{}, error) {
	args := pgInsertEventArgs(e)
	for i, col := range insertEventColumns {
		if col != "datetime" {
			continue
		}
		if s, ok := args[i].(string); ok {
			t, err := time.Parse(storedFractionLayout, s)
			if err != nil {
				return nil, fmt.Errorf("datetime %q: %w", s, err)
			}
			args[i] = t
		}
	}
	return args, nil
}

// sqliteDeferIndexMinRows is the smallest batch for which InsertEvents sets
// the indexes aside. Below it, keeping them up to date row by row is cheap.
var sqliteDeferIndexMinRows = 50000

// SetSQLiteDeferIndexMinRows sets that threshold and returns a function
// restoring the previous value. Tests lower it.
func SetSQLiteDeferIndexMinRows(n int) (restore func()) {
	prev := sqliteDeferIndexMinRows
	sqliteDeferIndexMinRows = n
	return func() { sqliteDeferIndexMinRows = prev }
}

// sqliteIndexDef is one index as sqlite_master records it.
type sqliteIndexDef struct {
	name, sql string
}

// sqliteExistingEvents returns the event count as the transaction sees it.
func sqliteExistingEvents(tx *sql.Tx, d Dialect) (int64, error) {
	existing, ok, err := getStat(tx, d, StatEventCount)
	if err != nil {
		return 0, err
	}
	if !ok {
		if err := tx.QueryRow("SELECT COUNT(*) FROM log2timeline").Scan(&existing); err != nil {
			return 0, fmt.Errorf("counting events: %w", err)
		}
	}
	return existing, nil
}

// sqliteDeferIndexes reports whether an insert of batch rows into a table
// that held existing rows should set the indexes aside: at least
// sqliteDeferIndexMinRows rows and at least as many as the table already
// held, which covers the first import into a new database.
//
// With the indexes in place, every inserted row is a random write into each
// of seven index trees. Built afterwards, each index is one sort and one
// sequential write. The drop, the rows and the rebuild are one transaction,
// so a failed import leaves the indexes exactly as they were.
func sqliteDeferIndexes(batch int, existing int64) bool {
	return batch >= sqliteDeferIndexMinRows && existing <= int64(batch)
}

// sqliteDropIndexes drops log2timeline's indexes inside tx and returns their
// definitions for sqliteRestoreIndexes.
func sqliteDropIndexes(tx *sql.Tx) ([]sqliteIndexDef, error) {
	rows, err := tx.Query("SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = 'log2timeline' AND sql IS NOT NULL")
	if err != nil {
		return nil, fmt.Errorf("listing indexes: %w", err)
	}
	var defs []sqliteIndexDef
	for rows.Next() {
		var def sqliteIndexDef
		if err := rows.Scan(&def.name, &def.sql); err != nil {
			rows.Close()
			return nil, fmt.Errorf("listing indexes: %w", err)
		}
		defs = append(defs, def)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing indexes: %w", err)
	}
	for _, def := range defs {
		if _, err := tx.Exec(`DROP INDEX "` + strings.ReplaceAll(def.name, `"`, `""`) + `"`); err != nil {
			return nil, fmt.Errorf("setting index %s aside: %w", def.name, err)
		}
	}
	return defs, nil
}

// sqliteRestoreIndexes recreates the indexes sqliteSetIndexesAside dropped.
func sqliteRestoreIndexes(tx *sql.Tx, defs []sqliteIndexDef) error {
	for _, def := range defs {
		if _, err := tx.Exec(def.sql); err != nil {
			return fmt.Errorf("rebuilding index %s: %w", def.name, err)
		}
	}
	return nil
}
