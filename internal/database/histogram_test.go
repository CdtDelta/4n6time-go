package database

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/model"
)

func TestHistogramBucketFormat(t *testing.T) {
	cases := []struct{ min, max, want string }{
		{"2025-01-10 10:00:00", "2025-01-10 23:00:00", "%Y-%m-%d %H:00:00"},
		{"2025-01-10 10:00:00", "2025-01-20 10:00:00", "%Y-%m-%d"},
		{"2025-01-10 10:00:00", "2025-06-20 10:00:00", "%Y-%m-%d"},
		{"2025-01-10 10:00:00", "2026-01-05 10:00:00", "%Y-%m"},
		{"short", "2026-01-05 10:00:00", "%Y-%m-%d %H:00:00"},
	}
	for _, c := range cases {
		if got := histogramBucketFormat(c.min, c.max); got != c.want {
			t.Errorf("histogramBucketFormat(%q, %q) = %q, want %q", c.min, c.max, got, c.want)
		}
	}
}

func TestMergeHistogramBuckets(t *testing.T) {
	got := mergeHistogramBuckets(
		map[string]int64{"2025-01": 3, "2025-03": 1},
		map[string]int64{"2025-02": 2, "2025-03": 4},
	)
	want := []TimelineBucket{
		{Timestamp: "2025-01", Count: 3},
		{Timestamp: "2025-02", NotesCount: 2},
		{Timestamp: "2025-03", Count: 1, NotesCount: 4},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("merge = %+v, want %+v", got, want)
	}
	if got := mergeHistogramBuckets(nil, nil); len(got) != 0 {
		t.Errorf("empty merge = %+v, want none", got)
	}
}

func TestHistogramBucketKey(t *testing.T) {
	cases := []struct{ dt, format, want string }{
		{"2025-01-10 10:42:07", "%Y-%m-%d %H:00:00", "2025-01-10 10:00:00"},
		{"2025-01-10T10:42:07Z", "%Y-%m-%d %H:00:00", "2025-01-10 10:00:00"},
		{"2025-01-10 10:42:07", "%Y-%m-%d", "2025-01-10"},
		{"2025-01-10 10:42:07", "%Y-%m", "2025-01"},
		{"2025", "%Y-%m", "2025"},
	}
	for _, c := range cases {
		if got := histogramBucketKey(c.dt, c.format); got != c.want {
			t.Errorf("histogramBucketKey(%q, %q) = %q, want %q", c.dt, c.format, got, c.want)
		}
	}
}

func TestWindowBuckets(t *testing.T) {
	got := windowBuckets(map[string]int64{"2025-01-09": 1, "2025-01-10": 2, "2025-01-12": 3, "2025-01-13": 4}, "2025-01-10", "2025-01-12")
	want := map[string]int64{"2025-01-10": 2, "2025-01-12": 3}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("windowBuckets = %v, want %v", got, want)
	}
}

const histTestGuard = "WHERE datetime > '1970-01-01' AND datetime < '2100-01-01'"

// histTestDB holds two RED events on 2025-01-10 and 2025-01-12, a RED note
// later on the last event's day, a RED note outside the evidence range, and a
// note that matches no evidence.
func histTestDB(t *testing.T) *SQLiteStore {
	t.Helper()
	db := createTestDB(t)
	events := []*model.Event{
		{Source: "FILE", Datetime: "2025-01-10 08:00:00", Color: "RED"},
		{Source: "FILE", Datetime: "2025-01-12 09:00:00", Color: "RED"},
		{Source: "FILE", Datetime: "2025-01-12 09:30:00", Color: "BLUE"},
	}
	if _, err := db.InsertEvents(events, nil); err != nil {
		t.Fatalf("InsertEvents failed: %v", err)
	}
	for _, n := range []struct{ dt, desc, color string }{
		{"2025-01-12 22:00:00", "same day as the last event", "RED"},
		{"2025-01-20 10:00:00", "after the evidence", "RED"},
		{"2025-03-05 14:10:00", "lone green note", "GREEN"},
	} {
		if _, err := db.InsertExaminerNote(n.dt, n.desc, "", n.color); err != nil {
			t.Fatalf("InsertExaminerNote failed: %v", err)
		}
	}
	return db
}

// The evidence sets the window. A note later on the last evidence day shares
// its daily bucket and counts; a note past the window is dropped, and does not
// coarsen the format.
func TestGetTimelineHistogramEvidenceWindow(t *testing.T) {
	db := histTestDB(t)
	buckets, err := db.GetTimelineHistogram(histTestGuard+" AND (color = ?)", []interface{}{"RED"}, nil)
	if err != nil {
		t.Fatalf("GetTimelineHistogram failed: %v", err)
	}
	want := []TimelineBucket{
		{Timestamp: "2025-01-10", Count: 1},
		{Timestamp: "2025-01-12", Count: 1, NotesCount: 1},
	}
	if !reflect.DeepEqual(buckets, want) {
		t.Errorf("buckets = %+v, want %+v", buckets, want)
	}
}

