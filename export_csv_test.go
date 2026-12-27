package main

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/cdtdelta/4n6time/internal/model"
)

// wantExportHeader is the export column list. The first 23 names are the
// original export columns in their original order, import_file is column 24,
// and the fields added in v0.20.0 follow, so no earlier column moved.
var wantExportHeader = []string{
	"datetime", "timezone", "MACB", "source", "sourcetype", "type",
	"user", "host", "desc", "filename", "inode", "notes", "format",
	"extra", "reportnotes", "inreport", "tag", "color",
	"offset", "store_number", "store_index", "vss_store_number", "bookmark",
	"import_file",
	"URL", "record_number", "event_identifier", "event_type",
	"source_name", "user_sid", "computer_name",
}

// importFileIndex is the position of import_file in an export row.
const importFileIndex = 23

func readExportCSV(t *testing.T, path string) [][]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatalf("reading exported CSV: %v", err)
	}
	return rows
}

func TestWriteEventsCSVAppendsImportFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.csv")
	events := []*model.Event{
		{Datetime: "2025-01-01 00:00:00", Source: "FILE", Desc: "attributed", Bookmark: 1, ImportID: 2},
		{Datetime: "2025-01-02 00:00:00", Source: "FILE", Desc: "unattributed", ImportID: 0},
		{Datetime: "2025-01-03 00:00:00", Source: "FILE", Desc: "dangling", ImportID: 9},
		{Datetime: "2025-01-04 00:00:00", Source: "FILE", Desc: "comma, and \"quote\"", ImportID: 2},
	}
	importFiles := map[int64]string{2: "ul.jsonl, with comma.jsonl"}

	if _, err := writeExportCSV(path, events, importFiles, exportOptions{}); err != nil {
		t.Fatalf("writeExportCSV: %v", err)
	}
	rows := readExportCSV(t, path)

	if len(rows) != 1+len(events) {
		t.Fatalf("got %d rows, want header plus %d events", len(rows), len(events))
	}
	if !reflect.DeepEqual(rows[0], wantExportHeader) {
		t.Errorf("header = %v\nwant %v", rows[0], wantExportHeader)
	}

	last := importFileIndex
	if got := rows[1][last]; got != "ul.jsonl, with comma.jsonl" {
		t.Errorf("import_file for ImportID 2 = %q", got)
	}
	if got := rows[2][last]; got != "" {
		t.Errorf("import_file for ImportID 0 = %q, want empty", got)
	}
	if got := rows[3][last]; got != "" {
		t.Errorf("import_file for ImportID missing from map = %q, want empty", got)
	}
	if rows[4][8] != "comma, and \"quote\"" {
		t.Errorf("desc with comma and quote did not round trip: %q", rows[4][8])
	}

	// Existing columns keep their values; the raw import ID is not one of them.
	if rows[1][0] != "2025-01-01 00:00:00" || rows[1][3] != "FILE" || rows[1][22] != "1" {
		t.Errorf("existing columns changed: datetime=%q source=%q bookmark=%q",
			rows[1][0], rows[1][3], rows[1][22])
	}
	for _, r := range rows[1:] {
		if len(r) != len(wantExportHeader) {
			t.Fatalf("row has %d columns, want %d", len(r), len(wantExportHeader))
		}
	}
}

func TestWriteExportCSVExtraFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.csv")
	events := []*model.Event{{
		Datetime: "2025-01-01 00:00:00", Source: "EVT", Desc: "logon",
		URL: "https://example.test/a", RecordNumber: "4711", EventID: "4624", EventType: "Information",
		SourceName: "Microsoft-Windows-Security-Auditing", UserSID: "S-1-5-18", ComputerName: "WS01",
	}}
	if _, err := writeExportCSV(path, events, nil, exportOptions{}); err != nil {
		t.Fatalf("writeExportCSV: %v", err)
	}
	rows := readExportCSV(t, path)
	got := map[string]string{}
	for i, name := range rows[0] {
		got[name] = rows[1][i]
	}
	want := map[string]string{
		"URL": "https://example.test/a", "record_number": "4711", "event_identifier": "4624",
		"event_type": "Information", "source_name": "Microsoft-Windows-Security-Auditing",
		"user_sid": "S-1-5-18", "computer_name": "WS01",
	}
	for name, v := range want {
		if got[name] != v {
			t.Errorf("%s = %q, want %q", name, got[name], v)
		}
	}
}

