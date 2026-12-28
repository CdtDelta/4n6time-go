package main

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
	"github.com/cdtdelta/4n6time/internal/model"
)

// pagerFixture is 40 evidence rows and 7 examiner notes arranged to sit on
// every edge the pager has: runs of equal timestamps, notes that share a
// timestamp with evidence, notes before the first and after the last dated
// row, and evidence with no time.
func pagerFixture(t *testing.T, store database.Store, driver string) *App {
	t.Helper()
	app := &App{store: store, driver: driver}
	var events []*model.Event
	for i := 0; i < 40; i++ {
		e := &model.Event{Host: "WS1", Source: "FILE", SourceType: "FILE", Desc: fmt.Sprintf("event %02d", i)}
		switch {
		case i%13 == 5:
			// no time
		case i%4 == 0:
			e.Datetime = "2024-05-01 10:00:00" // a long run on one timestamp
		default:
			e.Datetime = fmt.Sprintf("2024-05-%02d 08:00:00", 2+i%9)
		}
		if i%2 == 0 {
			e.Host = "WS2"
		}
		events = append(events, e)
	}
	if _, err := store.InsertEvents(events, nil); err != nil {
		t.Fatalf("InsertEvents: %v", err)
	}
	for i, dt := range []string{
		"2024-04-01 00:00:00", // before all evidence
		"2024-05-01 10:00:00", // on the long run
		"2024-05-01 10:00:00",
		"2024-05-04 08:00:00", // on a short run
		"2024-05-05 12:00:00", // between two timestamps
		"2024-06-01 00:00:00", // after all dated evidence
		"2024-06-02 00:00:00",
	} {
		if _, err := app.AddExaminerNote(dt, fmt.Sprintf("note %d", i)); err != nil {
			t.Fatalf("AddExaminerNote: %v", err)
		}
	}
	return app
}

func pagerDescs(events []*model.Event) string {
	var out []string
	for _, e := range events {
		out = append(out, e.Desc)
	}
	return strings.Join(out, ", ")
}

// Walking the grid page by page gives exactly the rows, in exactly the order,
// of the whole result sorted at once. That holds for every page size, with
// and without a filter, in both search modes, and when pages are read from
// the far end of the index.
func pagerCheck(t *testing.T, app *App) {
	type variant struct {
		name string
		req  QueryRequest
	}
	variants := []variant{
		{"all", QueryRequest{Logic: "AND", OrderBy: "datetime", SearchMode: "simple"}},
		{"filtered", QueryRequest{Logic: "AND", OrderBy: "datetime", SearchMode: "simple",
			Filters: []FilterItem{{Field: "desc", Operator: "LIKE", Value: "e"}}}},
		{"evidence only", QueryRequest{Logic: "AND", OrderBy: "datetime", SearchMode: "simple",
			Filters: []FilterItem{{Field: "host", Operator: "=", Value: "WS2"}}}},
		{"advanced", QueryRequest{SearchMode: "advanced", SearchText: "source = 'FILE' OR source = 'EXAMINER'"}},
		{"advanced with base", QueryRequest{SearchMode: "advanced", SearchText: "source = 'FILE' OR source = 'EXAMINER'",
			BaseField: "desc", BaseOp: "LIKE", BaseValue: "1"}},
	}
	for _, v := range variants {
		// The reference: the same WHERE over the UNION, sorted once, unpaged.
		var sqlStr string
		var args []interface{}
		if v.req.SearchMode == "advanced" {
			rq, err := app.buildAdvancedQuery(v.req, 0, 1)
			if err != nil {
				t.Fatalf("%s: %v", v.name, err)
			}
			sqlStr, args = rq.BuildCombined()
		} else {
			q, err := buildSimpleQuery(v.req, app.queryDialect(), 0)
			if err != nil {
				t.Fatalf("%s: %v", v.name, err)
			}
			q.OrderBy("datetime")
			sqlStr, args = q.BuildCombined()
		}
		want, err := app.store.ExecuteQuery(sqlStr, args)
		if err != nil {
			t.Fatalf("%s: reference query: %v", v.name, err)
		}
		if len(want) == 0 {
			t.Fatalf("%s: reference query matched nothing", v.name)
		}

		for _, reverse := range []int64{1 << 40, 0} {
			old := reverseScanFrom
			reverseScanFrom = reverse
			for _, size := range []int{1, 2, 3, 5, 7, 16, 100} {
				var got []*model.Event
				for page := 1; ; page++ {
					req := v.req
					req.Page, req.PageSize = page, size
					var res *QueryResponse
					var err error
					if req.SearchMode == "advanced" {
						res, err = app.AdvancedSearch(req)
					} else {
						res, err = app.QueryEvents(req)
					}
					if err != nil {
						t.Fatalf("%s size %d page %d: %v", v.name, size, page, err)
					}
					if res.TotalCount != int64(len(want)) {
						t.Fatalf("%s size %d page %d: total %d, want %d", v.name, size, page, res.TotalCount, len(want))
					}
					rest := len(want) - len(got)
					if rest > size {
						rest = size
					}
					if len(res.Events) != rest {
						t.Fatalf("%s size %d page %d (reverse from %d): %d rows, want %d", v.name, size, page, reverse, len(res.Events), rest)
					}
					got = append(got, res.Events...)
					if len(got) >= len(want) {
						break
					}
				}
				if pagerDescs(got) != pagerDescs(want) {
					t.Errorf("%s size %d (reverse from %d):\n got  %s\n want %s", v.name, size, reverse, pagerDescs(got), pagerDescs(want))
				}
			}
			reverseScanFrom = old
		}
	}
}

