package app

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
	"github.com/cdtdelta/4n6time/internal/model"
)

// These tests hold the faster read paths to the results of the plain ones
// they replaced, on both databases: metadata counted from new rows against a
// full rebuild, the one-pass chart against the chart with a given window,
// the one-match-per-row keyword search and the sorted sparse page against
// what the rows themselves say.

func ppBoth(t *testing.T, run func(t *testing.T, driver string, store fvStore)) {
	t.Run("sqlite", func(t *testing.T) {
		store, err := database.CreateSQLite(filepath.Join(t.TempDir(), "pp.db"), nil)
		if err != nil {
			t.Fatalf("CreateSQLite: %v", err)
		}
		t.Cleanup(func() { store.Close() })
		run(t, "sqlite", store)
	})
	t.Run("postgres", func(t *testing.T) {
		store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
		if err != nil {
			t.Fatalf("CreatePostgres: %v", err)
		}
		t.Cleanup(func() { store.Close() })
		run(t, "postgres", store)
	})
}

// ppMetadata reads every metadata table as "value=frequency" lines, and the
// tag list.
func ppMetadata(t *testing.T, store fvStore) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	read := func(table, q string) {
		rows, err := store.Conn().Query(q)
		if err != nil {
			t.Fatalf("reading %s: %v", table, err)
		}
		defer rows.Close()
		lines := []string{}
		for rows.Next() {
			var v sql.NullString
			var n sql.NullInt64
			if err := rows.Scan(&v, &n); err != nil {
				t.Fatalf("scanning %s: %v", table, err)
			}
			lines = append(lines, fmt.Sprintf("%s=%d", v.String, n.Int64))
		}
		sort.Strings(lines)
		out[table] = lines
	}
	for _, table := range fvMetadataTables {
		read(table, "SELECT * FROM "+table)
	}
	read("l2t_tags", "SELECT tag, 0 FROM l2t_tags")
	return out
}

