package main

import (
	"encoding/csv"
	"fmt"
	"os"

	"github.com/cdtdelta/4n6time/internal/csvparser"
	"github.com/cdtdelta/4n6time/internal/model"
)

// importFileColumn is the export column that names each event's source file.
const importFileColumn = "import_file"

// exportExtraColumns are the event fields written after import_file. They
// were added in v0.20.0 at the end of the row, so the columns that came
// before keep their positions.
var exportExtraColumns = []string{
	"URL", "record_number", "event_identifier", "event_type",
	"source_name", "user_sid", "computer_name",
}

// exportNumericColumns are the columns that hold a number the app formats
// itself. They are never made formula-safe: a negative offset must stay a
// number.
var exportNumericColumns = map[string]bool{
	"offset": true, "store_number": true, "store_index": true,
	"vss_store_number": true, "bookmark": true,
}

// exportColumns returns the export header: the csvparser columns, then
// import_file, then exportExtraColumns.
func exportColumns() []string {
	cols := append(csvparser.ExportHeader(), importFileColumn)
	return append(cols, exportExtraColumns...)
}

// exportOptions controls how writeExportCSV writes cells.
type exportOptions struct {
	// FormulaSafe prefixes text cells a spreadsheet would run as a formula
	// (see formulaSafeCell).
	FormulaSafe bool
}

// formulaSafeCell returns s with a leading single quote when a spreadsheet
// would read s as a formula, and whether it changed s. Excel, LibreOffice
// and Google Sheets treat a cell that starts with =, +, - or @ as a formula,
// and a leading tab or carriage return can hide one of those. Evidence text
// such as a file name, a command line or a URL can start that way, and a
// formula can read other cells, fetch a URL or, in older Excel, start a
// program. The single quote makes the spreadsheet show the cell as text.
//
// The prefix changes the exported text, so it is counted and reported, and
// the setting can be turned off for an export that another tool will read.
func formulaSafeCell(s string) (string, bool) {
	if s == "" {
		return s, false
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s, true
	}
	return s, false
}

// writeExportCSV writes events in export format (see exportColumns).
// Cells that would run as a formula in a spreadsheet are prefixed when
// opts.FormulaSafe is set; the count of prefixed cells is returned.
func writeExportCSV(path string, events []*model.Event, importFiles map[int64]string, opts exportOptions) (int, error) {
	w, err := newExportWriter(path, importFiles, opts)
	if err != nil {
		return 0, err
	}
	defer w.Abort()
	for _, e := range events {
		if err := w.Write(e); err != nil {
			return 0, err
		}
	}
	return w.Close()
}

// exportPartSuffix marks an export that is still being written.
const exportPartSuffix = ".part"

// exportWriter writes an export one event at a time. It writes to a file
// beside the target and moves it into place in Close, so a failed or
// cancelled export never leaves half a file under the name the examiner
// chose, and never replaces a file that was there before.
type exportWriter struct {
	path, partPath string
	f              *os.File
	writer         *csv.Writer
	cols           []string
	importFiles    map[int64]string
	opts           exportOptions
	prefixed       int
	rows           int
	done           bool
}

func newExportWriter(path string, importFiles map[int64]string, opts exportOptions) (*exportWriter, error) {
	partPath := path + exportPartSuffix
	f, err := os.OpenFile(partPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return nil, fmt.Errorf("creating file: %w", err)
	}
	w := &exportWriter{
		path: path, partPath: partPath, f: f,
		writer: csv.NewWriter(f), cols: exportColumns(),
		importFiles: importFiles, opts: opts,
	}
	if err := w.writer.Write(w.cols); err != nil {
		w.Abort()
		return nil, fmt.Errorf("writing header: %w", err)
	}
	return w, nil
}

// Write appends one event.
func (w *exportWriter) Write(e *model.Event) error {
	row := append(csvparser.ExportRow(e), importFileFor(e, w.importFiles),
		e.URL, e.RecordNumber, e.EventID, e.EventType,
		e.SourceName, e.UserSID, e.ComputerName)
	if w.opts.FormulaSafe {
		for i, cell := range row {
			if exportNumericColumns[w.cols[i]] {
				continue
			}
			if safe, changed := formulaSafeCell(cell); changed {
				row[i] = safe
				w.prefixed++
			}
		}
	}
	if err := w.writer.Write(row); err != nil {
		return fmt.Errorf("writing row: %w", err)
	}
	w.rows++
	return nil
}

// Close finishes the file, moves it to its name and returns the number of
// cells the formula-safe prefix touched.
func (w *exportWriter) Close() (int, error) {
	if w.done {
		return w.prefixed, nil
	}
	defer w.Abort()
	w.writer.Flush()
	if err := w.writer.Error(); err != nil {
		return 0, fmt.Errorf("flushing CSV: %w", err)
	}
	if err := w.f.Close(); err != nil {
		return 0, fmt.Errorf("closing file: %w", err)
	}
	if err := os.Rename(w.partPath, w.path); err != nil {
		return 0, fmt.Errorf("moving the export into place: %w", err)
	}
	w.done = true
	return w.prefixed, nil
}

// Abort discards an export that was not closed. After Close it does nothing.
func (w *exportWriter) Abort() {
	if w.done {
		return
	}
	w.done = true
	w.f.Close()
	os.Remove(w.partPath)
}

// importFileFor returns the source filename for e, or "" when e has no import.
func importFileFor(e *model.Event, importFiles map[int64]string) string {
	if e.ImportID == 0 {
		return ""
	}
	return importFiles[e.ImportID]
}