func TestGridPagerSQLite(t *testing.T) {
	store, err := database.CreateSQLite(filepath.Join(t.TempDir(), "pager.db"), nil)
	if err != nil {
		t.Fatalf("CreateSQLite: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	pagerCheck(t, pagerFixture(t, store, "sqlite"))
}

func TestGridPagerPostgres(t *testing.T) {
	store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
	if err != nil {
		t.Fatalf("CreatePostgres: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	pagerCheck(t, pagerFixture(t, store, "postgres"))
}

// A far page on PostgreSQL is found through the datetime index. With the
// threshold at zero every unfiltered page takes that path, in both scan
// directions, over runs of equal timestamps and into the events with no time
// (where the pager falls back), and the walk must still match the reference.
func TestGridPagerPostgresDeep(t *testing.T) {
	dsn := mxCreatePGDatabase(t)
	store, err := database.CreatePostgres(dsn, nil)
	if err != nil {
		t.Fatalf("CreatePostgres: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	app := pagerFixture(t, store, "postgres")

	// Before a VACUUM the table has no all-visible pages and the pager must
	// not take the index path.
	served := 0
	oldFrom, oldHook := deepPageFrom, deepPageHook
	deepPageFrom, deepPageHook = 0, func() { served++ }
	t.Cleanup(func() { deepPageFrom, deepPageHook = oldFrom, oldHook })
	req := QueryRequest{Logic: "AND", OrderBy: "datetime", SearchMode: "simple", Page: 2, PageSize: 5}
	if _, err := app.QueryEvents(req); err != nil {
		t.Fatal(err)
	}
	if served != 0 {
		t.Fatalf("index path taken %d times before VACUUM", served)
	}

	conn, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec("VACUUM ANALYZE log2timeline"); err != nil {
		t.Fatalf("VACUUM: %v", err)
	}
	if !store.IndexOnlyReady(context.Background()) {
		t.Fatal("IndexOnlyReady is false after VACUUM")
	}
	pagerCheck(t, app)
	if served == 0 {
		t.Fatal("the index path was never taken")
	}
}

// The order is the same on both databases: dated rows by time, rows on one
// timestamp by id (a note's id is negative, so notes come ahead of the
// evidence, newest note first), rows with no time last.
func TestGridOrderIsDefined(t *testing.T) {
	check := func(t *testing.T, app *App) {
		res, err := app.QueryEvents(QueryRequest{Logic: "AND", OrderBy: "datetime", SearchMode: "simple", Page: 1, PageSize: 12})
		if err != nil {
			t.Fatal(err)
		}
		want := "note 0, note 2, note 1, event 00, event 04, event 08, event 12, event 16, event 20, event 24, event 28, event 32"
		if got := pagerDescs(res.Events); got != want {
			t.Errorf("first page:\n got  %s\n want %s", got, want)
		}
		res, err = app.QueryEvents(QueryRequest{Logic: "AND", OrderBy: "datetime", SearchMode: "simple", Page: 5, PageSize: 10})
		if err != nil {
			t.Fatal(err)
		}
		want = "event 35, note 5, note 6, event 05, event 18, event 31"
		if got := pagerDescs(res.Events[1:]); got != want {
			t.Errorf("last page:\n got  %s\n want %s", got, want)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		store, err := database.CreateSQLite(filepath.Join(t.TempDir(), "order.db"), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		check(t, pagerFixture(t, store, "sqlite"))
	})
	t.Run("postgres", func(t *testing.T) {
		store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		check(t, pagerFixture(t, store, "postgres"))
	})
}