func TestUpdateMetadataSinceMatchesFullRebuild(t *testing.T) {
	type since interface {
		LastEventID() (int64, error)
		UpdateMetadataSince(int64) error
	}
	second := func() []*model.Event {
		return []*model.Event{
			{Datetime: "2025-02-01 10:00:00", Source: "FILE", SourceType: "NTFS", Type: "Modified", User: "alice", Host: "WS1", MACB: "M...", RecordNumber: "17", Tag: "new, shared"},
			{Datetime: "2025-02-01 10:01:00", Source: "WEBHIST", SourceType: "Chrome History", Type: "Visited", User: "çarol", Host: "WS9", MACB: ".A..", RecordNumber: "18", Tag: "shared"},
			{Datetime: "2025-02-01 10:02:00", Source: "WEBHIST", SourceType: "Chrome History", Type: "Visited", User: "", Host: "", MACB: "", RecordNumber: ""},
			{Datetime: "2025-02-01 10:03:00", Source: "", SourceType: "", Type: "", User: "bob", Host: "ws1", MACB: "M...", RecordNumber: "17"},
		}
	}
	ppBoth(t, func(t *testing.T, driver string, store fvStore) {
		s := store.(since)
		if id, err := s.LastEventID(); err != nil || id != 0 {
			t.Fatalf("LastEventID on an empty database = %d, %v; want 0", id, err)
		}
		fvFixture(t, store)
		before, err := s.LastEventID()
		if err != nil || before <= 0 {
			t.Fatalf("LastEventID = %d, %v", before, err)
		}

		// A color set on an old row since the last refresh must appear, and
		// a frequency that only an addition would keep shows the new rows
		// were added to the table and the table was not rebuilt.
		if err := store.UpdateEvent(before, map[string]interface{}{"color": "RED"}); err != nil {
			t.Fatalf("UpdateEvent: %v", err)
		}
		if _, err := store.Conn().Exec("UPDATE l2t_hosts SET frequency = frequency + 1000 WHERE host = 'WS1'"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.InsertEvents(second(), nil); err != nil {
			t.Fatalf("InsertEvents: %v", err)
		}
		if err := s.UpdateMetadataSince(before); err != nil {
			t.Fatalf("UpdateMetadataSince: %v", err)
		}
		got := ppMetadata(t, store)
		if !contains(got["l2t_hosts"], "WS1=1003") {
			t.Errorf("l2t_hosts = %v, want WS1=1003 (2 before + 1000 + 1 new)", got["l2t_hosts"])
		}
		if _, err := store.Conn().Exec("UPDATE l2t_hosts SET frequency = frequency - 1000 WHERE host = 'WS1'"); err != nil {
			t.Fatal(err)
		}
		got = ppMetadata(t, store)

		if err := store.UpdateMetadata(); err != nil {
			t.Fatalf("UpdateMetadata: %v", err)
		}
		want := ppMetadata(t, store)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("metadata from the new rows differs from a full rebuild:\n got  %v\n want %v", got, want)
		}
		if !contains(want["l2t_colors"], "RED=1") || !contains(want["l2t_users"], "çarol=1") || !contains(want["l2t_tags"], "new=0") {
			t.Errorf("full rebuild is missing expected values: %v", want)
		}

		// With no metadata to start from, or no known starting row, the
		// refresh is a full rebuild.
		for name, last := range map[string]int64{"metadata never built": before, "no starting row": 0} {
			fvClearMetadata(t, store)
			if err := s.UpdateMetadataSince(last); err != nil {
				t.Fatalf("%s: UpdateMetadataSince: %v", name, err)
			}
			if got := ppMetadata(t, store); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: metadata differs from a full rebuild:\n got  %v\n want %v", name, got, want)
			}
		}
	})
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ppEvents is a small case with three hosts whose events span years, days
// and hours, so a tab on each asks the chart for months, days and hours.
func ppEvents() []*model.Event {
	var ev []*model.Event
	add := func(dt, host, desc string) {
		ev = append(ev, &model.Event{Datetime: dt, Host: host, Desc: desc, Source: "FILE", SourceType: "NTFS", Type: "Modified"})
	}
	for y := 2019; y <= 2023; y++ {
		for m := 1; m <= 12; m += 5 {
			add(fmt.Sprintf("%d-%02d-03 04:05:06", y, m), "YEARS", "alpha")
			add(fmt.Sprintf("%d-%02d-28 23:59:59", y, m), "YEARS", "beta")
		}
	}
	for d := 1; d <= 20; d += 3 {
		add(fmt.Sprintf("2024-03-%02d 00:00:00", d), "DAYS", "alpha")
		add(fmt.Sprintf("2024-03-%02d 12:30:00", d), "DAYS", "beta")
		add(fmt.Sprintf("2024-03-%02d 23:59:59", d), "DAYS", "gamma")
	}
	for h := 1; h <= 22; h += 4 {
		add(fmt.Sprintf("2024-06-15 %02d:10:00", h), "HOURS", "alpha")
		add(fmt.Sprintf("2024-06-15 %02d:50:00", h), "HOURS", "beta")
	}
	add("2024-06-15 09:00:00", "ONE", "alpha")
	ev = append(ev, &model.Event{Host: "DAYS", Desc: "no time at all", Source: "FILE"})
	return ev
}

func TestOnePassHistogramMatchesWindowedHistogram(t *testing.T) {
	ppBoth(t, func(t *testing.T, driver string, store fvStore) {
		if _, err := store.InsertEvents(ppEvents(), nil); err != nil {
			t.Fatalf("InsertEvents: %v", err)
		}
		if _, err := store.InsertExaminerNote("2024-03-05 08:00:00", "a note", "", ""); err != nil {
			t.Fatalf("InsertExaminerNote: %v", err)
		}
		app := &App{store: store, driver: driver}
		guard := app.histogramJunkDateGuard()
		for _, host := range []string{"YEARS", "DAYS", "HOURS", "ONE", "NOBODY"} {
			where, args, err := app.tabBaseWhere("host", "=", host)
			if err != nil {
				t.Fatal(err)
			}
			histWhere := "WHERE " + guard + " AND " + where
			onePass, err := store.GetTimelineHistogramContext(context.Background(), histWhere, args, nil)
			if err != nil {
				t.Fatalf("%s: one pass: %v", host, err)
			}
			lo, hi, err := store.GetMinMaxDateFiltered(where, args)
			if err != nil {
				t.Fatalf("%s: range: %v", host, err)
			}
			if host == "NOBODY" {
				if len(onePass) != 0 {
					t.Errorf("NOBODY: %d buckets, want none", len(onePass))
				}
				continue
			}
			windowed, err := store.GetTimelineHistogramContext(context.Background(), histWhere, args, &database.HistogramWindow{From: lo, To: hi})
			if err != nil {
				t.Fatalf("%s: windowed: %v", host, err)
			}
			if len(onePass) < 1 || !reflect.DeepEqual(onePass, windowed) {
				t.Errorf("%s: one pass differs from the windowed chart:\n got  %v\n want %v", host, onePass, windowed)
			}
		}
	})
}

