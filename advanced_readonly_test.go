package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cdtdelta/4n6time/internal/database"
	"github.com/cdtdelta/4n6time/internal/model"
)

// Advanced search runs SQL the user typed. These tests hold the two layers
// that keep it from changing evidence: the clause check (ValidateRawWhere),
// and the store's read-only path, which is tested on its own with statements
// the clause check would never let through.

// roApps returns an app per database with three evidence rows. SQLite
// always; PostgreSQL when TEST_PG_DSN is set.
func roApps(t *testing.T) map[string]*App {
	t.Helper()
	apps := map[string]*App{}

	lite, err := database.CreateSQLite(filepath.Join(t.TempDir(), "ro.db"), nil)
	if err != nil {
		t.Fatalf("CreateSQLite: %v", err)
	}
	t.Cleanup(func() { lite.Close() })
	apps["sqlite"] = &App{store: lite, driver: "sqlite"}

	if roHavePG() {
		pg, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
		if err != nil {
			t.Fatalf("CreatePostgres: %v", err)
		}
		t.Cleanup(func() { pg.Close() })
		apps["postgres"] = &App{store: pg, driver: "postgres"}
	}

	for name, app := range apps {
		events := []*model.Event{
			{Datetime: "2024-03-01 10:00:00", Host: "HOST-A", Source: "EVT", Desc: "one"},
			{Datetime: "2024-03-02 10:00:00", Host: "HOST-A", Source: "EVT", Desc: "two"},
			{Datetime: "2024-03-03 10:00:00", Host: "HOST-B", Source: "FILE", Desc: "three"},
		}
		if _, err := app.store.InsertEvents(events, nil); err != nil {
			t.Fatalf("%s: InsertEvents: %v", name, err)
		}
	}
	return apps
}

func roHavePG() bool { return strings.TrimSpace(os.Getenv("TEST_PG_DSN")) != "" }

func roEvidenceCount(t *testing.T, app *App) int64 {
	t.Helper()
	n, err := app.store.CountEvents("", nil)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	return n
}

// roAttacks are clauses that try to run a second statement. The first is the
// one that deleted every row through v0.19.2: the single quote inside the
// double-quoted name hid the semicolons from the old check.
var roAttacks = []string{
	`"x'" = 'q' OR 1=1; DELETE FROM log2timeline; --'`,
	"`x'` = 'q' OR 1=1; DELETE FROM log2timeline; --'",
	"[x'] = 'q' OR 1=1; DELETE FROM log2timeline; --'",
	"1=1; DELETE FROM log2timeline",
	"1=1) ; DELETE FROM log2timeline WHERE (1=1",
}

func TestAdvancedSearchCannotChangeEvidence(t *testing.T) {
	for name, app := range roApps(t) {
		t.Run(name, func(t *testing.T) {
			exportPath := filepath.Join(t.TempDir(), "out.csv")
			for _, clause := range roAttacks {
				if _, err := app.AdvancedSearch(advancedReq(clause, 1, 100)); err == nil {
					t.Errorf("AdvancedSearch(%q) returned no error", clause)
				}
				req := QueryRequest{SearchMode: "advanced", SearchText: clause}
				if _, err := app.exportCSVTo(exportPath, req, func(string) {}); err == nil {
					t.Errorf("export with %q returned no error", clause)
				}
				if _, err := app.GetTimelineHistogram(req); err == nil {
					t.Errorf("histogram with %q returned no error", clause)
				}
				if n := roEvidenceCount(t, app); n != 3 {
					t.Fatalf("after %q: %d evidence rows, want 3", clause, n)
				}
			}
		})
	}
}

