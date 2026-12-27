package main

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
	"github.com/cdtdelta/4n6time/internal/model"
)

// Parity harness.
//
// One fixture of awkward values and one list of requests, each run through a
// surface that answers a query (grid, total, CSV export, histogram, date
// range, filter values). Every result is checked two ways:
//
//   - against the expected answer for the case, on SQLite and on PostgreSQL;
//   - SQLite against PostgreSQL, for cases with no single expected answer yet.
//
// A result that is wrong today and has a finding written down for it is listed
// in parityKnown, and the test passes while it stays wrong. The test fails when
// a result is wrong and not listed, and also when a listed result turns
// correct, so the list cannot go stale. A fix removes its line from the list.
//
// SQLite always runs. PostgreSQL and the cross-database comparison run when
// TEST_PG_DSN is set:
//
//	TEST_PG_DSN='host=localhost port=5432 user=postgres password=... sslmode=disable' \
//	    go test -run 'TestParity' .
//
// The notes matrix (notes_matrix_test.go) covers filter logic over examiner
// notes in depth. This harness covers the kinds of value and the surfaces the
// matrix leaves out.

// parityRow is one fixture row. The description is unique and is the row's
// key in every result.
type parityRow struct {
	datetime string
	host     string
	source   string
	filename string
	desc     string
	offset   int64
}

// parityEvidence holds the awkward values: mixed case, LIKE wildcards in the
// data, two rows on one timestamp, a date before 1970, a zeroed date,
// text that is not a time, and non-ASCII text.
var parityEvidence = []parityRow{
	{"2024-03-01 10:00:00", "HOST-A", "EVT", "ps.evtx", "PowerShell started", 10},
	{"2024-03-01 10:00:00", "host-a", "EVT", "ps.evtx", "powershell encoded command", 20},
	{"2024-03-02 09:30:00", "HOST-B", "FILE", "a_b.txt", "copy 100% complete", 30},
	{"2024-03-03 09:30:00", "HOST-B", "FILE", "axb.txt", "copy 1000 done", 40},
	{"1965-07-04 12:00:00", "HOST-C", "FILE", "old.doc", "pre-epoch event", 50},
	{"0000-00-00 00:00:00", "HOST-C", "FILE", "nodate.doc", "undated event", 60},
	{"2024-03-04 08:00:00", "HOST-D", "WEBHIST", "café.html", "Überprüfung café", 70},
	{"not a time", "HOST-C", "FILE", "junk.doc", "junk datetime event", 80},
}

// parityNotes are the examiner notes in the fixture.
var parityNotes = []parityRow{
	{datetime: "2024-03-02 12:00:00", desc: "note: powershell reviewed"},
}

// parityCase is one request through one surface. run returns the result as
// lines; an error is a result too and is reported as one "ERROR" line, since a
// request that fails on one database and runs on the other is a difference.
type parityCase struct {
	name string
	// want is the expected result on both databases. nil means there is no
	// single expected answer yet, and only the two databases are compared.
	want []string
	run  func(app *App, dir string) ([]string, error)
}

// parityKnown lists the results that are wrong today, by case and by check:
// "@sqlite" and "@postgres" are the checks against want, and "@parity" is
// SQLite against PostgreSQL. The value is the finding in the code review plan.
var parityKnown = map[string]string{
	"export keyword lowercase@postgres":    "Q1: keyword search is case-sensitive on PostgreSQL",
	"grid keyword lowercase@postgres":      "Q1: keyword search is case-sensitive on PostgreSQL",
	"grid host contains@postgres":          "Q1: LIKE filters are case-sensitive on PostgreSQL",
	"grid offset contains@postgres":        "Q2: LIKE on an integer column fails on PostgreSQL",
	"grid keyword percent@sqlite":          "Q3: % in search text is a wildcard",
	"grid keyword percent@postgres":        "Q3: % in search text is a wildcard",
	"grid filename underscore@sqlite":      "Q3: _ in search text is a wildcard",
	"grid filename underscore@postgres":    "Q3: _ in search text is a wildcard",
	"grid date from@parity":                "Q4: undated rows pass a from-date filter on one database only",
	"date range@sqlite":                    "Q5: dates before 1970 are left out of the date range",
	"date range@postgres":                  "Q5: dates before 1970 are left out of the date range",
	"histogram all@sqlite":                 "Q5: dates before 1970 are left out of the histogram",
	"histogram all@postgres":               "Q5: dates before 1970 are left out of the histogram",
	"grid keyword non-ascii case@sqlite":   "Q1: SQLite LIKE folds case for ASCII only",
	"grid keyword non-ascii case@postgres": "Q1: keyword search is case-sensitive on PostgreSQL",
}

