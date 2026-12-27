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
// importFiles maps an import ID to the source filename; events with ImportID
// 0, or with an ID missing from the map, get an empty import_file. The raw
// import ID is not exported. It returns the number of cells that were
// prefixed to make them formula-safe, which is 0 when opts.FormulaSafe is off.
func writeExportCSV(path string, events []*model.Event, importFiles map[int64]string, opts exportOptions) (int, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return 0, fmt.Errorf("creating file: %w", err)
	}
	defer f.Close()

	cols := exportColumns()
	writer := csv.NewWriter(f)
	if err := writer.Write(cols); err != nil {
		return 0, fmt.Errorf("writing header: %w", err)
	}

	prefixed := 0
	for _, e := range events {
		row := append(csvparser.ExportRow(e), importFileFor(e, importFiles),
			e.URL, e.RecordNumber, e.EventID, e.EventType,
			e.SourceName, e.UserSID, e.ComputerName)
		if opts.FormulaSafe {
			for i, cell := range row {
				if exportNumericColumns[cols[i]] {
					continue
				}
				if safe, changed := formulaSafeCell(cell); changed {
					row[i] = safe
					prefixed++
				}
			}
		}
		if err := writer.Write(row); err != nil {
			return 0, fmt.Errorf("writing row: %w", err)
		}
	}

	writer.Flush()
	if err := writer.Error(); err != nil {
		return 0, fmt.Errorf("flushing CSV: %w", err)
	}
	return prefixed, nil
}

// importFileFor returns the source filename for e, or "" when e has no import.
func importFileFor(e *model.Event, importFiles map[int64]string) string {
	if e.ImportID == 0 {
		return ""
	}
	return importFiles[e.ImportID]
}
