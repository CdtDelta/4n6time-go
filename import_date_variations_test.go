package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
)

// One impossible date used to fail the whole PostgreSQL import.
func TestImportImpossibleDatePostgres(t *testing.T) {
	store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
	if err != nil {
		t.Fatalf("CreatePostgres: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	app := &App{store: store, driver: "postgres"}

	path := writeImportFile(t, filepath.Join(t.TempDir(), "dynamic.csv"),
		"datetime,timestamp_desc,source,source_long,message,parser,display_name,tag\n"+
			"2024-02-31T04:50:00,Creation Time,LOG,Log,impossible,p,x,-\n"+
			"2024-01-15T04:50:00-05:00,Creation Time,LOG,Log,offset,p,x,-\n")
	if _, err := app.ImportCSV(path, ""); err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	result, err := app.QueryEvents(QueryRequest{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("QueryEvents: %v", err)
	}
	want := map[string]string{"impossible": "", "offset": "2024-01-15T09:50:00Z"}
	if len(result.Events) != len(want) {
		t.Fatalf("got %d events, want %d", len(result.Events), len(want))
	}
	for _, e := range result.Events {
		if e.Datetime != want[e.Desc] {
			t.Errorf("%s datetime = %q, want %q", e.Desc, e.Datetime, want[e.Desc])
		}
	}
}

func TestImportL2TCSVWarnsWhenNotUTC(t *testing.T) {
	const header = "date,time,timezone,MACB,source,sourcetype,type,user,host,short,desc,version,filename,inode,notes,format,extra\n"
	row := func(zone string) string {
		return "01/15/2024,04:50:00," + zone + ",M...,LOG,Log,Creation Time,-,-,s,d,2,f,-,-,p,-\n"
	}
	tests := []struct {
		name, content string
		want          []string
	}{
		{"utc", header + row("UTC") + row("-"), nil},
		{"mixed", header + row("UTC") + row("EST") + row("EDT") + row("EST"), []string{"3 event(s)", "EDT, EST"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := writeImportFile(t, filepath.Join(t.TempDir(), "l2t.csv"), tc.content)
			info, err := newImportTestApp(t).ImportCSV(path, "")
			if err != nil {
				t.Fatalf("ImportCSV: %v", err)
			}
			if tc.want == nil && info.ImportWarning != "" {
				t.Errorf("unexpected warning %q", info.ImportWarning)
			}
			for _, want := range tc.want {
				if !strings.Contains(info.ImportWarning, want) {
					t.Errorf("warning %q does not contain %q", info.ImportWarning, want)
				}
			}
		})
	}
}
