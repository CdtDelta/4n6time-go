package main

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
)

// importNoTimeCSV is a psort dynamic CSV with two dated events, one written
// with a UTC offset, and three with no usable time.
const importNoTimeCSV = "datetime,timestamp_desc,source,source_long,message,parser,display_name,tag\n" +
	"2024-02-03T10:00:00+00:00,Creation Time,FILE,File stat,dated utc,filestat,OS:/f,-\n" +
	"2024-02-03T10:00:00-05:00,Creation Time,FILE,File stat,dated offset,filestat,OS:/f,-\n" +
	"garbage value that is long enough,Creation Time,FILE,File stat,junk text,filestat,OS:/f,-\n" +
	"2024-13-45T99:99:99+00:00,Creation Time,FILE,File stat,impossible date,filestat,OS:/f,-\n" +
	"Not a time,Creation Time,FILE,File stat,not a time,filestat,OS:/f,-\n"

// TestImportNoTimeIsTheSameOnBothDatabases imports the same file into SQLite
// and PostgreSQL and checks that events with no time are stored and found the
// same way on both: an empty datetime, found by "datetime IS NULL", outside
// every date range, and counted in the import's summary.
func TestImportNoTimeIsTheSameOnBothDatabases(t *testing.T) {
	check := func(t *testing.T, app *App) {
		path := writeImportFile(t, filepath.Join(t.TempDir(), "dynamic.csv"), importNoTimeCSV)
		if _, err := app.ImportCSV(path, ""); err != nil {
			t.Fatalf("ImportCSV: %v", err)
		}

		all, err := app.QueryEvents(QueryRequest{Page: 1, PageSize: 100})
		if err != nil {
			t.Fatalf("QueryEvents: %v", err)
		}
		got := map[string]string{}
		for _, e := range all.Events {
			got[e.Desc] = e.Datetime
		}
		want := map[string]string{
			"dated utc":       "2024-02-03T10:00:00Z",
			"dated offset":    "2024-02-03T15:00:00Z",
			"junk text":       "",
			"impossible date": "",
			"not a time":      "",
		}
		if len(got) != len(want) {
			t.Errorf("events: %v", got)
		}
		for desc, dt := range want {
			if got[desc] != dt {
				t.Errorf("%s: datetime %q, want %q", desc, got[desc], dt)
			}
		}

		descs := func(r *QueryResponse) string {
			var out []string
			for _, e := range r.Events {
				out = append(out, e.Desc)
			}
			sort.Strings(out)
			return strings.Join(out, ", ")
		}

		// Advanced search finds the undated events on both databases.
		undated, err := app.AdvancedSearch(advancedReq("datetime IS NULL", 1, 100))
		if err != nil {
			t.Fatalf("AdvancedSearch(datetime IS NULL): %v", err)
		}
		if got := descs(undated); got != "impossible date, junk text, not a time" {
			t.Errorf("datetime IS NULL found: %s", got)
		}

		// A date range holds only dated events, however wide it is.
		ranged, err := app.QueryEvents(QueryRequest{Page: 1, PageSize: 100, DateFrom: "0001-01-01 00:00:00", DateTo: "9999-12-31 23:59:59"})
		if err != nil {
			t.Fatalf("QueryEvents with a date range: %v", err)
		}
		if got := descs(ranged); got != "dated offset, dated utc" {
			t.Errorf("date range found: %s", got)
		}

		// The text that was not a time is kept on the event.
		for _, e := range all.Events {
			if e.Desc == "junk text" && !strings.Contains(e.Extra, "unparsed_datetime: garbage value that is long enough") {
				t.Errorf("junk text: extra %q does not keep the original value", e.Extra)
			}
		}

		records, err := app.GetImports()
		if err != nil || len(records) != 1 {
			t.Fatalf("GetImports: %v, %d records", err, len(records))
		}
		s := records[0].Summary
		if s == nil {
			t.Fatal("the import record has no summary")
		}
		if s.Dated != 2 || s.Undated != 3 || s.Unparseable != 2 ||
			s.Earliest != "2024-02-03 10:00:00" || s.Latest != "2024-02-03 15:00:00" {
			t.Errorf("summary %+v", *s)
		}
	}

	t.Run("sqlite", func(t *testing.T) {
		check(t, newImportTestApp(t))
	})
	t.Run("postgres", func(t *testing.T) {
		store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
		if err != nil {
			t.Fatalf("CreatePostgres: %v", err)
		}
		t.Cleanup(func() { store.Close() })
		check(t, &App{store: store, driver: "postgres"})
	})
}