// An explicit window sets the format and the notes window, so a note inside
// it but past the matching evidence counts. An explicit window with no
// matching rows is still empty.
func TestGetTimelineHistogramExplicitWindow(t *testing.T) {
	db := histTestDB(t)
	window := &HistogramWindow{From: "2025-01-01 00:00:00", To: "2025-01-31 23:59:59"}
	buckets, err := db.GetTimelineHistogram(histTestGuard+" AND (color = ?)", []interface{}{"RED"}, window)
	if err != nil {
		t.Fatalf("GetTimelineHistogram failed: %v", err)
	}
	want := []TimelineBucket{
		{Timestamp: "2025-01-10", Count: 1},
		{Timestamp: "2025-01-12", Count: 1, NotesCount: 1},
		{Timestamp: "2025-01-20", NotesCount: 1},
	}
	if !reflect.DeepEqual(buckets, want) {
		t.Errorf("buckets = %+v, want %+v", buckets, want)
	}

	none, err := db.GetTimelineHistogram(histTestGuard+" AND (color = ?)", []interface{}{"PURPLE"}, window)
	if err != nil {
		t.Fatalf("GetTimelineHistogram failed: %v", err)
	}
	if len(none) != 0 {
		t.Errorf("no match: buckets = %+v, want none", none)
	}
}

// With no matching evidence, the notes' own range is the window.
func TestGetTimelineHistogramNotesFallback(t *testing.T) {
	db := histTestDB(t)
	buckets, err := db.GetTimelineHistogram(histTestGuard+" AND (color = ?)", []interface{}{"GREEN"}, nil)
	if err != nil {
		t.Fatalf("GetTimelineHistogram failed: %v", err)
	}
	want := []TimelineBucket{{Timestamp: "2025-03-05 14:00:00", NotesCount: 1}}
	if !reflect.DeepEqual(buckets, want) {
		t.Errorf("buckets = %+v, want %+v", buckets, want)
	}

	none, err := db.GetTimelineHistogram(histTestGuard+" AND (color = ?)", []interface{}{"PURPLE"}, nil)
	if err != nil {
		t.Fatalf("GetTimelineHistogram failed: %v", err)
	}
	if len(none) != 0 {
		t.Errorf("no match: buckets = %+v, want none", none)
	}
}

