package database

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cdtdelta/4n6time/internal/model"
	"github.com/cdtdelta/4n6time/internal/timeparse"
)

// Import summaries are kept in l2t_stats, one row per number, under keys of
// the form import.<id>.<name>. The table already exists in every database this
// version opens, so storing them needs no schema change, and a database from
// an earlier version on read-only media still opens. Earliest and latest are
// stored as seconds since the Unix epoch.
const (
	importStatPrefix = "import."

	summaryDated       = "dated"
	summaryUndated     = "undated"
	summaryUnparseable = "unparseable"
	summaryOutOfRange  = "out_of_range"
	summaryTextCleaned = "text_cleaned"
	summaryEarliest    = "earliest"
	summaryLatest      = "latest"
)

func importStatKey(id int64, name string) string {
	return importStatPrefix + strconv.FormatInt(id, 10) + "." + name
}

// saveImportSummary writes one import's summary. The dated count is always
// written, so its row marks that a summary exists.
func saveImportSummary(conn sqlRunner, d Dialect, id int64, s model.ImportSummary) error {
	values := []struct {
		name  string
		value int64
		write bool
	}{
		{summaryDated, s.Dated, true},
		{summaryUndated, s.Undated, true},
		{summaryUnparseable, s.Unparseable, true},
		{summaryOutOfRange, s.OutOfRange, true},
		{summaryTextCleaned, s.TextCleaned, true},
	}
	for _, bound := range []struct{ name, datetime string }{
		{summaryEarliest, s.Earliest},
		{summaryLatest, s.Latest},
	} {
		t, err := time.Parse(timeparse.Canonical, bound.datetime)
		values = append(values, struct {
			name  string
			value int64
			write bool
		}{bound.name, t.Unix(), err == nil})
	}
	for _, v := range values {
		if !v.write {
			continue
		}
		if err := setStat(conn, d, importStatKey(id, v.name), v.value); err != nil {
			return fmt.Errorf("saving import %d summary: %w", id, err)
		}
	}
	return nil
}

// loadImportSummaries reads every stored summary, keyed by import ID.
func loadImportSummaries(conn *sql.DB) (map[int64]*model.ImportSummary, error) {
	rows, err := conn.Query("SELECT key, value FROM l2t_stats WHERE key LIKE 'import.%'")
	if err != nil {
		return nil, fmt.Errorf("reading import summaries: %w", err)
	}
	defer rows.Close()

	out := make(map[int64]*model.ImportSummary)
	for rows.Next() {
		var key string
		var value int64
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("reading import summaries: %w", err)
		}
		idText, name, ok := strings.Cut(strings.TrimPrefix(key, importStatPrefix), ".")
		if !ok {
			continue
		}
		id, err := strconv.ParseInt(idText, 10, 64)
		if err != nil {
			continue
		}
		s := out[id]
		if s == nil {
			s = &model.ImportSummary{}
			out[id] = s
		}
		switch name {
		case summaryDated:
			s.Dated = value
		case summaryUndated:
			s.Undated = value
		case summaryUnparseable:
			s.Unparseable = value
		case summaryOutOfRange:
			s.OutOfRange = value
		case summaryTextCleaned:
			s.TextCleaned = value
		case summaryEarliest:
			s.Earliest, _ = timeparse.FromUnix(value)
		case summaryLatest:
			s.Latest, _ = timeparse.FromUnix(value)
		}
	}
	return out, rows.Err()
}

// attachImportSummaries sets Summary on each record that has one.
func attachImportSummaries(conn *sql.DB, records []model.ImportRecord) error {
	if len(records) == 0 {
		return nil
	}
	summaries, err := loadImportSummaries(conn)
	if err != nil {
		return err
	}
	for i := range records {
		records[i].Summary = summaries[records[i].ID]
	}
	return nil
}

// SaveImportSummary stores the sanity summary of one import.
func (db *SQLiteStore) SaveImportSummary(id int64, s model.ImportSummary) error {
	return saveImportSummary(db.conn, db.dialect, id, s)
}

// SaveImportSummary stores the sanity summary of one import.
func (db *PostgresStore) SaveImportSummary(id int64, s model.ImportSummary) error {
	return saveImportSummary(db.conn, db.dialect, id, s)
}
