package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// PostgresTarget describes what a PostgreSQL database holds before 4n6time
// adds its tables to it (Create & Connect, Push to PostgreSQL).
type PostgresTarget struct {
	// HasTimeline is true when a log2timeline table is visible through the
	// connection's search path: the database is already a 4n6time timeline.
	HasTimeline bool `json:"hasTimeline"`
	// OtherTableCount is the number of tables outside the system schemas,
	// counted only when HasTimeline is false.
	OtherTableCount int `json:"otherTableCount"`
	// OtherTables names the first few of them, as schema.table.
	OtherTables []string `json:"otherTables"`
}

// SomeoneElses reports whether the database has tables and is not a
// timeline, so adding 4n6time's tables would mix them into another
// application's database.
func (t PostgresTarget) SomeoneElses() bool {
	return !t.HasTimeline && t.OtherTableCount > 0
}

// ErrOtherTables is returned when the target database holds another
// application's tables and the caller did not say to go ahead.
var ErrOtherTables = errors.New("the database holds tables that are not a 4n6time timeline")

// OtherTablesError wraps ErrOtherTables with a count and the first names.
func (t PostgresTarget) OtherTablesError(dbName string) error {
	names := strings.Join(t.OtherTables, ", ")
	if t.OtherTableCount > len(t.OtherTables) {
		names += ", ..."
	}
	noun := "tables"
	if t.OtherTableCount == 1 {
		noun = "table"
	}
	return fmt.Errorf("%w: %q already has %d %s (%s) and no timeline; nothing was changed",
		ErrOtherTables, dbName, t.OtherTableCount, noun, names)
}

// postgresTargetNames is how many table names InspectPostgresTarget returns.
const postgresTargetNames = 8

// InspectPostgresTarget connects to the database at connStr and reports what
// it holds. It changes nothing.
func InspectPostgresTarget(ctx context.Context, connStr string) (PostgresTarget, error) {
	var target PostgresTarget
	d := &PostgresDialect{}
	conn, timeout, err := openPGDB(d.DSN(connStr))
	if err != nil {
		return target, err
	}
	defer conn.Close()
	if err := pgPing(ctx, conn, timeout); err != nil {
		return target, fmt.Errorf("connecting to database: %w", err)
	}

	if err := conn.QueryRowContext(ctx, `SELECT to_regclass('log2timeline') IS NOT NULL`).Scan(&target.HasTimeline); err != nil {
		return target, fmt.Errorf("checking for a timeline: %w", err)
	}
	if target.HasTimeline {
		return target, nil
	}

	rows, err := conn.QueryContext(ctx, `SELECT schemaname || '.' || tablename FROM pg_catalog.pg_tables
		WHERE schemaname <> 'information_schema' AND schemaname NOT LIKE 'pg\_%'
		ORDER BY schemaname, tablename`)
	if err != nil {
		return target, fmt.Errorf("listing tables: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return target, fmt.Errorf("listing tables: %w", err)
		}
		target.OtherTableCount++
		if len(target.OtherTables) < postgresTargetNames {
			target.OtherTables = append(target.OtherTables, name)
		}
	}
	if err := rows.Err(); err != nil {
		return target, fmt.Errorf("listing tables: %w", err)
	}
	return target, nil
}