func parityAllDescs() []string {
	var out []string
	for _, r := range parityEvidence {
		out = append(out, r.desc)
	}
	for _, n := range parityNotes {
		out = append(out, n.desc)
	}
	sort.Strings(out)
	return out
}

func parityCases() []parityCase {
	simple := func(mod func(*QueryRequest)) QueryRequest {
		req := QueryRequest{Logic: "AND", OrderBy: "datetime", Page: 1, PageSize: 1000, SearchMode: "simple"}
		if mod != nil {
			mod(&req)
		}
		return req
	}
	grid := func(mod func(*QueryRequest)) func(*App, string) ([]string, error) {
		return func(app *App, _ string) ([]string, error) {
			res, err := app.QueryEvents(simple(mod))
			if err != nil {
				return nil, err
			}
			out := []string{fmt.Sprintf("total=%d", res.TotalCount)}
			var descs []string
			for _, e := range res.Events {
				descs = append(descs, e.Desc)
			}
			sort.Strings(descs)
			return append(out, descs...), nil
		}
	}
	rows := func(descs ...string) []string {
		sort.Strings(descs)
		return append([]string{fmt.Sprintf("total=%d", len(descs))}, descs...)
	}

	return []parityCase{
		{
			name: "grid all",
			want: rows(parityAllDescs()...),
			run:  grid(nil),
		},
		{
			name: "grid keyword lowercase",
			want: rows("PowerShell started", "powershell encoded command", "note: powershell reviewed"),
			run:  grid(func(r *QueryRequest) { r.SearchText = "powershell" }),
		},
		{
			name: "grid host contains",
			want: rows("PowerShell started", "powershell encoded command"),
			run: grid(func(r *QueryRequest) {
				r.Filters = []FilterItem{{Field: "host", Operator: "LIKE", Value: "host-a"}}
			}),
		},
		{
			name: "grid offset contains",
			want: rows("PowerShell started"),
			run: grid(func(r *QueryRequest) {
				r.Filters = []FilterItem{{Field: "offset", Operator: "LIKE", Value: "10"}}
			}),
		},
		{
			name: "grid keyword percent",
			want: rows("copy 100% complete"),
			run:  grid(func(r *QueryRequest) { r.SearchText = "100%" }),
		},
		{
			name: "grid filename underscore",
			want: rows("copy 100% complete"),
			run: grid(func(r *QueryRequest) {
				r.Filters = []FilterItem{{Field: "filename", Operator: "LIKE", Value: "a_b"}}
			}),
		},
		{
			name: "grid keyword non-ascii",
			want: rows("Überprüfung café"),
			run:  grid(func(r *QueryRequest) { r.SearchText = "café" }),
		},
		{
			name: "grid keyword non-ascii case",
			want: rows("Überprüfung café"),
			run:  grid(func(r *QueryRequest) { r.SearchText = "überprüfung" }),
		},
		{
			// Whether an undated row belongs in a from-date result is settled
			// with the single "no time" value, so there is no want yet.
			name: "grid date from",
			run:  grid(func(r *QueryRequest) { r.DateFrom = "2024-03-02" }),
		},
		{
			name: "grid date range",
			want: rows("copy 100% complete", "note: powershell reviewed", "copy 1000 done"),
			run: grid(func(r *QueryRequest) {
				r.DateFrom, r.DateTo = "2024-03-02", "2024-03-03"
			}),
		},
		{
			name: "grid equal timestamps",
			want: rows("PowerShell started", "powershell encoded command"),
			run: grid(func(r *QueryRequest) {
				r.DateFrom, r.DateTo = "2024-03-01", "2024-03-01"
			}),
		},
		{
			name: "export all",
			want: parityAllDescs(),
			run: func(app *App, dir string) ([]string, error) {
				return parityExport(app, dir, simple(nil))
			},
		},
		{
			name: "export keyword lowercase",
			want: []string{"PowerShell started", "note: powershell reviewed", "powershell encoded command"},
			run: func(app *App, dir string) ([]string, error) {
				return parityExport(app, dir, simple(func(r *QueryRequest) { r.SearchText = "powershell" }))
			},
		},
		{
			// Six dated evidence rows (the zeroed date and the junk text are not
			// times) and one note.
			name: "histogram all",
			want: []string{"evidence=6 notes=1"},
			run: func(app *App, _ string) ([]string, error) {
				buckets, err := app.GetTimelineHistogram(simple(nil))
				if err != nil {
					return nil, err
				}
				var ev, notes int64
				for _, b := range buckets {
					ev += b.Count
					notes += b.NotesCount
				}
				return []string{fmt.Sprintf("evidence=%d notes=%d", ev, notes)}, nil
			},
		},
		{
			name: "date range",
			want: []string{"min=1965-07-04", "max=2024-03-04"},
			run: func(app *App, _ string) ([]string, error) {
				mm, err := app.GetMinMaxDate()
				if err != nil {
					return nil, err
				}
				if len(mm) != 2 {
					return nil, fmt.Errorf("GetMinMaxDate returned %d values", len(mm))
				}
				return []string{"min=" + parityDay(mm[0]), "max=" + parityDay(mm[1])}, nil
			},
		},
		{
			name: "filter values host",
			want: []string{"HOST-A=1", "HOST-B=2", "HOST-C=3", "HOST-D=1", "host-a=1"},
			run: func(app *App, _ string) ([]string, error) {
				vals, err := app.GetDistinctValues("host")
				if err != nil {
					return nil, err
				}
				var out []string
				for v, n := range vals {
					if v == "" {
						continue
					}
					out = append(out, fmt.Sprintf("%s=%d", v, n))
				}
				sort.Strings(out)
				return out, nil
			},
		},
	}
}