func TestFormulaSafeCell(t *testing.T) {
	cases := []struct {
		in, want string
		changed  bool
	}{
		{"", "", false},
		{"plain text", "plain text", false},
		{"C:\\Windows\\cmd.exe", "C:\\Windows\\cmd.exe", false},
		{"=HYPERLINK(\"http://evil.test\",\"click\")", "'=HYPERLINK(\"http://evil.test\",\"click\")", true},
		{"=cmd|' /C calc'!A0", "'=cmd|' /C calc'!A0", true},
		{"+1+1", "'+1+1", true},
		{"-2+3", "'-2+3", true},
		{"@SUM(A1:A2)", "'@SUM(A1:A2)", true},
		{"\t=1+1", "'\t=1+1", true},
		{"\r=1+1", "'\r=1+1", true},
		{" =1+1", " =1+1", false},
		{"a=b", "a=b", false},
		{"'already quoted", "'already quoted", false},
	}
	for _, c := range cases {
		got, changed := formulaSafeCell(c.in)
		if got != c.want || changed != c.changed {
			t.Errorf("formulaSafeCell(%q) = %q, %t; want %q, %t", c.in, got, changed, c.want, c.changed)
		}
	}
}

func TestWriteExportCSVFormulaSafe(t *testing.T) {
	events := []*model.Event{
		{Datetime: "2025-01-01 00:00:00", Source: "FILE", Filename: "=cmd|' /C calc'!A0", Desc: "+plus", Offset: -5, ImportID: 1},
		{Datetime: "2025-01-02 00:00:00", Source: "FILE", Filename: "normal.txt", Desc: "@mention", User: "-dash"},
	}
	importFiles := map[int64]string{1: "=evil.csv"}

	col := func(rows [][]string, row int, name string) string {
		for i, h := range rows[0] {
			if h == name {
				return rows[row][i]
			}
		}
		t.Fatalf("no column %s", name)
		return ""
	}

	safePath := filepath.Join(t.TempDir(), "safe.csv")
	n, err := writeExportCSV(safePath, events, importFiles, exportOptions{FormulaSafe: true})
	if err != nil {
		t.Fatalf("writeExportCSV: %v", err)
	}
	if n != 5 {
		t.Errorf("prefixed %d cells, want 5", n)
	}
	rows := readExportCSV(t, safePath)
	for _, c := range []struct {
		row        int
		name, want string
	}{
		{1, "filename", "'=cmd|' /C calc'!A0"},
		{1, "desc", "'+plus"},
		{1, "import_file", "'=evil.csv"},
		{1, "offset", "-5"}, // a number the app wrote, left as a number
		{1, "datetime", "2025-01-01 00:00:00"},
		{2, "filename", "normal.txt"},
		{2, "desc", "'@mention"},
		{2, "user", "'-dash"},
	} {
		if got := col(rows, c.row, c.name); got != c.want {
			t.Errorf("formula-safe row %d %s = %q, want %q", c.row, c.name, got, c.want)
		}
	}

	rawPath := filepath.Join(t.TempDir(), "raw.csv")
	n, err = writeExportCSV(rawPath, events, importFiles, exportOptions{})
	if err != nil {
		t.Fatalf("writeExportCSV: %v", err)
	}
	if n != 0 {
		t.Errorf("prefixed %d cells with formula-safe off, want 0", n)
	}
	rows = readExportCSV(t, rawPath)
	if got := col(rows, 1, "filename"); got != "=cmd|' /C calc'!A0" {
		t.Errorf("raw filename = %q, want it exactly as stored", got)
	}
}
