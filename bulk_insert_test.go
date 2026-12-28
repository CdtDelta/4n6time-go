package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
	"github.com/cdtdelta/4n6time/internal/model"
)

// insertFixture is a batch with the values an insert path can get wrong: no
// time, a fraction of a second, a date before 1970, text outside ASCII, a NUL
// byte, an offset past 4 GB, and rows with and without an import.
func insertFixture(n int) []*model.Event {
	var events []*model.Event
	for i := 0; i < n; i++ {
		e := &model.Event{
			Datetime: fmt.Sprintf("2024-02-%02d 10:%02d:%02d", 1+i%28, i%60, (i*7)%60),
			Timezone: "UTC", MACB: "M...", Source: "FILE", SourceType: "NTFS", Type: "Modified",
			User: "alice", Host: fmt.Sprintf("WS%d", i%3), Desc: fmt.Sprintf("row %04d", i),
			Filename: `C:\Users\alice\file_100%.txt`, Inode: "42", Notes: "n", Format: "f",
			Extra: "k: v", Tag: "t", Color: "RED", Offset: int64(i), StoreNumber: 1, StoreIndex: 2,
			VSSStoreNumber: 3, URL: "https://example.test/", RecordNumber: "7", EventID: "4624",
			EventType: "Info", SourceName: "Security", UserSID: "S-1-5-18", ComputerName: "ws",
			Bookmark: int64(i % 2),
		}
		switch i % 10 {
		case 1:
			e.Datetime = ""
		case 2:
			e.Datetime = "2024-02-03 04:05:06.789"
		case 3:
			e.Datetime = "1965-07-04 12:00:00"
		case 4:
			e.Desc = "Überprüfung café 日本語 " + e.Desc
		case 5:
			e.Notes = "nul\x00byte"
		case 6:
			e.Offset = 5 << 32
		case 7:
			e.ImportID = 0
		}
		events = append(events, e)
	}
	return events
}

func insertedRows(t *testing.T, store database.Store) []model.Event {
	t.Helper()
	events, err := store.QueryEvents("", nil, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]model.Event, 0, len(events))
	for _, e := range events {
		c := *e
		c.ID = 0
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Desc < out[j].Desc })
	return out
}

// COPY stores exactly what the row-by-row INSERT stores, and keeps the cached
// event count in step.
func TestPostgresCopyMatchesRowInserts(t *testing.T) {
	events := insertFixture(300)
	database.PGCopyFallbackHook = func(err error) { t.Errorf("COPY fell back to row inserts: %v", err) }
	t.Cleanup(func() { database.PGCopyFallbackHook = nil })
	load := func(minRows int) ([]model.Event, int64) {
		store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
		if err != nil {
			t.Fatalf("CreatePostgres: %v", err)
		}
		t.Cleanup(func() { store.Close() })
		restore := database.SetPGCopyMinRows(minRows)
		defer restore()
		var progress []int
		n, err := store.InsertEvents(events, func(c int) { progress = append(progress, c) })
		if err != nil || n != len(events) {
			t.Fatalf("InsertEvents (COPY from %d rows) = %d, %v", minRows, n, err)
		}
		count, ok, err := store.GetStat(database.StatEventCount)
		if err != nil || !ok {
			t.Fatalf("GetStat: %v %v", ok, err)
		}
		return insertedRows(t, store), count
	}
	byCopy, copyCount := load(1)
	byRow, rowCount := load(1 << 30)
	if len(byCopy) != len(events) || copyCount != int64(len(events)) || rowCount != int64(len(events)) {
		t.Fatalf("rows %d, counts copy %d row %d, want %d", len(byCopy), copyCount, rowCount, len(events))
	}
	for i := range byRow {
		if !reflect.DeepEqual(byCopy[i], byRow[i]) {
			t.Fatalf("row %d differs:\n copy %+v\n row  %+v", i, byCopy[i], byRow[i])
		}
	}
}

