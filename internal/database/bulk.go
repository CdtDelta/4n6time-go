package database

import (
	"database/sql"
	"fmt"
	"strings"
)

// sqliteBulkChunk is the most IDs bound in one SQLite bulk statement. SQLite
// 3.32 and later allow 32766 host parameters (SQLITE_MAX_VARIABLE_NUMBER);
// older builds allowed 999. 500 stays under both. Tests lower it to check
// chunking.
var sqliteBulkChunk = 500

// BulkUpdateHook, when a test sets it, is called with the SQL of each UPDATE
// a bulk color or tag edit runs, so tests can count statements. It is nil in
// the application.
var BulkUpdateHook func(query string)

// SetSQLiteBulkChunk sets the most IDs per SQLite bulk statement and returns
// a function restoring the previous value. Tests lower it to check chunking.
func SetSQLiteBulkChunk(n int) (restore func()) {
	prev := sqliteBulkChunk
	sqliteBulkChunk = n
	return func() { sqliteBulkChunk = prev }
}

func noteBulkUpdate(query string) {
	if BulkUpdateHook != nil {
		BulkUpdateHook(query)
	}
}

// chunkIDs splits ids into slices of at most n.
func chunkIDs(ids []int64, n int) [][]int64 {
	var out [][]int64
	for len(ids) > n {
		out = append(out, ids[:n])
		ids = ids[n:]
	}
	if len(ids) > 0 {
		out = append(out, ids)
	}
	return out
}

// sqliteIn returns "?,?,..." for n parameters and the ids as arguments,
// after any leading arguments.
func sqliteIn(ids []int64, leading ...interface{}) (string, []interface{}) {
	args := append([]interface{}{}, leading...)
	for _, id := range ids {
		args = append(args, id)
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","), args
}

// scanBulkRows reads (id, tag, color) rows. tag and color may be NULL.
func scanBulkRows(rows *sql.Rows) ([]BulkEditRow, error) {
	defer rows.Close()
	var out []BulkEditRow
	for rows.Next() {
		var r BulkEditRow
		var tag, color sql.NullString
		if err := rows.Scan(&r.ID, &tag, &color); err != nil {
			return nil, fmt.Errorf("reading updated row: %w", err)
		}
		r.Tag, r.Color = tag.String, color.String
		out = append(out, r)
	}
	return out, rows.Err()
}

// sqliteBulkSetColor sets color on the rows of table whose idCol is in ids,
// one UPDATE per chunk inside tx, and returns the rows as they now are.
func sqliteBulkSetColor(tx *sql.Tx, table, idCol string, ids []int64, color string) ([]BulkEditRow, error) {
	var out []BulkEditRow
	for _, chunk := range chunkIDs(ids, sqliteBulkChunk) {
		in, args := sqliteIn(chunk, color)
		q := "UPDATE " + table + " SET color = ? WHERE " + idCol + " IN (" + in + ")"
		noteBulkUpdate(q)
		if _, err := tx.Exec(q, args...); err != nil {
			return nil, fmt.Errorf("updating color: %w", err)
		}
		in, args = sqliteIn(chunk)
		rows, err := tx.Query("SELECT "+idCol+", tag, color FROM "+table+" WHERE "+idCol+" IN ("+in+")", args...)
		if err != nil {
			return nil, fmt.Errorf("reading updated rows: %w", err)
		}
		got, err := scanBulkRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// bulkPlaceholders returns "p1,p2,..." for n parameters numbered from start
// in the dialect's placeholder style.
func bulkPlaceholders(d Dialect, start, n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = d.Placeholder(start + i)
	}
	return strings.Join(parts, ",")
}

func idArgs(ids []int64, leading ...interface{}) []interface{} {
	args := append([]interface{}{}, leading...)
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}

// bulkSetBookmark sets bookmark on the rows of table whose idCol is in ids:
// one UPDATE per chunk of ids inside one transaction, where it used to be
// one UPDATE per row.
func bulkSetBookmark(conn *sql.DB, d Dialect, table, idCol string, ids []int64, bookmark int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := conn.Begin()
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	for _, chunk := range chunkIDs(ids, sqliteBulkChunk) {
		q := "UPDATE " + table + " SET bookmark = " + d.Placeholder(1) + " WHERE " + idCol + " IN (" + bulkPlaceholders(d, 2, len(chunk)) + ")"
		noteBulkUpdate(q)
		if _, err := tx.Exec(q, idArgs(chunk, bookmark)...); err != nil {
			return fmt.Errorf("updating bookmark: %w", err)
		}
	}
	return tx.Commit()
}

// bulkAddTag appends tag to the log2timeline rows in ids, skipping a row that
// already has it, and returns each row's ID, new tag, and color in the order
// of ids.
//
// The new tag list is worked out in Go, because appendTagDedup trims each
// existing tag and compares with Unicode case folding, which SQL cannot do
// the same way on both databases. But rows are read a chunk at a time, and
// the rows of a chunk that end up with the same tag list are written with one
// UPDATE. A selection usually has one or two distinct tag lists, so tagging
// thousands of rows is a handful of statements where it used to be two per row.
func bulkAddTag(conn *sql.DB, d Dialect, ids []int64, tag string) ([]BulkEditRow, error) {
	if len(ids) == 0 || tag == "" {
		return nil, nil
	}
	idCol := d.IDColumn()
	tx, err := conn.Begin()
	if err != nil {
		return nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	byID := make(map[int64]BulkEditRow, len(ids))
	for _, chunk := range chunkIDs(ids, sqliteBulkChunk) {
		rows, err := tx.Query("SELECT "+idCol+", tag, color FROM log2timeline WHERE "+idCol+" IN ("+bulkPlaceholders(d, 1, len(chunk))+")", idArgs(chunk)...)
		if err != nil {
			return nil, fmt.Errorf("reading tags: %w", err)
		}
		current, err := scanBulkRows(rows)
		if err != nil {
			return nil, err
		}
		// Group the rows by the tag list they will have, in first-seen order.
		var order []string
		groups := map[string][]int64{}
		for _, r := range current {
			newTag := appendTagDedup(r.Tag, tag)
			if _, ok := groups[newTag]; !ok {
				order = append(order, newTag)
			}
			groups[newTag] = append(groups[newTag], r.ID)
			r.Tag = newTag
			byID[r.ID] = r
		}
		for _, newTag := range order {
			group := groups[newTag]
			q := "UPDATE log2timeline SET tag = " + d.Placeholder(1) + " WHERE " + idCol + " IN (" + bulkPlaceholders(d, 2, len(group)) + ")"
			noteBulkUpdate(q)
			if _, err := tx.Exec(q, idArgs(group, newTag)...); err != nil {
				return nil, fmt.Errorf("updating tags: %w", err)
			}
		}
	}

	out := make([]BulkEditRow, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		r, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("reading tag for event %d: %w", id, sql.ErrNoRows)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, r)
		}
	}
	return out, tx.Commit()
}
