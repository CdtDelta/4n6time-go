package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
	"github.com/cdtdelta/4n6time/internal/model"
)

func siEventStat(t *testing.T, store database.Store) int64 {
	t.Helper()
	count, ok, err := store.GetStat(database.StatEventCount)
	if err != nil || !ok {
		t.Fatalf("GetStat: %v %v", ok, err)
	}
	return count
}

// Batches added one at a time are one transaction: all in on Commit, with
// the cached count in step, and all out on Rollback.
func TestStreamInsertCommitAndRollback(t *testing.T) {
	for _, b := range ifBackends() {
		t.Run(b.name, func(t *testing.T) {
			store := b.newStore(t)
			var progress []int
			ins, err := database.BeginInsert(store, func(c int) { progress = append(progress, c) })
			if err != nil {
				t.Fatalf("BeginInsert: %v", err)
			}
			for i := 0; i < 3; i++ {
				if err := ins.Add(insertFixture(4000)); err != nil {
					t.Fatalf("Add %d: %v", i, err)
				}
			}
			n, err := ins.Commit()
			if err != nil || n != 12000 {
				t.Fatalf("Commit = %d, %v; want 12000", n, err)
			}
			ins.Rollback() // after Commit: no effect
			if rows := insertedRows(t, store); len(rows) != 12000 {
				t.Fatalf("%d rows stored, want 12000", len(rows))
			}
			if got := siEventStat(t, store); got != 12000 {
				t.Errorf("cached count = %d, want 12000", got)
			}
			if !reflect.DeepEqual(progress, []int{10000}) {
				t.Errorf("progress = %v, want [10000]", progress)
			}

			ins, err = database.BeginInsert(store, nil)
			if err != nil {
				t.Fatalf("BeginInsert: %v", err)
			}
			if err := ins.Add(insertFixture(500)); err != nil {
				t.Fatalf("Add: %v", err)
			}
			ins.Rollback()
			if err := ins.Add(insertFixture(1)); err == nil {
				t.Error("Add after Rollback succeeded")
			}
			if rows := insertedRows(t, store); len(rows) != 12000 {
				t.Errorf("%d rows after a rollback, want 12000", len(rows))
			}
			if got := siEventStat(t, store); got != 12000 {
				t.Errorf("cached count after a rollback = %d, want 12000", got)
			}
		})
	}
}

