package csvparser

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/cdtdelta/4n6time/internal/model"
	"github.com/cdtdelta/4n6time/internal/parsekit"
	"github.com/cdtdelta/4n6time/internal/timeparse"
)

// L2T CSV header as defined in the original log2timeline format.
// Column order matters: the index positions are used for field mapping.
var l2tHeader = []string{
	"date", "time", "timezone", "MACB", "source",
	"sourcetype", "type", "user", "host", "short", "desc", "version",
	"filename", "inode", "notes", "format", "extra",
}

// exportHeader is the export column list. ExportRow fills the same columns in
// the same order.
var exportHeader = []string{
	"datetime", "timezone", "MACB", "source", "sourcetype", "type",
	"user", "host", "desc", "filename", "inode", "notes", "format",
	"extra", "reportnotes", "inreport", "tag", "color",
	"offset", "store_number", "store_index", "vss_store_number", "bookmark",
}

// ReadResult is the shared parser result. NonUTC counts events per time zone,
// for zones other than UTC. Their datetimes are stored as written, not
// converted.
type ReadResult = parsekit.Result

// isUTC reports whether an L2T timezone value means UTC or names no zone.
func isUTC(zone string) bool {
	switch strings.ToUpper(strings.TrimSpace(zone)) {
	case "", "-", "UTC", "GMT", "Z", "ZULU", "ETC/UTC":
		return true
	}
	return false
}

// ValidateHeader checks if a CSV file has a valid L2T header.
// Returns an error describing the mismatch if validation fails.
func ValidateHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()

	reader := csv.NewReader(newNullStripper(f))
	header, err := reader.Read()
	if err != nil {
		return fmt.Errorf("reading header: %w", err)
	}

	if len(header) < len(l2tHeader) {
		return fmt.Errorf("header too short: got %d columns, expected at least %d", len(header), len(l2tHeader))
	}

	for i, expected := range l2tHeader {
		if header[i] != expected {
			return fmt.Errorf("header mismatch at column %d: expected '%s', got '%s'", i, expected, header[i])
		}
	}

	return nil
}

// ReadEvents reads all events from an L2T CSV file.
// Optionally filters by date range (pass empty strings to skip filtering).
// Optionally limits the number of events (pass 0 for no limit).
// An onProgress callback is called every 10,000 events if non-nil.
func ReadEvents(path string, dateFrom, dateTo string, limit int, onProgress func(count int)) (*ReadResult, error) {
	return parsekit.Collect(func(sink parsekit.Sink) (*parsekit.Result, error) {
		return Stream(path, dateFrom, dateTo, limit, sink, onProgress)
	})
}

// Stream is ReadEvents with the events handed to sink in batches.
func Stream(path string, dateFrom, dateTo string, limit int, sink parsekit.Sink, onProgress func(count int)) (*parsekit.Result, error) {
	if err := ValidateHeader(path); err != nil {
		return nil, fmt.Errorf("invalid CSV: %w", err)
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()

	reader := parsekit.LenientCSV(newNullStripper(f))

	// Skip header
	if _, err := reader.Read(); err != nil {
		return nil, fmt.Errorf("reading header: %w", err)
	}

	filterByDate := dateFrom != "" && dateTo != ""
	result := parsekit.NewWriter(sink)

	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading row %d: %w", result.Count+result.Excluded+1, err)
		}

		if limit > 0 && result.Count >= limit {
			break
		}

		// Date filtering (compare reformatted date against range)
		if filterByDate {
			date := reformatDate(safeIndex(row, 0))
			if date <= dateFrom || date >= dateTo {
				result.Excluded++
				continue
			}
		}

		event := rowToEvent(row)
		if err := result.Add(event); err != nil {
			return nil, err
		}
		if !isUTC(event.Timezone) {
			if result.NonUTC == nil {
				result.NonUTC = make(map[string]int)
			}
			result.NonUTC[strings.TrimSpace(event.Timezone)]++
		}

		if onProgress != nil && result.Count%10000 == 0 {
			onProgress(result.Count)
		}
	}

	return result.Finish()
}

// ExportHeader returns the export column names in order. The slice is a copy,
// so callers may append to it.
func ExportHeader() []string {
	return append([]string(nil), exportHeader...)
}