// parityDay returns the date part of a datetime in either display form.
func parityDay(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

// parityExport runs the CSV export and returns the sorted descriptions.
func parityExport(app *App, dir string, req QueryRequest) ([]string, error) {
	path := filepath.Join(dir, "parity_export.csv")
	if _, err := app.exportCSVTo(path, req, func(string) {}); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, fmt.Errorf("export is empty")
	}
	col := -1
	for i, h := range recs[0] {
		if h == "desc" {
			col = i
		}
	}
	if col < 0 {
		return nil, fmt.Errorf("export header has no desc column: %v", recs[0])
	}
	var out []string
	for _, r := range recs[1:] {
		out = append(out, r[col])
	}
	sort.Strings(out)
	return out, nil
}

// parityBuild loads the fixture through the same store calls an import uses.
func parityBuild(t *testing.T, store database.Store, driver string) *App {
	t.Helper()
	app := &App{store: store, driver: driver}
	events := make([]*model.Event, 0, len(parityEvidence))
	for _, r := range parityEvidence {
		events = append(events, &model.Event{
			Datetime: r.datetime, Host: r.host, Source: r.source, SourceType: r.source,
			Filename: r.filename, Desc: r.desc, Offset: r.offset,
		})
	}
	if _, err := store.InsertEvents(events, nil); err != nil {
		t.Fatalf("parity fixture: InsertEvents: %v", err)
	}
	for _, n := range parityNotes {
		if _, err := app.AddExaminerNote(n.datetime, n.desc); err != nil {
			t.Fatalf("parity fixture: AddExaminerNote: %v", err)
		}
	}
	return app
}