// What a streamed insert stores is what InsertEvents stores.
func TestStreamInsertMatchesInsertEvents(t *testing.T) {
	for _, b := range ifBackends() {
		t.Run(b.name, func(t *testing.T) {
			events := insertFixture(300)
			whole := b.newStore(t)
			if _, err := whole.InsertEvents(events, nil); err != nil {
				t.Fatal(err)
			}
			streamed := b.newStore(t)
			ins, err := database.BeginInsert(streamed, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Uneven batches: PostgreSQL sends the small ones row by row.
			for _, cut := range [][2]int{{0, 7}, {7, 180}, {180, 181}, {181, 300}} {
				if err := ins.Add(events[cut[0]:cut[1]]); err != nil {
					t.Fatalf("Add %v: %v", cut, err)
				}
			}
			if _, err := ins.Commit(); err != nil {
				t.Fatal(err)
			}
			want, got := insertedRows(t, whole), insertedRows(t, streamed)
			if len(got) != len(want) {
				t.Fatalf("%d rows streamed, %d inserted whole", len(got), len(want))
			}
			for i := range want {
				if !reflect.DeepEqual(got[i], want[i]) {
					t.Fatalf("row %d differs:\n streamed %+v\n whole    %+v", i, got[i], want[i])
				}
			}
		})
	}
}

// A batch PostgreSQL's COPY refuses in the middle of a stream is taken back
// alone and sent row by row, the error counts events from the start of the
// import, and the earlier batches go with it on Rollback.
func TestStreamInsertPostgresRefusedBatch(t *testing.T) {
	store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
	if err != nil {
		t.Fatalf("CreatePostgres: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	defer database.SetPGCopyMinRows(1)()
	fellBack := 0
	database.PGCopyFallbackHook = func(error) { fellBack++ }
	t.Cleanup(func() { database.PGCopyFallbackHook = nil })

	ins, err := database.BeginInsert(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ins.Rollback()
	if err := ins.Add(insertFixture(60)); err != nil {
		t.Fatalf("first batch: %v", err)
	}
	bad := insertFixture(60)
	bad[41].StoreNumber = 1 << 40 // does not fit the INT column
	err = ins.Add(bad)
	if err == nil {
		t.Fatal("Add accepted an out-of-range value")
	}
	if fellBack != 1 {
		t.Errorf("fell back %d times, want 1", fellBack)
	}
	if !strings.Contains(err.Error(), "event 102") || !strings.Contains(err.Error(), "store_number") {
		t.Errorf("error = %v, want it to name event 102 and store_number", err)
	}
	ins.Rollback()
	if rows := insertedRows(t, store); len(rows) != 0 {
		t.Errorf("%d rows stored after a failed stream, want 0", len(rows))
	}
	if got := siEventStat(t, store); got != 0 {
		t.Errorf("cached count = %d, want 0", got)
	}
}

// A streamed SQLite import does not know its size at the start. Once it has
// grown past the threshold the indexes are set aside, and they are back,
// whole, after Commit and after Rollback.
func TestStreamInsertSQLiteIndexes(t *testing.T) {
	store := ifBackends()[0].newStore(t)
	indexes := func() []string {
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
	before := indexes()
	if len(before) < 2 {
		t.Fatalf("new database has %d indexes", len(before))
	}
	defer database.SetSQLiteDeferIndexMinRows(100)()

	ins, err := database.BeginInsert(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ { // crosses 100 rows on the third batch
		if err := ins.Add(insertFixture(40)); err != nil {
			t.Fatalf("Add %d: %v", i, err)
		}
	}
	if _, err := ins.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := indexes(); !reflect.DeepEqual(got, before) {
		t.Fatalf("after Commit the indexes are\n %v\nwant\n %v", got, before)
	}

	ins, err = database.BeginInsert(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ins.Add(insertFixture(600)); err != nil { // larger than the table: set aside
		t.Fatal(err)
	}
	ins.Rollback()
	if got := indexes(); !reflect.DeepEqual(got, before) {
		t.Fatalf("after Rollback the indexes are\n %v\nwant\n %v", got, before)
	}

	var check string
	if err := store.Conn().QueryRow("PRAGMA integrity_check").Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check = %q, %v", check, err)
	}
	var viaIndex, viaTable int
	if err := store.Conn().QueryRow("SELECT COUNT(*) FROM log2timeline INDEXED BY datetime_idx WHERE datetime > '2024-02-01'").Scan(&viaIndex); err != nil {
		t.Fatal(err)
	}
	if err := store.Conn().QueryRow("SELECT COUNT(*) FROM log2timeline NOT INDEXED WHERE datetime > '2024-02-01'").Scan(&viaTable); err != nil {
		t.Fatal(err)
	}
	if viaIndex != viaTable || viaTable == 0 {
		t.Errorf("datetime index finds %d rows, the table has %d", viaIndex, viaTable)
	}
}

// pushEvents copies every event, with its import, across several batches,
// and what arrives is what a whole-slice insert of the source rows stores.
func TestPushEventsStreams(t *testing.T) {
	for _, b := range ifBackends() {
		t.Run(b.name, func(t *testing.T) {
			src := ifBackends()[0].newStore(t)
			importID, err := src.CreateImport(model.ImportRecord{Filename: "a.csv", Format: "CSV"})
			if err != nil {
				t.Fatal(err)
			}
			events := insertFixture(pushBatchSize*2 + 123)
			for i, e := range events {
				e.Desc = fmt.Sprintf("row %06d", i)
				e.Notes = "n" // the fixture's NUL byte never passes the import gate
				if i%10 != 7 {
					e.ImportID = importID
				}
			}
			if _, err := src.InsertEvents(events, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := src.InsertExaminerNote("2024-02-02 00:00:00", "a note", "", ""); err != nil {
				t.Fatal(err)
			}

			dst := b.newStore(t)
			idMap, err := copyImportRecords(src, dst, nil)
			if err != nil {
				t.Fatalf("copyImportRecords: %v", err)
			}
			var read, inserted []int
			res, err := pushEvents(src, dst, idMap,
				func(c int) { read = append(read, c) }, func(c int) { inserted = append(inserted, c) })
			if err != nil {
				t.Fatalf("pushEvents: %v", err)
			}
			if res.Inserted != len(events) || res.Read != len(events) || res.DroppedNotes != 0 || res.ClearedImports != 0 {
				t.Errorf("result = %+v, want %d read and inserted", res, len(events))
			}
			if !reflect.DeepEqual(read, []int{10000}) || !reflect.DeepEqual(inserted, []int{10000}) {
				t.Errorf("progress read %v inserted %v, want [10000] each", read, inserted)
			}
			want, got := insertedRows(t, src), insertedRows(t, dst)
			if len(got) != len(want) {
				t.Fatalf("%d rows pushed, want %d", len(got), len(want))
			}
			for i := range want {
				w := want[i]
				if w.ImportID != 0 {
					w.ImportID = idMap[w.ImportID]
				}
				if !reflect.DeepEqual(got[i], w) {
					t.Fatalf("row %d differs:\n pushed %+v\n source %+v", i, got[i], w)
				}
			}
			if got := siEventStat(t, dst); got != int64(len(events)) {
				t.Errorf("cached count = %d, want %d", got, len(events))
			}
		})
	}
}

// A push that fails part-way keeps nothing on the target.
func TestPushEventsFailureKeepsNothing(t *testing.T) {
	src := ifBackends()[0].newStore(t)
	events := insertFixture(pushBatchSize + 50)
	for i, e := range events {
		e.Datetime = fmt.Sprintf("2024-03-01 00:%02d:%02d", i/60%60, i%60)
		if i/3600 > 0 {
			e.Datetime = fmt.Sprintf("2024-03-01 %02d:%02d:%02d", i/3600, i/60%60, i%60)
		}
	}
	events[len(events)-10].StoreNumber = 1 << 40 // fits SQLite, not PostgreSQL's INT
	if _, err := src.InsertEvents(events, nil); err != nil {
		t.Fatal(err)
	}
	dst, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
	if err != nil {
		t.Fatalf("CreatePostgres: %v", err)
	}
	t.Cleanup(func() { dst.Close() })
	res, err := pushEvents(src, dst, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "store_number") {
		t.Fatalf("pushEvents = %+v, %v; want an error naming store_number", res, err)
	}
	if res.Inserted != 0 {
		t.Errorf("Inserted = %d, want 0", res.Inserted)
	}
	if rows := insertedRows(t, dst); len(rows) != 0 {
		t.Errorf("%d rows on the target after a failed push, want 0", len(rows))
	}
}

// An export is written beside its target and moved into place when whole, so
// one that fails leaves the file that was there, and no partial file.
func TestExportWriterKeepsTheOldFileUntilDone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.csv")
	if err := os.WriteFile(path, []byte("old export"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := newExportWriter(path, nil, exportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(&model.Event{Datetime: "2024-01-01 00:00:00", Desc: "one"}); err != nil {
		t.Fatal(err)
	}
	w.Abort()
	if got, _ := os.ReadFile(path); string(got) != "old export" {
		t.Errorf("after an aborted export the file holds %q", got)
	}
	if _, err := os.Stat(path + exportPartSuffix); !os.IsNotExist(err) {
		t.Errorf("partial file left behind: %v", err)
	}

	w, err = newExportWriter(path, nil, exportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(&model.Event{Datetime: "2024-01-01 00:00:00", Desc: "one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w.Abort() // after Close: no effect
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "one") || strings.Contains(string(got), "old export") {
		t.Errorf("after Close the file holds %q", got)
	}
	if _, err := os.Stat(path + exportPartSuffix); !os.IsNotExist(err) {
		t.Errorf("partial file left behind after Close: %v", err)
	}
}