func TestKeywordSearchMatchesEachField(t *testing.T) {
	ppBoth(t, func(t *testing.T, driver string, store fvStore) {
		events := []*model.Event{
			{Datetime: "2025-01-01 00:00:01", Desc: "ran Mimikatz.exe", Host: "WS1"},
			{Datetime: "2025-01-01 00:00:02", Filename: "C:/tools/MIMIKATZ.exe"},
			{Datetime: "2025-01-01 00:00:03", Notes: "see mimikatz run"},
			{Datetime: "2025-01-01 00:00:04", Host: "mimi", User: "katz"},
			{Datetime: "2025-01-01 00:00:05", Desc: "100% done", Extra: "a_b"},
			{Datetime: "2025-01-01 00:00:06", Desc: "1000 done", Extra: "aXb"},
			{Datetime: "2025-01-01 00:00:07", Desc: `back\slash`},
			{Datetime: "2025-01-01 00:00:08", URL: "https://example.test/Mimikatz"},
			{Datetime: "2025-01-01 00:00:09", ComputerName: "srv-mimikatz", SourceName: "x"},
			{Datetime: "2025-01-01 00:00:10", Desc: "café ouvert"},
		}
		if _, err := store.InsertEvents(events, nil); err != nil {
			t.Fatalf("InsertEvents: %v", err)
		}
		// NULL in some columns must not hide a match in another.
		if _, err := store.Conn().Exec(`UPDATE log2timeline SET filename = NULL, "user" = NULL, extra = NULL WHERE "desc" = 'ran Mimikatz.exe'`); err != nil {
			t.Fatal(err)
		}
		app := &App{store: store, driver: driver}
		for search, want := range map[string][]string{
			"mimikatz": {"2025-01-01T00:00:01Z", "2025-01-01T00:00:02Z", "2025-01-01T00:00:03Z", "2025-01-01T00:00:08Z", "2025-01-01T00:00:09Z"},
			"mimikat":  {"2025-01-01T00:00:01Z", "2025-01-01T00:00:02Z", "2025-01-01T00:00:03Z", "2025-01-01T00:00:08Z", "2025-01-01T00:00:09Z"},
			"100%":     {"2025-01-01T00:00:05Z"},
			"a_b":      {"2025-01-01T00:00:05Z"},
			`k\s`:      {"2025-01-01T00:00:07Z"},
			"café":     {"2025-01-01T00:00:10Z"},
			"ws1":      {"2025-01-01T00:00:01Z"},
			"nothing":  {},
		} {
			resp, err := app.QueryEvents(QueryRequest{SearchText: search, OrderBy: "datetime", Page: 1, PageSize: 100})
			if err != nil {
				t.Fatalf("%q: %v", search, err)
			}
			got := []string{}
			for _, e := range resp.Events {
				got = append(got, e.Datetime)
			}
			if !reflect.DeepEqual(got, want) || resp.TotalCount != int64(len(want)) {
				t.Errorf("search %q: got %v (total %d), want %v", search, got, resp.TotalCount, want)
			}
		}
	})
}

