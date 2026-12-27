package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/cdtdelta/4n6time/internal/model"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// validTimestampRe matches datetime strings in YYYY-MM-DD HH:MM:SS or
// YYYY-MM-DDTHH:MM:SS format (with optional fractional seconds), capturing the date
// and the time. Anything that doesn't match cannot be a valid PostgreSQL TIMESTAMP.
var validTimestampRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})[ T](\d{2}:\d{2}:\d{2})(?:\.\d+)?`)

// pgSanitizeString strips null bytes (0x00) from a string. SQLite stores these
// fine but PostgreSQL rejects them with "invalid byte sequence for encoding UTF8".
func pgSanitizeString(s string) string {
	if strings.ContainsRune(s, '\x00') {
		return strings.ReplaceAll(s, "\x00", "")
	}
	return s
}

// pgSanitizeDatetime returns the datetime string if it is a valid timestamp
// for PostgreSQL, or nil (SQL NULL) if it is empty, a zero sentinel, an
// impossible date such as February 31, or otherwise unparseable. One rejected
// value would fail the whole import. Text after the seconds, such as a zone, is
// dropped, since TIMESTAMP ignores it or rejects it. SQLite stores datetime as TEXT and can contain values
// like "", "0000-00-00 00:00:00", or "Not a time" that PostgreSQL rejects.
func pgSanitizeDatetime(s string) interface{} {
	s = pgSanitizeString(s)
	if s == "" {
		return nil
	}
	m := validTimestampRe.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	// Year 0000 is out of range for PostgreSQL TIMESTAMP
	if s[:4] == "0000" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", m[1]); err != nil {
		return nil
	}
	// PostgreSQL also accepts a 60th second and 24:00:00.
	clock := m[2]
	if clock[6:] == "60" {
		clock = clock[:6] + "59"
	}
	if _, err := time.Parse("15:04:05", clock); err != nil && m[0][11:] != "24:00:00" {
		return nil
	}
	return m[0]
}

// PostgresStore manages all PostgreSQL operations for a 4n6time database.
// It implements the Store interface.
type PostgresStore struct {
	connStr string
	conn    *sql.DB
	dialect Dialect
}

// OpenPostgres opens an existing 4n6time PostgreSQL database.
func OpenPostgres(connStr string) (*PostgresStore, error) {
	return OpenPostgresContext(context.Background(), connStr)
}

// OpenPostgresContext is OpenPostgres with a context that can cancel the
// attempt. Cancelling interrupts the connect; the migration runs without the
// context, so a cancel during it takes effect when it finishes, and the store
// is closed instead of returned. A cancelled attempt returns an error wrapping
// ctx.Err(). A connect timeout returns an error wrapping *ConnectTimeoutError.
func OpenPostgresContext(ctx context.Context, connStr string) (*PostgresStore, error) {
	d := &PostgresDialect{}

	conn, timeout, err := openPGDB(d.DSN(connStr))
	if err != nil {
		return nil, err
	}

	if err := pgPing(ctx, conn, timeout); err != nil {
		conn.Close()
		return nil, fmt.Errorf("connecting to database: %w", err)
	}

	// Before migrate, which would add tables to a database that belongs to
	// another program. The name resolves through the connection's search_path,
	// as in every other query, and a missing table keeps PostgreSQL's own error
	// (42P01), which package main explains.
	if _, err := conn.ExecContext(ctx, "SELECT 1 FROM log2timeline LIMIT 0"); err != nil {
		conn.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("connecting to database: %w", ctx.Err())
		}
		return nil, fmt.Errorf("checking for the log2timeline table: %w", err)
	}

	db := &PostgresStore{connStr: connStr, conn: conn, dialect: d}

	// Migrate: add bookmark column if it doesn't exist (for pre-0.8.0 databases)
	if err := db.migrate(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrating database: %w", err)
	}
	if ctx.Err() != nil {
		conn.Close()
		return nil, fmt.Errorf("connecting to database: %w", ctx.Err())
	}

	return db, nil
}

// CreatePostgres creates a new 4n6time schema on a PostgreSQL database.
// The database itself must already exist; this creates the tables and indexes.
func CreatePostgres(connStr string, indexFields []string) (*PostgresStore, error) {
	return CreatePostgresContext(context.Background(), connStr, indexFields)
}

// CreatePostgresContext is CreatePostgres with a context that can cancel the
// attempt, during the connect or the schema transaction (which rolls back).
func CreatePostgresContext(ctx context.Context, connStr string, indexFields []string) (*PostgresStore, error) {
	d := &PostgresDialect{}

	conn, timeout, err := openPGDB(d.DSN(connStr))
	if err != nil {
		return nil, fmt.Errorf("creating database: %w", err)
	}

	if err := pgPing(ctx, conn, timeout); err != nil {
		conn.Close()
		return nil, fmt.Errorf("connecting to database: %w", err)
	}

	db := &PostgresStore{connStr: connStr, conn: conn, dialect: d}

	if err := db.createSchema(ctx, indexFields); err != nil {
		conn.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("creating schema: %w", ctx.Err())
		}
		return nil, fmt.Errorf("creating schema: %w", err)
	}

	return db, nil
}

// Close closes the database connection.
func (db *PostgresStore) Close() error {
	if db.conn != nil {
		return db.conn.Close()
	}
	return nil
}

// Path returns a sanitized connection string with the password removed,
// suitable for display in the UI.
func (db *PostgresStore) Path() string {
	return MaskConnStr(db.connStr)
}

// MaskConnStr returns connStr with any password removed, suitable for
// display in the UI or writing to a log. It parses the string with net/url;
// if parsing fails, it falls back to replacing everything between the last
// colon before '@' and the '@' itself with "****" so the password is not
// exposed.
func MaskConnStr(connStr string) string {
	u, err := url.Parse(connStr)
	if err != nil {
		if idx := strings.LastIndex(connStr, "@"); idx != -1 {
			credEnd := idx
			credStart := strings.LastIndex(connStr[:credEnd], ":")
			if credStart != -1 {
				return connStr[:credStart+1] + "****" + connStr[credEnd:]
			}
		}
		return connStr
	}
	// Return the input untouched when there is no password to strip. Setting
	// u.User unconditionally would make String() emit a stray "@" (or "//@"
	// for non-URL strings) when no credentials were present.
	if u.User == nil {
		return connStr
	}
	if _, hasPassword := u.User.Password(); !hasPassword {
		return connStr
	}
	u.User = url.User(u.User.Username())
	return u.String()
}

// Conn returns the underlying *sql.DB connection for advanced query usage.
func (db *PostgresStore) Conn() *sql.DB {
	return db.conn
}

// migrate applies schema migrations for backward compatibility. Steps that
// predate import provenance log and continue on error; the import provenance
// step returns its error because queries now select log2timeline.import_id.
func (db *PostgresStore) migrate() error {
	// Add bookmark column if missing
	var count int
	err := db.conn.QueryRow(
		db.dialect.SchemaCheckColumnSQL("log2timeline", "bookmark"),
	).Scan(&count)
	if err == nil && count == 0 {
		db.conn.Exec("ALTER TABLE log2timeline ADD COLUMN bookmark INT DEFAULT 0")
	}

	// Create examiner_notes table if missing
	db.conn.Exec(db.dialect.CreateExaminerNotesTableSQL())

	// Create l2t_tab_sessions table if missing
	db.conn.Exec(db.dialect.CreateTabSessionsTableSQL())

	// Add import provenance (l2t_imports table, log2timeline.import_id column)
	if err := migrateImportProvenance(db.conn, db.dialect); err != nil {
		return err
	}

	// Cached statistics (l2t_stats)
	if err := migrateStats(db.conn, db.dialect); err != nil {
		return err
	}

	// Seed event_count on an empty database. The error is ignored: the first
	// read rebuilds a missing row, and a role without write access must still
	// be able to connect.
	seedEventCount(db.conn, db.dialect)
	return nil
}

// Migrate applies any pending schema migrations.
func (db *PostgresStore) Migrate() error {
	return db.migrate()
}

// SaveTabSession stores tab session JSON. Deletes any existing row first.
// Passing an empty string clears the stored session without inserting a new row.
func (db *PostgresStore) SaveTabSession(data string) error {
	_, err := db.conn.Exec("DELETE FROM l2t_tab_sessions")
	if err != nil {
		return fmt.Errorf("clear tab session: %w", err)
	}
	if data == "" {
		return nil
	}
	_, err = db.conn.Exec("INSERT INTO l2t_tab_sessions (session_data) VALUES ($1)", data)
	if err != nil {
		return fmt.Errorf("save tab session: %w", err)
	}
	return nil
}

// LoadTabSession returns the stored session_data string, or empty string if no row exists.
func (db *PostgresStore) LoadTabSession() (string, error) {
	var data string
	err := db.conn.QueryRow("SELECT session_data FROM l2t_tab_sessions LIMIT 1").Scan(&data)
	if err != nil {
		return "", nil
	}
	return data, nil
}

// InsertExaminerNote inserts a new examiner note and returns its negated ID.
func (db *PostgresStore) InsertExaminerNote(datetime, description, tag, color string) (int64, error) {
	var id int64
	err := db.conn.QueryRow(db.dialect.InsertExaminerNoteSQL(),
		pgSanitizeDatetime(datetime), pgSanitizeString(description),
		pgSanitizeString(tag), pgSanitizeString(color), 0,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("inserting examiner note: %w", err)
	}
	return -id, nil
}

// DeleteExaminerNote deletes an examiner note by its positive internal ID.
func (db *PostgresStore) DeleteExaminerNote(id int64) error {
	_, err := db.conn.Exec("DELETE FROM examiner_notes WHERE id = "+db.dialect.Placeholder(1), id)
	if err != nil {
		return fmt.Errorf("deleting examiner note: %w", err)
	}
	return nil
}

// UpdateExaminerNoteColor updates the color of an examiner note by its positive internal ID.
func (db *PostgresStore) UpdateExaminerNoteColor(id int64, color string) error {
	_, err := db.conn.Exec(
		"UPDATE examiner_notes SET color = "+db.dialect.Placeholder(1)+" WHERE id = "+db.dialect.Placeholder(2),
		pgSanitizeString(color), id)
	if err != nil {
		return fmt.Errorf("updating examiner note color: %w", err)
	}
	return nil
}

// ToggleExaminerNoteBookmark toggles the bookmark flag on an examiner note and returns the new value.
func (db *PostgresStore) ToggleExaminerNoteBookmark(id int64) (int64, error) {
	_, err := db.conn.Exec(
		"UPDATE examiner_notes SET bookmark = CASE WHEN bookmark = 1 THEN 0 ELSE 1 END WHERE id = "+db.dialect.Placeholder(1),
		id)
	if err != nil {
		return 0, err
	}
	var val sql.NullInt64
	err = db.conn.QueryRow(
		"SELECT bookmark FROM examiner_notes WHERE id = "+db.dialect.Placeholder(1),
		id).Scan(&val)
	return val.Int64, err
}

// GetExaminerNotes returns all examiner notes as Event objects with negated IDs.
func (db *PostgresStore) GetExaminerNotes() ([]*model.Event, error) {
	rows, err := db.conn.Query("SELECT id, datetime, description, tag, color, bookmark FROM examiner_notes ORDER BY datetime")
	if err != nil {
		return nil, fmt.Errorf("querying examiner notes: %w", err)
	}
	defer rows.Close()

	var notes []*model.Event
	for rows.Next() {
		var id int64
		var datetime, description, tag, color sql.NullString
		var bookmark sql.NullInt64
		if err := rows.Scan(&id, &datetime, &description, &tag, &color, &bookmark); err != nil {
			return nil, fmt.Errorf("scanning examiner note: %w", err)
		}
		notes = append(notes, &model.Event{
			ID:         -id,
			Datetime:   displayDatetime(datetime.String),
			Desc:       description.String,
			Source:     "EXAMINER",
			SourceType: "Examiner Note",
			Tag:        tag.String,
			Color:      color.String,
			Bookmark:   bookmark.Int64,
		})
	}
	return notes, rows.Err()
}

// pgBulkSetColor sets color on the rows of table whose id is in ids, in one
// UPDATE ... RETURNING, and returns the rows as they now are.
func (db *PostgresStore) pgBulkSetColor(table string, ids []int64, color string) ([]BulkEditRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	q := "UPDATE " + table + " SET color = $1 WHERE id = ANY($2) RETURNING id, tag, color"
	noteBulkUpdate(q)
	rows, err := db.conn.Query(q, color, ids)
	if err != nil {
		return nil, fmt.Errorf("updating color: %w", err)
	}
	return scanBulkRows(rows)
}

// BulkUpdateColor sets the color on multiple log2timeline events in one
// statement and returns each row's ID, tag, and color.
func (db *PostgresStore) BulkUpdateColor(ids []int64, color string) ([]BulkEditRow, error) {
	return db.pgBulkSetColor("log2timeline", ids, color)
}

// BulkAddTag appends a tag to multiple log2timeline events, avoiding
// duplicates, one read and one UPDATE per row in a single transaction (see
// SQLiteStore.BulkAddTag). It returns each row's ID, new tag, and color.
func (db *PostgresStore) BulkAddTag(ids []int64, tag string) ([]BulkEditRow, error) {
	if len(ids) == 0 || tag == "" {
		return nil, nil
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	out := make([]BulkEditRow, 0, len(ids))
	for _, id := range ids {
		var existing sql.NullString
		if err := tx.QueryRow("SELECT tag FROM log2timeline WHERE id = $1", id).Scan(&existing); err != nil {
			return nil, fmt.Errorf("reading tag for event %d: %w", id, err)
		}
		newTag := appendTagDedup(existing.String, tag)
		q := "UPDATE log2timeline SET tag = $1 WHERE id = $2 RETURNING id, tag, color"
		noteBulkUpdate(q)
		var r BulkEditRow
		var gotTag, color sql.NullString
		if err := tx.QueryRow(q, newTag, id).Scan(&r.ID, &gotTag, &color); err != nil {
			return nil, fmt.Errorf("updating tag for event %d: %w", id, err)
		}
		r.Tag, r.Color = gotTag.String, color.String
		out = append(out, r)
	}
	return out, tx.Commit()
}

// BulkSetBookmark sets the bookmark value on multiple log2timeline events.
func (db *PostgresStore) BulkSetBookmark(ids []int64, bookmark int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.Exec("UPDATE log2timeline SET bookmark = $1 WHERE id = $2", bookmark, id); err != nil {
			return fmt.Errorf("updating bookmark for event %d: %w", id, err)
		}
	}
	return tx.Commit()
}

// BulkUpdateExaminerNoteColor sets the color on multiple examiner notes in
// one statement and returns each note's id (positive), tag, and color.
func (db *PostgresStore) BulkUpdateExaminerNoteColor(ids []int64, color string) ([]BulkEditRow, error) {
	rows, err := db.pgBulkSetColor("examiner_notes", ids, color)
	if err != nil {
		return nil, fmt.Errorf("examiner notes: %w", err)
	}
	return rows, nil
}

// BulkSetExaminerNoteBookmark sets the bookmark value on multiple examiner notes.
func (db *PostgresStore) BulkSetExaminerNoteBookmark(ids []int64, bookmark int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.Exec("UPDATE examiner_notes SET bookmark = $1 WHERE id = $2", bookmark, id); err != nil {
			return fmt.Errorf("updating examiner note bookmark for %d: %w", id, err)
		}
	}
	return tx.Commit()
}

// ToggleBookmark toggles the bookmark flag on an event and returns the new value.
func (db *PostgresStore) ToggleBookmark(rowid int64) (int64, error) {
	idCol := db.dialect.IDColumn()
	_, err := db.conn.Exec(
		"UPDATE log2timeline SET bookmark = CASE WHEN bookmark = 1 THEN 0 ELSE 1 END WHERE "+idCol+" = "+db.dialect.Placeholder(1),
		rowid,
	)
	if err != nil {
		return 0, err
	}

	var val int64
	err = db.conn.QueryRow(
		"SELECT bookmark FROM log2timeline WHERE "+idCol+" = "+db.dialect.Placeholder(1),
		rowid,
	).Scan(&val)
	return val, err
}

// createSchema builds all tables and indexes for a new database. Cancelling
// ctx rolls the transaction back.
func (db *PostgresStore) createSchema(ctx context.Context, indexFields []string) error {
	if indexFields == nil {
		indexFields = DefaultIndexFields
	}

	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Main event table
	_, err = tx.Exec(db.dialect.CreateTableSQL())
	if err != nil {
		return fmt.Errorf("creating log2timeline table: %w", err)
	}

	// Metadata tables for filter dropdowns (distinct values + frequency)
	for _, f := range metadataFields {
		tableName := "l2t_" + f + "s"
		_, err = tx.Exec(db.dialect.CreateMetadataTableSQL(tableName, f))
		if err != nil {
			return fmt.Errorf("creating metadata table %s: %w", tableName, err)
		}
	}

	// Tags table
	_, err = tx.Exec(db.dialect.CreateTagsTableSQL())
	if err != nil {
		return fmt.Errorf("creating l2t_tags table: %w", err)
	}

	// Saved queries table
	_, err = tx.Exec(db.dialect.CreateSavedQueryTableSQL())
	if err != nil {
		return fmt.Errorf("creating l2t_saved_query table: %w", err)
	}

	// Disk image config table
	_, err = tx.Exec(db.dialect.CreateDiskTableSQL())
	if err != nil {
		return fmt.Errorf("creating l2t_disk table: %w", err)
	}

	// Insert default disk config row
	_, err = tx.Exec(db.dialect.InsertDefaultDiskSQL())
	if err != nil {
		return fmt.Errorf("inserting default disk config: %w", err)
	}

	// Examiner notes table
	_, err = tx.Exec(db.dialect.CreateExaminerNotesTableSQL())
	if err != nil {
		return fmt.Errorf("creating examiner_notes table: %w", err)
	}

	// Tab sessions table: the first close of a new database saves its tabs
	_, err = tx.Exec(db.dialect.CreateTabSessionsTableSQL())
	if err != nil {
		return fmt.Errorf("creating l2t_tab_sessions table: %w", err)
	}

	// Import provenance: adds import_id to a pre-provenance log2timeline table,
	// then creates l2t_imports and the import_id index. Must run before any
	// index that depends on the column.
	if err := migrateImportProvenance(tx, db.dialect); err != nil {
		return err
	}
	if err := migrateStats(tx, db.dialect); err != nil {
		return err
	}
	// A push into an existing target that has evidence but no row is not
	// seeded; the first read of that database rebuilds it.
	if err := seedEventCount(tx, db.dialect); err != nil {
		return err
	}

	// Create indexes
	for _, field := range indexFields {
		_, err = tx.Exec(db.dialect.CreateIndexSQL(field+"_idx", "log2timeline", field))
		if err != nil {
			return fmt.Errorf("creating index on %s: %w", field, err)
		}
	}

	return tx.Commit()
}

// InsertEvent inserts a single event into the database. It goes through
// InsertEvents so the cached event count is updated in the same transaction.
func (db *PostgresStore) InsertEvent(e *model.Event) error {
	_, err := db.InsertEvents([]*model.Event{e}, nil)
	return err
}

// InsertEvents inserts a batch of events inside a single transaction, and adds
// the inserted count to the cached event count (l2t_stats) in that same
// transaction. The onProgress callback is called every 10,000 events with the current count.
// Pass nil for onProgress if you don't need progress updates.
func (db *PostgresStore) InsertEvents(events []*model.Event, onProgress func(count int)) (int, error) {
	tx, err := db.conn.Begin()
	if err != nil {
		return 0, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(db.dialect.InsertEventSQL())
	if err != nil {
		return 0, fmt.Errorf("preparing insert statement: %w", err)
	}
	defer stmt.Close()

	inserted := 0
	for _, e := range events {
		args := pgInsertEventArgs(e)
		if _, err := stmt.Exec(args...); err != nil {
			return inserted, wrapInsertError(err, inserted+1, args)
		}
		inserted++
		if onProgress != nil && inserted%10000 == 0 {
			onProgress(inserted)
		}
	}

	// Same transaction as the rows: a failed import never changes the count,
	// and concurrent imports add up under the row lock.
	if err := incrementStat(tx, db.dialect, StatEventCount, inserted); err != nil {
		return inserted, err
	}

	if err := tx.Commit(); err != nil {
		return inserted, fmt.Errorf("committing transaction: %w", err)
	}

	return inserted, nil
}

// QueryEvents runs a SQL query and returns the matching events.
// Uses Pattern A column order with PostgreSQL reserved words quoted.
func (db *PostgresStore) QueryEvents(whereClause string, args []interface{}, orderBy string, limit, offset int) ([]*model.Event, error) {
	idCol := db.dialect.IDColumn()
	query := "SELECT " + idCol + `, timezone, MACB, source, sourcetype, type, "user", host, ` +
		`"desc", filename, inode, notes, format, extra, datetime, reportnotes, ` +
		`inreport, tag, color, "offset", store_number, store_index, vss_store_number, ` +
		`URL, record_number, event_identifier, event_type, source_name, user_sid, ` +
		`computer_name, bookmark, import_id FROM log2timeline`

	if whereClause != "" {
		query += " WHERE " + whereClause
	}

	if orderBy != "" {
		query += " ORDER BY " + orderBy
	}

	if limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", limit)
		if offset > 0 {
			query += fmt.Sprintf(" OFFSET %d", offset)
		}
	}

	rows, err := db.conn.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("querying events: %w", err)
	}
	defer rows.Close()

	return pgScanEvents(rows)
}

// CountEvents returns the total number of events, optionally filtered by a WHERE clause.
func (db *PostgresStore) CountEvents(whereClause string, args []interface{}) (int64, error) {
	idCol := db.dialect.IDColumn()
	query := "SELECT COUNT(" + idCol + ") FROM log2timeline"
	if whereClause != "" {
		query += " WHERE " + whereClause
	}

	var count int64
	err := db.conn.QueryRow(query, args...).Scan(&count)
	return count, err
}

// GetMinMaxDate returns the earliest and latest datetime values in the database.
// Uses to_char to convert PostgreSQL TIMESTAMP to a consistent text format
// that matches the string slicing used by GetTimelineHistogram.
func (db *PostgresStore) GetMinMaxDate() (minDate, maxDate string, err error) {
	err = db.conn.QueryRow(
		`SELECT COALESCE(to_char(min(datetime), 'YYYY-MM-DD HH24:MI:SS'), ''),
		        COALESCE(to_char(max(datetime), 'YYYY-MM-DD HH24:MI:SS'), '')
		 FROM log2timeline WHERE datetime > '1970-01-01' AND datetime < '2100-01-01'`,
	).Scan(&minDate, &maxDate)
	return
}

// GetDistinctValues returns a map of distinct values and their counts for a given column.
// Uses pgQuoteCol to handle PostgreSQL reserved word columns.
// Includes values from examiner_notes for source, sourcetype, and tag columns.
func (db *PostgresStore) GetDistinctValues(fieldName string) (map[string]int64, error) {
	if !isValidField(fieldName) {
		return nil, fmt.Errorf("invalid field name: %s", fieldName)
	}

	col := pgQuoteCol(fieldName)
	query := fmt.Sprintf(
		"SELECT %s, COUNT(%s) FROM log2timeline GROUP BY %s", col, col, col)

	rows, err := db.conn.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string]int64)
	for rows.Next() {
		var value string
		var count int64
		if err := rows.Scan(&value, &count); err != nil {
			return nil, err
		}
		if value != "" {
			result[value] = count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Include examiner_notes values for relevant columns
	switch fieldName {
	case "source":
		var cnt int64
		err := db.conn.QueryRow("SELECT COUNT(*) FROM examiner_notes").Scan(&cnt)
		if err == nil && cnt > 0 {
			result["EXAMINER"] = result["EXAMINER"] + cnt
		}
	case "sourcetype":
		var cnt int64
		err := db.conn.QueryRow("SELECT COUNT(*) FROM examiner_notes").Scan(&cnt)
		if err == nil && cnt > 0 {
			result["Examiner Note"] = result["Examiner Note"] + cnt
		}
	case "tag":
		tagRows, err := db.conn.Query("SELECT tag, COUNT(tag) FROM examiner_notes WHERE tag != '' GROUP BY tag")
		if err == nil {
			defer tagRows.Close()
			for tagRows.Next() {
				var val string
				var cnt int64
				if err := tagRows.Scan(&val, &cnt); err == nil && val != "" {
					result[val] = result[val] + cnt
				}
			}
		}
	}

	return result, nil
}

// GetDistinctValuesFiltered returns distinct values and counts for a column, scoped to a WHERE clause.
// Does not include examiner_notes data (scoped queries target log2timeline rows only).
func (db *PostgresStore) GetDistinctValuesFiltered(fieldName, whereClause string, whereArgs []interface{}) (map[string]int64, error) {
	if !isValidField(fieldName) {
		return nil, fmt.Errorf("invalid field name: %s", fieldName)
	}

	col := pgQuoteCol(fieldName)
	q := fmt.Sprintf(
		"SELECT %s, COUNT(%s) FROM log2timeline WHERE %s GROUP BY %s",
		col, col, whereClause, col)

	rows, err := db.conn.Query(q, whereArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string]int64)
	for rows.Next() {
		var value string
		var count int64
		if err := rows.Scan(&value, &count); err != nil {
			return nil, err
		}
		if value != "" {
			result[value] = count
		}
	}
	return result, rows.Err()
}

// GetMinMaxDateFiltered returns min/max datetime values scoped to a WHERE clause.
// Uses to_char to produce consistent text format matching the rest of the codebase.
func (db *PostgresStore) GetMinMaxDateFiltered(whereClause string, whereArgs []interface{}) (minDate, maxDate string, err error) {
	q := fmt.Sprintf(
		`SELECT COALESCE(to_char(min(datetime), 'YYYY-MM-DD HH24:MI:SS'), ''),
		        COALESCE(to_char(max(datetime), 'YYYY-MM-DD HH24:MI:SS'), '')
		 FROM log2timeline WHERE datetime > '1970-01-01' AND datetime < '2100-01-01' AND (%s)`,
		whereClause)
	err = db.conn.QueryRow(q, whereArgs...).Scan(&minDate, &maxDate)
	return
}

// GetDistinctTags returns all unique tags from the events table.
// Tags can be comma-separated within a single field, so this splits them.
func (db *PostgresStore) GetDistinctTags() ([]string, error) {
	rows, err := db.conn.Query("SELECT DISTINCT tag FROM log2timeline")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]bool)
	var tags []string

	for rows.Next() {
		var tagStr string
		if err := rows.Scan(&tagStr); err != nil {
			return nil, err
		}
		if tagStr == "" {
			continue
		}
		for _, t := range strings.Split(tagStr, ",") {
			t = strings.TrimSpace(t)
			if t != "" && !seen[t] {
				seen[t] = true
				tags = append(tags, t)
			}
		}
	}
	return tags, rows.Err()
}

// UpdateEvent updates specific fields of an event identified by its id.
// Uses pgQuoteCol to handle PostgreSQL reserved word columns in SET clauses.
func (db *PostgresStore) UpdateEvent(rowid int64, fields map[string]interface{}) error {
	if len(fields) == 0 {
		return nil
	}

	setClauses := make([]string, 0, len(fields))
	args := make([]interface{}, 0, len(fields)+1)

	paramIdx := 1
	for field, value := range fields {
		if err := checkUpdatableField(field); err != nil {
			return err
		}
		setClauses = append(setClauses, pgQuoteCol(field)+" = "+db.dialect.Placeholder(paramIdx))
		paramIdx++
		args = append(args, value)
	}
	args = append(args, rowid)

	idCol := db.dialect.IDColumn()
	query := fmt.Sprintf("UPDATE log2timeline SET %s WHERE %s = %s",
		strings.Join(setClauses, ", "), idCol, db.dialect.Placeholder(paramIdx))

	_, err := db.conn.Exec(query, args...)
	return err
}

// UpdateMetadata refreshes all metadata tables with current distinct values.
// Uses pgQuoteCol for column references that may be PostgreSQL reserved words.
func (db *PostgresStore) UpdateMetadata() error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, f := range metadataFields {
		tableName := "l2t_" + f + "s"
		col := pgQuoteCol(f)

		// Clear existing metadata
		_, err = tx.Exec(fmt.Sprintf("DELETE FROM %s", tableName))
		if err != nil {
			return fmt.Errorf("clearing %s: %w", tableName, err)
		}

		// Repopulate with current values
		_, err = tx.Exec(fmt.Sprintf(
			"INSERT INTO %s (%s, frequency) SELECT %s, COUNT(%s) FROM log2timeline WHERE %s <> '' GROUP BY %s",
			tableName, col, col, col, col, col))
		if err != nil {
			return fmt.Errorf("populating %s: %w", tableName, err)
		}
	}

	// Update tags table
	_, err = tx.Exec("DELETE FROM l2t_tags")
	if err != nil {
		return fmt.Errorf("clearing l2t_tags: %w", err)
	}

	// Get distinct tags (need to split comma-separated values in Go).
	// Collect all results first and close the cursor before doing inserts,
	// because PostgreSQL does not allow concurrent operations on a single connection.
	rows, err := tx.Query("SELECT DISTINCT tag FROM log2timeline WHERE tag <> ''")
	if err != nil {
		return fmt.Errorf("querying tags: %w", err)
	}

	var rawTags []string
	for rows.Next() {
		var tagStr string
		if err := rows.Scan(&tagStr); err != nil {
			rows.Close()
			return err
		}
		rawTags = append(rawTags, tagStr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// Now that the cursor is closed, prepare and execute the inserts
	seen := make(map[string]bool)
	tagStmt, err := tx.Prepare("INSERT INTO l2t_tags (tag) VALUES (" + db.dialect.Placeholder(1) + ")")
	if err != nil {
		return fmt.Errorf("preparing tag insert: %w", err)
	}
	defer tagStmt.Close()

	for _, tagStr := range rawTags {
		for _, t := range strings.Split(tagStr, ",") {
			t = strings.TrimSpace(t)
			if t != "" && !seen[t] {
				seen[t] = true
				if _, err = tagStmt.Exec(t); err != nil {
					return fmt.Errorf("inserting tag: %w", err)
				}
			}
		}
	}

	return tx.Commit()
}

// RebuildIndexes drops all existing indexes and creates new ones for the given fields.
func (db *PostgresStore) RebuildIndexes(indexFields []string) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Drop all existing indexes
	for _, f := range model.Fields {
		_, err = tx.Exec(db.dialect.DropIndexSQL(f + "_idx"))
		if err != nil {
			return fmt.Errorf("dropping index %s_idx: %w", f, err)
		}
	}

	// Create new indexes
	for _, f := range indexFields {
		_, err = tx.Exec(db.dialect.CreateIndexSQL(f+"_idx", "log2timeline", f))
		if err != nil {
			return fmt.Errorf("creating index %s_idx: %w", f, err)
		}
	}

	// The drop loop above removed import_id_idx because import_id is in
	// model.Fields. Recreate it so import lookups stay indexed.
	_, err = tx.Exec(db.dialect.CreateIndexSQL(importIDIndexName, "log2timeline", "import_id"))
	if err != nil {
		return fmt.Errorf("recreating import_id index: %w", err)
	}

	return tx.Commit()
}

// GetSavedQueries returns all saved queries from the database.
func (db *PostgresStore) GetSavedQueries() ([]SavedQuery, error) {
	rows, err := db.conn.Query("SELECT name, query FROM l2t_saved_query")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var queries []SavedQuery
	for rows.Next() {
		var q SavedQuery
		if err := rows.Scan(&q.Name, &q.Query); err != nil {
			return nil, err
		}
		queries = append(queries, q)
	}
	return queries, rows.Err()
}

// SaveQuery stores a named query in the database.
func (db *PostgresStore) SaveQuery(name, query string) error {
	_, err := db.conn.Exec(
		"INSERT INTO l2t_saved_query (name, query) VALUES ("+db.dialect.Placeholder(1)+", "+db.dialect.Placeholder(2)+")",
		name, query,
	)
	return err
}

// DeleteQuery removes a saved query by name.
func (db *PostgresStore) DeleteQuery(name string) error {
	_, err := db.conn.Exec(
		"DELETE FROM l2t_saved_query WHERE name = "+db.dialect.Placeholder(1),
		name,
	)
	return err
}

// ExecuteQuery runs a pre-built SQL SELECT from the query package and scans
// the results in model.Fields order (Pattern B: id, datetime, timezone, MACB,
// ...). The SQL runs as given: examiner notes appear only when it reads
// query.CombinedSource.
func (db *PostgresStore) ExecuteQuery(sqlStr string, args []interface{}) ([]*model.Event, error) {
	return db.ExecuteQueryContext(context.Background(), sqlStr, args)
}

// ExecuteQueryContext is ExecuteQuery under ctx. Cancelling ctx sends a
// cancel request to the server (openPGDB), which stops the query there.
func (db *PostgresStore) ExecuteQueryContext(ctx context.Context, sqlStr string, args []interface{}) ([]*model.Event, error) {
	rows, err := db.conn.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, fmt.Errorf("executing query: %w", err)
	}
	defer rows.Close()
	return pgScanFieldsOrderEvents(rows)
}

// ExecuteCountQuery runs a pre-built COUNT query and returns the result.
func (db *PostgresStore) ExecuteCountQuery(sqlStr string, args []interface{}) (int64, error) {
	return db.ExecuteCountQueryContext(context.Background(), sqlStr, args)
}

// ExecuteCountQueryContext is ExecuteCountQuery under ctx.
func (db *PostgresStore) ExecuteCountQueryContext(ctx context.Context, sqlStr string, args []interface{}) (int64, error) {
	var count int64
	if err := db.conn.QueryRowContext(ctx, sqlStr, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("executing count query: %w", err)
	}
	return count, nil
}

// pgHistogramRange formats the TIMESTAMP range as text so the bucket format
// can be chosen the same way on both backends.
const pgHistogramRange = "COALESCE(to_char(MIN(datetime), 'YYYY-MM-DD HH24:MI:SS'), ''), " +
	"COALESCE(to_char(MAX(datetime), 'YYYY-MM-DD HH24:MI:SS'), '')"

// GetTimelineHistogram returns evidence and examiner note counts bucketed by
// time interval (see runHistogram). whereClause includes the WHERE keyword if
// non-empty and applies to both halves; whereArgs are its parameter values.
// window, when set, is an explicit range (see runHistogram).
func (db *PostgresStore) GetTimelineHistogram(whereClause string, whereArgs []interface{}, window *HistogramWindow) ([]TimelineBucket, error) {
	return db.GetTimelineHistogramContext(context.Background(), whereClause, whereArgs, window)
}

// GetTimelineHistogramContext is GetTimelineHistogram under ctx.
func (db *PostgresStore) GetTimelineHistogramContext(ctx context.Context, whereClause string, whereArgs []interface{}, window *HistogramWindow) ([]TimelineBucket, error) {
	return runHistogram(ctx, db.conn, db.dialect, pgHistogramRange, whereClause, whereArgs, window)
}

// ReadOnly runs fn inside a READ ONLY transaction (see Store.ReadOnly). The
// server refuses every write in it, including one made by a function the SQL
// calls, and refuses to switch the transaction to read-write once a statement
// has run. SET LOCAL statement_timeout makes the server stop a statement at
// the limit even if the cancel request from this side is lost.
//
// A read-only transaction does not stop a function that acts outside the
// database's tables, such as pg_sleep or pg_terminate_backend. The login role
// decides which of those can be called, so the role should not be a superuser.
func (db *PostgresStore) ReadOnly(ctx context.Context, timeout time.Duration, fn func(Reader) error) error {
	limited, cancel := readOnlyContext(ctx, timeout)
	defer cancel()
	tx, err := db.conn.BeginTx(limited, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("starting read-only transaction: %w", err)
	}
	defer tx.Rollback()
	if timeout > 0 {
		// SET takes no parameters; the value is an integer formatted here.
		if _, err := tx.ExecContext(limited, fmt.Sprintf("SET LOCAL statement_timeout = %d", timeout.Milliseconds())); err != nil {
			return fmt.Errorf("setting statement timeout: %w", err)
		}
	}
	err = fn(&reader{ctx: limited, q: tx, dialect: db.dialect, rangeExpr: pgHistogramRange})
	return readOnlyResult(ctx, limited, timeout, err)
}

// isPGStatementTimeout reports whether err is the server stopping a statement
// at statement_timeout (SQLSTATE 57014, query_canceled).
func isPGStatementTimeout(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "57014"
}

// pgScanEvents converts sql.Rows into a slice of Event pointers using
// NULL-safe scanning for PostgreSQL. PostgreSQL returns actual NULLs for
// empty columns, unlike SQLite which returns empty strings. All TEXT columns
// are scanned through sql.NullString and all INT columns through sql.NullInt64
// to gracefully convert NULLs to Go zero values.
//
// This is Pattern A column order (matching PostgresStore.QueryEvents SELECT):
//
//	id, timezone, MACB, source, sourcetype, type, user, host, desc,
//	filename, inode, notes, format, extra, datetime, reportnotes,
//	inreport, tag, color, offset, store_number, store_index,
//	vss_store_number, URL, record_number, event_identifier, event_type,
//	source_name, user_sid, computer_name, bookmark, import_id
func pgScanEvents(rows *sql.Rows) ([]*model.Event, error) {
	var events []*model.Event
	for rows.Next() {
		var (
			id                                              int64
			timezone, macb, source, sourcetype, typ         sql.NullString
			user, host, desc, filename, inode               sql.NullString
			notes, format, extra, datetime, reportnotes     sql.NullString
			inreport, tag, color                            sql.NullString
			offset, storeNumber, storeIndex, vssStoreNumber sql.NullInt64
			url, recordNumber, eventID, eventType           sql.NullString
			sourceName, userSID, computerName               sql.NullString
			bookmark, importID                              sql.NullInt64
		)

		err := rows.Scan(
			&id, &timezone, &macb, &source, &sourcetype,
			&typ, &user, &host, &desc, &filename,
			&inode, &notes, &format, &extra, &datetime,
			&reportnotes, &inreport, &tag, &color, &offset,
			&storeNumber, &storeIndex, &vssStoreNumber, &url,
			&recordNumber, &eventID, &eventType, &sourceName,
			&userSID, &computerName, &bookmark, &importID,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning event row: %w", err)
		}

		e := &model.Event{
			ID:             id,
			Timezone:       timezone.String,
			MACB:           macb.String,
			Source:         source.String,
			SourceType:     sourcetype.String,
			Type:           typ.String,
			User:           user.String,
			Host:           host.String,
			Desc:           desc.String,
			Filename:       filename.String,
			Inode:          inode.String,
			Notes:          notes.String,
			Format:         format.String,
			Extra:          extra.String,
			Datetime:       displayDatetime(datetime.String),
			ReportNotes:    reportnotes.String,
			InReport:       inreport.String,
			Tag:            tag.String,
			Color:          color.String,
			Offset:         offset.Int64,
			StoreNumber:    storeNumber.Int64,
			StoreIndex:     storeIndex.Int64,
			VSSStoreNumber: vssStoreNumber.Int64,
			URL:            url.String,
			RecordNumber:   recordNumber.String,
			EventID:        eventID.String,
			EventType:      eventType.String,
			SourceName:     sourceName.String,
			UserSID:        userSID.String,
			ComputerName:   computerName.String,
			Bookmark:       bookmark.Int64,
			ImportID:       importID.Int64,
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

// pgScanFieldsOrderEvents converts sql.Rows into a slice of Event pointers
// using NULL-safe scanning for PostgreSQL. Same NULL handling rationale as
// pgScanEvents.
//
// This is Pattern B column order (matching query.go Build() SELECT via model.Fields):
//
//	id, datetime, timezone, MACB, source, sourcetype, type, user, host, desc,
//	filename, inode, notes, format, extra, reportnotes, inreport, tag, color,
//	offset, store_number, store_index, vss_store_number, URL, record_number,
//	event_identifier, event_type, source_name, user_sid, computer_name, bookmark,
//	import_id
func pgScanFieldsOrderEvents(rows *sql.Rows) ([]*model.Event, error) {
	var events []*model.Event
	for rows.Next() {
		var (
			id                                                int64
			datetime, timezone, macb, source, sourcetype, typ sql.NullString
			user, host, desc, filename                        sql.NullString
			inode, notes, format, extra, reportnotes          sql.NullString
			inreport, tag, color                              sql.NullString
			offset, storeNumber, storeIndex, vssStoreNumber   sql.NullInt64
			url, recordNumber, eventID, eventType             sql.NullString
			sourceName, userSID, computerName                 sql.NullString
			bookmark, importID                                sql.NullInt64
		)

		err := rows.Scan(
			&id, &datetime, &timezone, &macb, &source, &sourcetype,
			&typ, &user, &host, &desc, &filename,
			&inode, &notes, &format, &extra, &reportnotes,
			&inreport, &tag, &color, &offset, &storeNumber,
			&storeIndex, &vssStoreNumber, &url, &recordNumber,
			&eventID, &eventType, &sourceName, &userSID, &computerName,
			&bookmark, &importID,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning event row: %w", err)
		}

		e := &model.Event{
			ID:             id,
			Datetime:       displayDatetime(datetime.String),
			Timezone:       timezone.String,
			MACB:           macb.String,
			Source:         source.String,
			SourceType:     sourcetype.String,
			Type:           typ.String,
			User:           user.String,
			Host:           host.String,
			Desc:           desc.String,
			Filename:       filename.String,
			Inode:          inode.String,
			Notes:          notes.String,
			Format:         format.String,
			Extra:          extra.String,
			ReportNotes:    reportnotes.String,
			InReport:       inreport.String,
			Tag:            tag.String,
			Color:          color.String,
			Offset:         offset.Int64,
			StoreNumber:    storeNumber.Int64,
			StoreIndex:     storeIndex.Int64,
			VSSStoreNumber: vssStoreNumber.Int64,
			URL:            url.String,
			RecordNumber:   recordNumber.String,
			EventID:        eventID.String,
			EventType:      eventType.String,
			SourceName:     sourceName.String,
			UserSID:        userSID.String,
			ComputerName:   computerName.String,
			Bookmark:       bookmark.Int64,
			ImportID:       importID.Int64,
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