// ExportRow returns the export values for e, one per ExportHeader column.
func ExportRow(e *model.Event) []string {
	return []string{
		e.Datetime,
		e.Timezone,
		e.MACB,
		e.Source,
		e.SourceType,
		e.Type,
		e.User,
		e.Host,
		e.Desc,
		e.Filename,
		e.Inode,
		e.Notes,
		e.Format,
		e.Extra,
		e.ReportNotes,
		e.InReport,
		e.Tag,
		e.Color,
		fmt.Sprintf("%d", e.Offset),
		fmt.Sprintf("%d", e.StoreNumber),
		fmt.Sprintf("%d", e.StoreIndex),
		fmt.Sprintf("%d", e.VSSStoreNumber),
		fmt.Sprintf("%d", e.Bookmark),
	}
}

// WriteEvents writes events to a CSV file in 4n6time export format.
func WriteEvents(path string, events []*model.Event) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("creating file: %w", err)
	}
	defer f.Close()

	writer := csv.NewWriter(f)
	defer writer.Flush()

	// Write header
	if err := writer.Write(ExportHeader()); err != nil {
		return fmt.Errorf("writing header: %w", err)
	}

	for _, e := range events {
		row := ExportRow(e)
		if err := writer.Write(row); err != nil {
			return fmt.Errorf("writing row: %w", err)
		}
	}

	return nil
}

// ColorCoding represents a mapping from a value (type or host) to a color name.
type ColorCoding struct {
	Field   string            // "type" or "host"
	Mapping map[string]string // value -> color
}

// ReadColorCoding reads a color coding template CSV.
// Expected format: header row with (type|host, colorcode), then data rows.
func ReadColorCoding(path string) (*ColorCoding, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()

	reader := csv.NewReader(f)
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("reading header: %w", err)
	}

	if len(header) < 2 || (header[0] != "type" && header[0] != "host") || header[1] != "colorcode" {
		return nil, fmt.Errorf("invalid color coding header: expected (type|host, colorcode), got %v", header)
	}

	cc := &ColorCoding{
		Field:   header[0],
		Mapping: make(map[string]string),
	}

	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading row: %w", err)
		}

		if len(row) < 2 || row[1] == "" {
			cc.Mapping[row[0]] = "WHITE"
		} else {
			cc.Mapping[row[0]] = row[1]
		}
	}

	return cc, nil
}

// WriteColorCoding writes a color coding template to CSV.
func WriteColorCoding(path string, fieldName string, mapping map[string]string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("creating file: %w", err)
	}
	defer f.Close()

	writer := csv.NewWriter(f)
	defer writer.Flush()

	if err := writer.Write([]string{fieldName, "colorcode"}); err != nil {
		return err
	}

	for key, color := range mapping {
		if err := writer.Write([]string{key, color}); err != nil {
			return err
		}
	}

	return nil
}

// SavedQueryEntry represents a single row in a saved query CSV file.
type SavedQueryEntry struct {
	Name        string
	SQL         string
	Description string
	EID         string
	OS          string
	IP          string
}

// ReadSavedQueries reads saved queries from a CSV file.
// Expected header: Name, SQL, Description, EID, OS, IP
func ReadSavedQueries(path string) ([]SavedQueryEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()

	reader := csv.NewReader(f)
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("reading header: %w", err)
	}

	if len(header) < 6 ||
		header[0] != "Name" || header[1] != "SQL" || header[2] != "Description" ||
		header[3] != "EID" || header[4] != "OS" || header[5] != "IP" {
		return nil, fmt.Errorf("invalid saved query header: expected [Name, SQL, Description, EID, OS, IP]")
	}

	var queries []SavedQueryEntry
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading row: %w", err)
		}

		queries = append(queries, SavedQueryEntry{
			Name:        safeIndex(row, 0),
			SQL:         safeIndex(row, 1),
			Description: safeIndex(row, 2),
			EID:         safeIndex(row, 3),
			OS:          safeIndex(row, 4),
			IP:          safeIndex(row, 5),
		})
	}

	return queries, nil
}