// indexHistTestDB holds evidence on every edge the index path has: bucket
// starts and ends, the guard's bounds and the Unix zero, events with no time,
// and an examiner note.
func indexHistTestDB(t *testing.T, datetimes []string) *SQLiteStore {
	t.Helper()
	db, err := CreateSQLite(filepath.Join(t.TempDir(), "index-hist.db"), nil)
	if err != nil {
		t.Fatalf("CreateSQLite: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	var events []*model.Event
	for i, dt := range datetimes {
		events = append(events, &model.Event{Datetime: dt, Source: "FILE", Desc: fmt.Sprintf("event %d", i)})
	}
	if _, err := db.InsertEvents(events, nil); err != nil {
		t.Fatalf("InsertEvents: %v", err)
	}
	if _, err := db.InsertExaminerNote("2024-03-10 12:00:00", "a note", "", ""); err != nil {
		t.Fatalf("InsertExaminerNote: %v", err)
	}
	return db
}

// The SQLite index path returns exactly what the grouped query returns, for
// hourly, daily and monthly charts, with no date range, half a range, and a
// range whose ends fall on and inside buckets.
func TestIndexHistogramMatchesGroupedQuery(t *testing.T) {
	junk := []string{
		"", "", // no time
		"1601-01-01 00:00:00", "1600-06-01 00:00:00", // at and under the guard's low bound
		"1970-01-01 00:00:00", "1970-01-01 00:00:00", // the Unix zero
		"2100-01-01 00:00:00", "2150-01-01 00:00:00", // at and over the high bound
	}
	fixtures := map[string][]string{
		"months": {
			"1965-07-04 10:00:00", "1970-01-01 00:00:01", "1970-01-20 08:00:00",
			"2023-12-31 23:59:59", "2024-01-01 00:00:00", "2024-01-31 23:59:59", "2024-02-01 00:00:00",
			"2024-02-29 12:00:00", "2024-03-10 09:00:00", "2024-03-10 09:00:00", "2024-12-31 23:59:59", "2025-01-01 00:00:00",
		},
		"days": {
			"2024-03-01 00:00:00", "2024-03-01 23:59:59", "2024-03-02 00:00:00", "2024-03-10 09:00:00",
			"2024-03-10 09:00:00", "2024-03-31 23:59:59", "2024-06-15 12:00:00",
		},
		"hours": {
			"2024-03-10 00:00:00", "2024-03-10 00:59:59", "2024-03-10 01:00:00", "2024-03-10 09:30:00",
			"2024-03-10 09:30:00", "2024-03-10 23:59:59",
		},
	}
	ranges := [][2]string{
		{"", ""},
		{"2024-01-01 00:00:00", ""},
		{"", "2024-03-10 09:00:00"},
		{"2024-02-01 00:00:00", "2024-03-10 09:00:00"},
		{"2024-03-10 00:59:59", "2024-03-10 09:30:00"},
		{"2024-03-10 01:00:00", "2024-03-10 01:00:00"},
		{"1960-01-01 00:00:00", "1970-01-01 00:00:00"},
		{"1969-12-01 00:00:00", "1970-02-01 00:00:00"},
		{"1500-01-01 00:00:00", "2200-01-01 00:00:00"},
		{"2030-01-01 00:00:00", "2031-01-01 00:00:00"}, // nothing matches
	}
	for name, dts := range fixtures {
		for _, withJunk := range []bool{false, true} {
			all := dts
			if withJunk {
				all = append(append([]string{}, dts...), junk...)
			}
			db := indexHistTestDB(t, all)
			// The comparison below means nothing if the index path gives up.
			if m, ok, err := newIndexHistogram(context.Background(), db.conn, "", "").counts("%Y-%m"); err != nil || !ok || len(m) == 0 {
				t.Fatalf("%s: index path not taken: ok=%v err=%v", name, ok, err)
			}
			for _, r := range ranges {
				where, args := "WHERE "+PlausibleDateGuard, []interface{}{}
				if r[0] != "" {
					where += " AND datetime >= ?"
					args = append(args, r[0])
				}
				if r[1] != "" {
					where += " AND datetime <= ?"
					args = append(args, r[1])
				}
				grouped, indexed := &HistogramWindow{}, &HistogramWindow{DatetimeOnly: true, RangeFrom: r[0], RangeTo: r[1]}
				if r[0] != "" && r[1] != "" {
					grouped.From, grouped.To = r[0], r[1]
					indexed.From, indexed.To = r[0], r[1]
				}
				want, err := db.GetTimelineHistogram(where, args, grouped)
				if err != nil {
					t.Fatalf("%s %v grouped: %v", name, r, err)
				}
				got, err := db.GetTimelineHistogram(where, args, indexed)
				if err != nil {
					t.Fatalf("%s %v indexed: %v", name, r, err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s junk=%v range %v:\n index   %+v\n grouped %+v", name, withJunk, r, got, want)
				}
			}
		}
	}
}

// A datetime that is not in the stored form sends the index path back to the
// grouped query, so the chart is the same either way.
func TestIndexHistogramFallsBackOnOddText(t *testing.T) {
	db := indexHistTestDB(t, []string{"2024-03-10 09:00:00", "2024-03-10 10:00:00", "2024-03-10 11:30:00"})
	if _, err := db.conn.Exec("UPDATE log2timeline SET datetime = '2024-03-10T10:00:00' WHERE datetime = '2024-03-10 10:00:00'"); err != nil {
		t.Fatal(err)
	}
	where := "WHERE " + PlausibleDateGuard
	want, err := db.GetTimelineHistogram(where, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.GetTimelineHistogram(where, nil, &HistogramWindow{DatetimeOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) || len(got) != 3 {
		t.Errorf("index %+v, grouped %+v", got, want)
	}
}

// Every query of the index path, and the date range, must stay inside the
// datetime index: a table scan here is the 13 seconds this path removed.
func TestIndexHistogramQueryPlans(t *testing.T) {
	db := indexHistTestDB(t, []string{"2024-03-10 09:00:00"})
	h := newIndexHistogram(context.Background(), db.conn, "", "")
	queries := map[string][]interface{}{
		"SELECT MIN(datetime) FROM log2timeline" + h.where(true, false):      {"a", "b"},
		"SELECT MAX(datetime) FROM log2timeline" + h.where(false, true):      {"a", "b"},
		"SELECT COUNT(*) FROM log2timeline" + h.bounds(true, false):          {"a", "b"},
		"SELECT min(datetime) FROM log2timeline WHERE " + PlausibleDateGuard: nil,
		"SELECT max(datetime) FROM log2timeline WHERE " + PlausibleDateGuard: nil,
	}
	for q, args := range queries {
		rows, err := db.conn.Query("EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		if len(plan) != 1 || !strings.Contains(plan[0], "SEARCH log2timeline USING COVERING INDEX datetime_idx") {
			t.Errorf("%s\n plan: %v", q, plan)
		}
	}
}