// TestReadOnlyPathRefusesWrites sends write statements straight to the
// read-only path, with no clause check in front of it.
func TestReadOnlyPathRefusesWrites(t *testing.T) {
	writes := map[string][]string{
		"sqlite": {
			"DELETE FROM log2timeline",
			"SELECT COUNT(*) FROM log2timeline; DELETE FROM log2timeline",
			"PRAGMA query_only = 0; DELETE FROM log2timeline",
			"UPDATE log2timeline SET host = 'changed'",
			"DROP TABLE log2timeline",
			"CREATE TABLE planted (x)",
		},
		"postgres": {
			"WITH d AS (DELETE FROM log2timeline RETURNING 1) SELECT COUNT(*) FROM d",
			"WITH u AS (UPDATE log2timeline SET host = 'changed' RETURNING 1) SELECT COUNT(*) FROM u",
			"SELECT COUNT(*) FROM (SELECT set_config('transaction_read_only', 'off', true)) s",
			"SELECT COUNT(*) FROM (SELECT nextval('log2timeline_id_seq')) s",
		},
	}
	for name, app := range roApps(t) {
		t.Run(name, func(t *testing.T) {
			for _, stmt := range writes[name] {
				err := app.store.ReadOnly(t.Context(), time.Minute, func(r database.Reader) error {
					_, err := r.Count(stmt, nil)
					return err
				})
				// set_config to "off" fails on its own or leaves the
				// transaction read-only; either way the next check holds.
				if err == nil && !strings.Contains(stmt, "set_config") {
					t.Errorf("%q returned no error on the read-only path", stmt)
				}
			}
			if n := roEvidenceCount(t, app); n != 3 {
				t.Errorf("%d evidence rows after the write attempts, want 3", n)
			}
			res, err := app.AdvancedSearch(advancedReq("host = 'changed'", 1, 100))
			if err != nil {
				t.Fatalf("AdvancedSearch: %v", err)
			}
			if res.TotalCount != 0 {
				t.Errorf("%d rows have host 'changed', want 0", res.TotalCount)
			}
		})
	}
}

// TestAdvancedSearchSeesNewRows checks the read-only path reads what the
// writing connection just committed.
func TestAdvancedSearchSeesNewRows(t *testing.T) {
	for name, app := range roApps(t) {
		t.Run(name, func(t *testing.T) {
			res, err := app.AdvancedSearch(advancedReq("host = 'HOST-A'", 1, 100))
			if err != nil {
				t.Fatalf("AdvancedSearch: %v", err)
			}
			if res.TotalCount != 2 || len(res.Events) != 2 {
				t.Fatalf("got total %d and %d rows, want 2 and 2", res.TotalCount, len(res.Events))
			}
			if _, err := app.store.InsertEvents([]*model.Event{
				{Datetime: "2024-03-04 10:00:00", Host: "HOST-A", Source: "EVT", Desc: "four"},
			}, nil); err != nil {
				t.Fatalf("InsertEvents: %v", err)
			}
			if _, err := app.AddExaminerNote("2024-03-02 12:00:00", "a note"); err != nil {
				t.Fatalf("AddExaminerNote: %v", err)
			}
			res, err = app.AdvancedSearch(advancedReq("host = 'HOST-A' OR sourcetype = 'Examiner Note'", 1, 100))
			if err != nil {
				t.Fatalf("AdvancedSearch after insert: %v", err)
			}
			if res.TotalCount != 4 {
				t.Errorf("got total %d after an insert and a note, want 4", res.TotalCount)
			}
			buckets, err := app.GetTimelineHistogram(QueryRequest{SearchMode: "advanced", SearchText: "host = 'HOST-A'"})
			if err != nil {
				t.Fatalf("histogram: %v", err)
			}
			var n int64
			for _, b := range buckets {
				n += b.Count
			}
			if n != 3 {
				t.Errorf("histogram counts %d evidence rows, want 3", n)
			}
		})
	}
}

// TestAdvancedSearchTimeout runs a clause that would not finish and checks it
// is stopped at the limit with ErrReadOnlyTimeout.
func TestAdvancedSearchTimeout(t *testing.T) {
	old := advancedSearchTimeout
	advancedSearchTimeout = 500 * time.Millisecond
	t.Cleanup(func() { advancedSearchTimeout = old })

	slow := map[string]string{
		"sqlite":   "1 IN (WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 100000000000) SELECT x FROM c)",
		"postgres": "1 IN (SELECT 1 FROM pg_sleep(30))",
	}
	for name, app := range roApps(t) {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			_, err := app.AdvancedSearch(advancedReq(slow[name], 1, 100))
			took := time.Since(start)
			if err == nil {
				t.Fatalf("slow clause returned no error after %s", took)
			}
			if !errors.Is(err, database.ErrReadOnlyTimeout) {
				t.Errorf("error does not wrap ErrReadOnlyTimeout: %v", err)
			}
			if took > 10*time.Second {
				t.Errorf("stopped after %s, want about %s", took, advancedSearchTimeout)
			}
		})
	}
}