func TestSparseSearchPagesInGridOrder(t *testing.T) {
	ppBoth(t, func(t *testing.T, driver string, store fvStore) {
		var events []*model.Event
		for i := 0; i < 400; i++ {
			e := &model.Event{Datetime: fmt.Sprintf("2025-01-%02d 10:00:00", 1+i%28), Desc: "noise", Host: "WS1"}
			if i%37 == 0 {
				e.Desc = "needle here"
			}
			if i%74 == 0 {
				e.Datetime = "" // undated matches sort last
			}
			events = append(events, e)
		}
		if _, err := store.InsertEvents(events, nil); err != nil {
			t.Fatalf("InsertEvents: %v", err)
		}
		if _, err := store.InsertExaminerNote("2025-01-10 10:00:00", "needle in a note", "", ""); err != nil {
			t.Fatalf("InsertExaminerNote: %v", err)
		}
		app := &App{store: store, driver: driver}
		for _, order := range []string{"datetime"} {
			all, err := app.QueryEvents(QueryRequest{SearchText: "needle", OrderBy: order, Page: 1, PageSize: 500})
			if err != nil {
				t.Fatalf("%s: %v", order, err)
			}
			if all.TotalCount != 12 || len(all.Events) != 12 {
				t.Fatalf("%s: %d rows, total %d; want 12 (11 events and a note)", order, len(all.Events), all.TotalCount)
			}
			key := func(e *model.Event) string { return fmt.Sprintf("%s#%d#%s", e.Datetime, e.ID, e.Source) }
			var want, got []string
			for _, e := range all.Events {
				want = append(want, key(e))
			}
			// The whole result in one page is in grid order: dated rows by
			// time, undated rows after them.
			dated := []string{}
			for _, e := range all.Events {
				if e.Datetime != "" && !strings.HasPrefix(e.Datetime, "Not") {
					dated = append(dated, e.Datetime)
				}
			}
			sorted := append([]string{}, dated...)
			sort.Strings(sorted)
			if !reflect.DeepEqual(dated, sorted) {
				t.Errorf("%s: dated rows out of order: %v", order, dated)
			}
			// Small pages, each read on its own, give the same rows in the
			// same order, with none repeated or dropped.
			for page := 1; page <= 5; page++ {
				resp, err := app.QueryEvents(QueryRequest{SearchText: "needle", OrderBy: order, Page: page, PageSize: 3})
				if err != nil {
					t.Fatalf("%s page %d: %v", order, page, err)
				}
				for _, e := range resp.Events {
					got = append(got, key(e))
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: pages of 3 differ from one page:\n got  %v\n want %v", order, got, want)
			}
		}
	})
}

// The window does not reload a keyword search after a bulk tag add: it relies
// on a row the search found still being found, with the same total, whatever
// the row's tags were and whether the keyword matched in the tag itself.
func TestBulkAddTagKeepsKeywordMatches(t *testing.T) {
	ppBoth(t, func(t *testing.T, driver string, store fvStore) {
		events := []*model.Event{
			{Datetime: "2025-01-01 00:00:01", Desc: "ran putty.exe"},
			{Datetime: "2025-01-01 00:00:02", Desc: "other", Tag: "Putty"},
			{Datetime: "2025-01-01 00:00:03", Desc: "other", Tag: "a , putty , b"},
			{Datetime: "2025-01-01 00:00:04", Filename: "C:/PUTTY/x", Tag: "review"},
			{Datetime: "2025-01-01 00:00:05", Desc: "unrelated"},
		}
		if _, err := store.InsertEvents(events, nil); err != nil {
			t.Fatalf("InsertEvents: %v", err)
		}
		app := &App{store: store, driver: driver}
		search := func() ([]int64, int64) {
			resp, err := app.QueryEvents(QueryRequest{SearchText: "putty", OrderBy: "datetime", Page: 1, PageSize: 100})
			if err != nil {
				t.Fatalf("QueryEvents: %v", err)
			}
			var ids []int64
			for _, e := range resp.Events {
				ids = append(ids, e.ID)
			}
			return ids, resp.TotalCount
		}
		before, total := search()
		if len(before) != 4 || total != 4 {
			t.Fatalf("search found %d rows (total %d), want 4", len(before), total)
		}
		for _, tag := range []string{"review", "Putty", "new tag"} {
			if _, err := app.BulkAddTag(before, tag); err != nil {
				t.Fatalf("BulkAddTag %q: %v", tag, err)
			}
			if after, n := search(); !reflect.DeepEqual(after, before) || n != total {
				t.Errorf("after adding %q the search gives %v (total %d), want %v (total %d)", tag, after, n, before, total)
			}
		}
	})
}