// WriteSavedQueries writes saved queries to a CSV file.
func WriteSavedQueries(path string, queries []SavedQueryEntry) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("creating file: %w", err)
	}
	defer f.Close()

	writer := csv.NewWriter(f)
	defer writer.Flush()

	if err := writer.Write([]string{"Name", "SQL", "Description", "EID", "OS", "IP"}); err != nil {
		return err
	}

	for _, q := range queries {
		if err := writer.Write([]string{q.Name, q.SQL, q.Description, q.EID, q.OS, q.IP}); err != nil {
			return err
		}
	}

	return nil
}

// rowToEvent converts a CSV row (L2T format) into an Event.
// Column mapping matches the original Python csvmanager.py:
//
//	0=date, 1=time, 2=timezone, 3=MACB, 4=source, 5=sourcetype,
//	6=type, 7=user, 8=host, 9=short, 10=desc, 11=version,
//	12=filename, 13=inode, 14=notes, 15=format, 16=extra
func rowToEvent(row []string) *model.Event {
	return &model.Event{
		Datetime:       l2tDatetime(safeIndex(row, 0), safeIndex(row, 1)),
		Timezone:       safeIndex(row, 2),
		MACB:           safeIndex(row, 3),
		Source:         safeIndex(row, 4),
		SourceType:     safeIndex(row, 5),
		Type:           safeIndex(row, 6),
		User:           safeIndex(row, 7),
		Host:           safeIndex(row, 8),
		Desc:           safeIndex(row, 10),
		Filename:       safeIndex(row, 12),
		Inode:          safeIndex(row, 13),
		Notes:          safeIndex(row, 14),
		Format:         safeIndex(row, 15),
		Extra:          safeIndex(row, 16),
		ReportNotes:    "",
		InReport:       "",
		Tag:            "",
		Color:          "",
		Offset:         -1,
		StoreNumber:    -1,
		StoreIndex:     -1,
		VSSStoreNumber: -1,
	}
}

// safeIndex returns the value at index i, or empty string if out of bounds.
func safeIndex(row []string, i int) string {
	if i < len(row) {
		return row[i]
	}
	return ""
}

// l2tLayouts are the date and time forms of an L2T CSV row, joined by one
// space: the date as MM/DD/YYYY (or already YYYY-MM-DD) and the time as
// HH:MM:SS. A one-digit hour is accepted and stored padded.
var l2tLayouts = []string{
	"01/02/2006 15:04:05",
	"2006-01-02 15:04:05",
	"1/2/2006 15:04:05",
}

// l2tDatetime builds the stored datetime from an L2T CSV row's date and time
// columns. Both must be real: a good date with a bad time is not given a
// made-up midnight. When both are empty or a zero date, the result is empty
// (no time). Anything else comes back as the two values as written, and the
// import gate stores that event with no time, counts it, and keeps the text.
func l2tDatetime(dateStr, timeStr string) string {
	dateStr, timeStr = strings.TrimSpace(dateStr), strings.TrimSpace(timeStr)
	if timeparse.IsEmpty(dateStr) && (timeparse.IsEmpty(timeStr) || timeStr == "00:00:00") {
		return ""
	}
	raw := strings.TrimSpace(dateStr + " " + timeStr)
	t, kind := timeparse.ParseIn(raw, l2tLayouts...)
	switch kind {
	case timeparse.Valid:
		return timeparse.Format(t)
	case timeparse.Empty:
		return ""
	}
	return raw
}

// reformatDate converts an L2T CSV date to YYYY-MM-DD for the date filter. It
// returns "0000-00-00" when the value is not a date, which no range includes.
func reformatDate(dateStr string) string {
	t, kind := timeparse.ParseIn(strings.TrimSpace(dateStr)+" 00:00:00", l2tLayouts...)
	if kind != timeparse.Valid {
		return "0000-00-00"
	}
	return t.Format("2006-01-02")
}

// nullStripper wraps a reader and strips null bytes from the stream.
// The original Python code does this to prevent csv.reader errors.
type nullStripper struct {
	r io.Reader
}

func newNullStripper(r io.Reader) io.Reader {
	return &nullStripper{r: r}
}

func (ns *nullStripper) Read(p []byte) (int, error) {
	n, err := ns.r.Read(p)
	if n > 0 {
		// Replace null bytes in place
		cleaned := strings.ReplaceAll(string(p[:n]), "\x00", "")
		copy(p, cleaned)
		n = len(cleaned)
	}
	return n, err
}
