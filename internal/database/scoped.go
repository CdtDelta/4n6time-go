package database

import (
	"database/sql"
	"fmt"

	"github.com/cdtdelta/4n6time/internal/query"
)

// PlausibleDateGuard keeps placeholder and junk datetimes out of the date
// range and the histogram, so one zeroed value cannot stretch a chart across
// centuries. Real dates before 1970 pass. Left out: everything up to
// 1601-01-01 00:00:00 (the Windows FILETIME zero, and the 0000 and 0001
// zeroes before it), exactly 1970-01-01 00:00:00 (the Unix zero), and
// 2100 onward.
const PlausibleDateGuard = "datetime > '" + plausibleDateLow + "' AND datetime <> '" + plausibleDateZero + "' AND datetime < '" + plausibleDateHigh + "'"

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
	result := make(map[string]int64)
	for _, src := range []string{"log2timeline", query.NotesSource(d)} {
		q := fmt.Sprintf("SELECT %s, COUNT(*) FROM %s WHERE %s GROUP BY %s", col, src, whereClause, col)
		if err := addDistinctCounts(conn, q, whereArgs, result); err != nil {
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
