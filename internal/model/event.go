package model

// Fields is the ordered list of column names in the log2timeline table.
// Used for query building, field validation, and index management.
var Fields = []string{
	"datetime", "timezone", "MACB", "source", "sourcetype", "type",
	"user", "host", "desc", "filename", "inode",
	"notes", "format", "extra", "reportnotes", "inreport",
	"tag", "color", "offset", "store_number", "store_index",
	"vss_store_number", "URL", "record_number", "event_identifier",
	"event_type", "source_name", "user_sid", "computer_name", "bookmark",
	"import_id",
}

// Event represents a single timeline event from a Plaso/log2timeline output.
// Field names and structure match the original 4n6time SQLite schema.
type Event struct {
	ID             int64  `json:"id" db:"rowid"`
	Timezone       string `json:"timezone" db:"timezone"`
	MACB           string `json:"macb" db:"MACB"`
	Source         string `json:"source" db:"source"`
	SourceType     string `json:"sourcetype" db:"sourcetype"`
	Type           string `json:"type" db:"type"`
	User           string `json:"user" db:"user"`
	Host           string `json:"host" db:"host"`
	Desc           string `json:"desc" db:"desc"`
	Filename       string `json:"filename" db:"filename"`
	Inode          string `json:"inode" db:"inode"`
	Notes          string `json:"notes" db:"notes"`
	Format         string `json:"format" db:"format"`
	Extra          string `json:"extra" db:"extra"`
	Datetime       string `json:"datetime" db:"datetime"`
	ReportNotes    string `json:"reportnotes" db:"reportnotes"`
	InReport       string `json:"inreport" db:"inreport"`
	Tag            string `json:"tag" db:"tag"`
	Color          string `json:"color" db:"color"`
	Offset         int64  `json:"offset" db:"offset"`
	StoreNumber    int64  `json:"store_number" db:"store_number"`
	StoreIndex     int64  `json:"store_index" db:"store_index"`
	VSSStoreNumber int64  `json:"vss_store_number" db:"vss_store_number"`
	URL            string `json:"url" db:"URL"`
	RecordNumber   string `json:"record_number" db:"record_number"`
	EventID        string `json:"event_identifier" db:"event_identifier"`
	EventType      string `json:"event_type" db:"event_type"`
	SourceName     string `json:"source_name" db:"source_name"`
	UserSID        string `json:"user_sid" db:"user_sid"`
	ComputerName   string `json:"computer_name" db:"computer_name"`
	Bookmark       int64  `json:"bookmark" db:"bookmark"`
	ImportID       int64  `json:"import_id" db:"import_id"` // 0 = no import (pre-provenance or unattributed)
}

// Import status values stored in l2t_imports.status. The strings are part of
// the on-disk format and must not change.
const (
	ImportStatusInProgress = "in_progress"
	ImportStatusComplete   = "complete"
	ImportStatusFailed     = "failed"
)

// ImportRecord describes one import run stored in the l2t_imports table.
type ImportRecord struct {
	ID         int64  `json:"id"`
	Filename   string `json:"filename"`
	Label      string `json:"label"`
	Format     string `json:"format"`
	ImportedAt string `json:"imported_at"`
	EventCount int64  `json:"event_count"`
	Status     string `json:"status"`
	// ErrorMessage is the error text of a failed import. It is empty for
	// complete and in_progress imports, and for imports recorded before
	// v0.19.0 (the column is NULL there).
	ErrorMessage string `json:"error_message"`
	// Summary is what the import gate saw (v0.21.0). It is nil for imports
	// recorded by an earlier version.
	Summary *ImportSummary `json:"summary,omitempty"`
}

// ImportSummary is the sanity summary of one import: what its timestamps
// turned out to be. An examiner reads it to see at once that a file's times
// are in the expected years and that nothing was dropped quietly.
type ImportSummary struct {
	// Dated is the number of events stored with a time.
	Dated int64 `json:"dated"`
	// Undated is the number of events stored with no time.
	Undated int64 `json:"undated"`
	// Unparseable is the number of timestamp values that held text that is
	// not a time. Each one became an undated event, or no event when the
	// format makes one event per timestamp column.
	Unparseable int64 `json:"unparseable"`
	// OutOfRange is the number of dated events before 1970 or more than a
	// day after the import. They are stored as read.
	OutOfRange int64 `json:"out_of_range"`
	// TextCleaned is the number of events with a text field that held bytes
	// that are not valid UTF-8 or a NUL, which were replaced or removed.
	TextCleaned int64 `json:"text_cleaned"`
	// Earliest and Latest are the first and last stored datetimes, empty
	// when no event has a time.
	Earliest string `json:"earliest"`
	Latest   string `json:"latest"`
}