func parityRun(app *App, dir string, c parityCase) []string {
	got, err := c.run(app, dir)
	if err != nil {
		return []string{"ERROR"}
	}
	return got
}

func parityShow(lines []string) string { return "[" + strings.Join(lines, " | ") + "]" }

func paritySame(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// parityCheck reports one check. ok is whether the result is right; key is the
// parityKnown key for the check.
func parityCheck(t *testing.T, key string, ok bool, detail string) {
	t.Helper()
	finding, known := parityKnown[key]
	switch {
	case ok && known:
		t.Errorf("%s: now correct. Remove its line from parityKnown (%s)", key, finding)
	case !ok && known:
		t.Logf("%s: known difference, %s", key, finding)
	case !ok:
		t.Errorf("%s: %s", key, detail)
	}
}

// parityCheckWant checks every case with a want on one database.
func parityCheckWant(t *testing.T, app *App, backend string) map[string][]string {
	t.Helper()
	dir := t.TempDir()
	results := map[string][]string{}
	for _, c := range parityCases() {
		got := parityRun(app, dir, c)
		results[c.name] = got
		if c.want == nil {
			continue
		}
		parityCheck(t, c.name+"@"+backend, paritySame(c.want, got),
			fmt.Sprintf("want %s, got %s", parityShow(c.want), parityShow(got)))
	}
	return results
}

func paritySQLiteApp(t *testing.T) *App {
	t.Helper()
	store, err := database.CreateSQLite(filepath.Join(t.TempDir(), "parity.db"), nil)
	if err != nil {
		t.Fatalf("CreateSQLite: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return parityBuild(t, store, "sqlite")
}

// TestParitySQLite checks every case against its expected result on SQLite.
func TestParitySQLite(t *testing.T) {
	parityCheckWant(t, paritySQLiteApp(t), "sqlite")
}

// TestParityPostgres checks every case against its expected result on
// PostgreSQL, then compares each PostgreSQL result with the SQLite one.
func TestParityPostgres(t *testing.T) {
	store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
	if err != nil {
		t.Fatalf("CreatePostgres: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	pg := parityCheckWant(t, parityBuild(t, store, "postgres"), "postgres")

	sqliteApp := paritySQLiteApp(t)
	dir := t.TempDir()
	for _, c := range parityCases() {
		if c.want != nil {
			// Both databases are already held to the same want.
			continue
		}
		lite := parityRun(sqliteApp, dir, c)
		parityCheck(t, c.name+"@parity", paritySame(lite, pg[c.name]),
			fmt.Sprintf("SQLite %s, PostgreSQL %s", parityShow(lite), parityShow(pg[c.name])))
	}
}

// TestParityKnownNamesCases fails when parityKnown names a case or a check
// that does not exist, so a renamed case cannot leave a dead entry behind.
func TestParityKnownNamesCases(t *testing.T) {
	cases := map[string]parityCase{}
	for _, c := range parityCases() {
		if _, dup := cases[c.name]; dup {
			t.Errorf("duplicate case name %q", c.name)
		}
		cases[c.name] = c
	}
	for key := range parityKnown {
		i := strings.LastIndex(key, "@")
		if i < 0 {
			t.Errorf("parityKnown key %q has no @check", key)
			continue
		}
		name, check := key[:i], key[i+1:]
		c, ok := cases[name]
		if !ok {
			t.Errorf("parityKnown key %q names no case", key)
			continue
		}
		switch check {
		case "sqlite", "postgres":
			if c.want == nil {
				t.Errorf("parityKnown key %q: case has no want to check", key)
			}
		case "parity":
			if c.want != nil {
				t.Errorf("parityKnown key %q: case has a want, so it is not compared across databases", key)
			}
		default:
			t.Errorf("parityKnown key %q: unknown check %q", key, check)
		}
	}
}
