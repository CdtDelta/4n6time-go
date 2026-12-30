package database

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/cdtdelta/4n6time/internal/query"
)

// PlausibleDateGuard keeps placeholder and junk datetimes out of the date
// range and the histogram, so one zeroed value cannot stretch a chart across
// centuries. Real dates before 1970 pass. Left out: everything up to
// 1601-01-01 00:00:00 (the Windows FILETIME zero, and the 0000 and 0001
// zeroes before it), exactly 1970-01-01 00:00:00 (the Unix zero), and
// 2100 onward.
const PlausibleDateGuard = "datetime > '" + plausibleDateLow + "' AND datetime <> '" + plausibleDateZero + "' AND datetime < '" + plausibleDateHigh + "'"

// SQLitePlausibleDateGuard is PlausibleDateGuard for a SQLite query that also
// has other conditions. The unary plus keeps SQLite from planning the query
// around the guard: given the plain guard it reads nearly the whole table
// through the datetime index, one row lookup at a time, which took 14 seconds
// where a table scan takes 1.4 (5,000,000 events, a tab based on a
// description match). The rows it keeps are the same.
const SQLitePlausibleDateGuard = "+datetime > '" + plausibleDateLow + "' AND +datetime <> '" + plausibleDateZero + "' AND +datetime < '" + plausibleDateHigh + "'"

// PlausibleDateGuardFor returns the guard to AND with other conditions on the
// named driver.
func PlausibleDateGuardFor(driver string) string {
	if driver == "sqlite" {
		return SQLitePlausibleDateGuard
	}
	return PlausibleDateGuard
}

// The guard's three values.
const (
	plausibleDateLow  = "1601-01-01 00:00:00"
	plausibleDateZero = "1970-01-01 00:00:00"
	plausibleDateHigh = "2100-01-01 00:00:00"
)

// distinctValuesScoped counts the distinct values of a column among the rows
// a WHERE clause matches. It reads evidence and the examiner notes projected
// as events, as the grid does, so a tab's filter dropdowns offer the values
// the tab's grid shows. The two sides are counted separately and added, which
// lets each use its own indexes.
func distinctValuesScoped(conn *sql.DB, d Dialect, fieldName, whereClause string, whereArgs []interface{}) (map[string]int64, error) {
	if !isValidField(fieldName) {
		return nil, fmt.Errorf("invalid field name: %s", fieldName)
	}
	col := d.QuoteColumn(fieldName)
	// On SQLite, grouping by an indexed column makes the planner read the
	// whole table in that index's order to skip a sort of a handful of
	// groups, a row lookup at a time (7.8 s against 1.8 s on 5,000,000
	// events with a description match). Grouping by an expression avoids it.
	groupBy := col
	if s, ok := d.(interface{ UnindexedColumn(string) string }); ok {
		groupBy = s.UnindexedColumn(col)
	}
	result := make(map[string]int64)
	for _, src := range []string{"log2timeline", query.NotesSource(d)} {
		q := fmt.Sprintf("SELECT %s, COUNT(*) FROM %s WHERE %s GROUP BY %s", col, src, whereClause, groupBy)
		if err := addDistinctCounts(conn, q, whereArgs, result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// distinctValuesScopedOnePass is distinctValuesScoped for several columns at
// once: it reads the matching rows a single time and counts every column's
// values in Go. A query per column reads those rows once per column, and
// SQLite gains nothing from running them side by side (six columns of a
// 1,000,000 event tab: 5.2 s a column at a time, 1.7 s in one pass).
func distinctValuesScopedOnePass(conn *sql.DB, d Dialect, fields []string, whereClause string, whereArgs []interface{}) (map[string]map[string]int64, error) {
	cols := make([]string, len(fields))
	result := make(map[string]map[string]int64, len(fields))
	for i, f := range fields {
		if !isValidField(f) {
			return nil, fmt.Errorf("invalid field name: %s", f)
		}
		cols[i] = d.QuoteColumn(f)
		result[f] = map[string]int64{}
	}
	values := make([]sql.NullString, len(fields))
	dest := make([]interface{}, len(fields))
	for i := range values {
		dest[i] = &values[i]
	}
	for _, src := range []string{"log2timeline", query.NotesSource(d)} {
		rows, err := conn.Query(fmt.Sprintf("SELECT %s FROM %s WHERE %s", strings.Join(cols, ", "), src, whereClause), whereArgs...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			if err := rows.Scan(dest...); err != nil {
				rows.Close()
				return nil, err
			}
			for i, v := range values {
				if v.Valid && v.String != "" {
					result[fields[i]][v.String]++
				}
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func addDistinctCounts(conn *sql.DB, q string, args []interface{}, result map[string]int64) error {
	rows, err := conn.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var value sql.NullString
		var count int64
		if err := rows.Scan(&value, &count); err != nil {
			return err
		}
		if value.Valid && value.String != "" {
			result[value.String] += count
		}
	}
	return rows.Err()
}