// A batch COPY cannot take is inserted row by row, so the error still names
// the event and the column.
func TestPostgresCopyFallsBackForAPreciseError(t *testing.T) {
	store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
	if err != nil {
		t.Fatalf("CreatePostgres: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	defer database.SetPGCopyMinRows(1)()
	fellBack := 0
	database.PGCopyFallbackHook = func(error) { fellBack++ }
	t.Cleanup(func() { database.PGCopyFallbackHook = nil })
	events := insertFixture(60)
	events[41].StoreNumber = 1 << 40 // does not fit the INT column
	n, err := store.InsertEvents(events, nil)
	if fellBack != 1 {
		t.Errorf("fell back %d times, want 1", fellBack)
	}
	if err == nil {
		t.Fatalf("InsertEvents accepted an out-of-range value, n = %d", n)
	}
	if !strings.Contains(err.Error(), "event 42") || !strings.Contains(err.Error(), "store_number") {
		t.Errorf("error = %v, want it to name event 42 and store_number", err)
	}
	if rows := insertedRows(t, store); len(rows) != 0 {
		t.Errorf("%d rows stored after a failed batch, want 0", len(rows))
	}
}

// A large batch into a new SQLite database builds the indexes afterwards. The
// same indexes exist when it is done, and they index every row.
func TestSQLiteIndexesAreRebuiltAfterALargeInsert(t *testing.T) {
	indexes := func(store ifStore) []string {
		rows, err := store.Conn().Query("SELECT name || ' ' || sql FROM sqlite_master WHERE type = 'index' AND tbl_name = 'log2timeline' AND sql IS NOT NULL ORDER BY name")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			rows.Scan(&s)
			out = append(out, s)
		}
		return out
	}
	store, err := database.CreateSQLite(filepath.Join(t.TempDir(), "defer.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	before := indexes(store)
	if len(before) < 2 {
		t.Fatalf("new database has %d indexes", len(before))
	}
	defer database.SetSQLiteDeferIndexMinRows(100)()

	// First batch: deferred. Second, smaller than the table: not deferred.
	// Third, larger: deferred again, over existing rows.
	total := 0
	for _, n := range []int{400, 150, 600} {
		if _, err := store.InsertEvents(insertFixture(n), nil); err != nil {
			t.Fatalf("InsertEvents(%d): %v", n, err)
		}
		total += n
		if got := indexes(store); !reflect.DeepEqual(got, before) {
			t.Fatalf("after %d rows the indexes are\n %v\nwant\n %v", total, got, before)
		}
	}
	var check string
	if err := store.Conn().QueryRow("PRAGMA integrity_check").Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check = %q, %v", check, err)
	}
	var viaIndex int
	if err := store.Conn().QueryRow("SELECT COUNT(*) FROM log2timeline INDEXED BY datetime_idx WHERE datetime > '2024-02-01'").Scan(&viaIndex); err != nil {
		t.Fatal(err)
	}
	var viaTable int
	if err := store.Conn().QueryRow("SELECT COUNT(*) FROM log2timeline NOT INDEXED WHERE datetime > '2024-02-01'").Scan(&viaTable); err != nil {
		t.Fatal(err)
	}
	if viaIndex != viaTable || viaTable == 0 {
		t.Errorf("datetime index finds %d rows, the table has %d", viaIndex, viaTable)
	}
}

// Tagging a selection is a few statements, not two per row, and the tag rules
// (trimmed, case-insensitive, no duplicates) are unchanged.
func TestBulkAddTagIsChunked(t *testing.T) {
	for _, b := range ifBackends() {
		t.Run(b.name, func(t *testing.T) {
			store := b.newStore(t)
			var events []*model.Event
			for i := 0; i < 1200; i++ {
				e := &model.Event{Datetime: "2025-01-10 10:00:00", Source: "FILE", Desc: fmt.Sprintf("row %04d", i)}
				switch i % 3 {
				case 1:
					e.Tag = "seen"
				case 2:
					e.Tag = "seen, Malware "
				}
				events = append(events, e)
			}
			if _, err := store.InsertEvents(events, nil); err != nil {
				t.Fatal(err)
			}
			ids := beIDs(t, store)
			app := &App{store: store, driver: b.name}
			counts := beCountUpdates(t)
			rows, err := app.BulkAddTag(ids, "malware")
			if err != nil {
				t.Fatalf("BulkAddTag: %v", err)
			}
			if len(rows) != len(ids) {
				t.Fatalf("returned %d rows, want %d", len(rows), len(ids))
			}
			tags := map[string]int{}
			for i, r := range rows {
				if r.ID != ids[i] {
					t.Fatalf("row %d is id %d, want %d (the order of the selection)", i, r.ID, ids[i])
				}
				stored, _ := beStored(t, store, b.name, "log2timeline", r.ID)
				if stored != r.Tag {
					t.Fatalf("id %d: returned tag %q, stored %q", r.ID, r.Tag, stored)
				}
				tags[r.Tag]++
			}
			want := map[string]int{"malware": 400, "seen,malware": 400, "seen, Malware ": 400}
			if !reflect.DeepEqual(tags, want) {
				t.Errorf("tags = %v, want %v", tags, want)
			}
			// 1200 ids in chunks of 500 is three chunks of three tag lists.
			if n := counts["log2timeline"]; n == 0 || n > 9 {
				t.Errorf("%d UPDATE statements for 1200 rows, want at most 9", n)
			}

			if err := app.BulkSetBookmark(ids, 1); err != nil {
				t.Fatalf("BulkSetBookmark: %v", err)
			}
			var marked int
			if err := store.Conn().QueryRow("SELECT COUNT(*) FROM log2timeline WHERE bookmark = 1").Scan(&marked); err != nil || marked != len(ids) {
				t.Errorf("bookmarked %d rows, %v, want %d", marked, err, len(ids))
			}
		})
	}
}
