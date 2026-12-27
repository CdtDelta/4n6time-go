package database

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/model"
)

// dirHashes returns the SHA-256 of every file in dir by name, so a changed,
// added, or removed file shows as a difference.
func dirHashes(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]string{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		hashes[e.Name()] = hex.EncodeToString(sum[:])
	}
	return hashes
}

func checkUnchanged(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	after := dirHashes(t, dir)
	for name, sum := range before {
		if after[name] != sum {
			t.Errorf("%s changed or is gone", name)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			t.Errorf("%s was left beside the file", name)
		}
	}
}

// writeSQLite runs stmts on a new SQLite file and copies it to dir/name. With
// wal set, the copy is taken while the connection is open and nothing has been
// checkpointed, so the -wal beside it holds the data; the -shm is not copied.
func writeSQLite(t *testing.T, dir, name string, wal bool, stmts ...string) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src.db")
	conn, err := sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	if wal {
		stmts = append([]string{"PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0"}, stmts...)
	}
	for _, stmt := range stmts {
		if _, err := conn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	suffixes := []string{""}
	if wal {
		suffixes = append(suffixes, "-wal")
	}
	for _, suffix := range suffixes {
		data, err := os.ReadFile(src + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+suffix), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, name)
}

// oddNames are file names with characters that mean something in a SQLite URI.
func oddNames() []string {
	names := []string{"plain.db", "with space.db", "a#b.db", "a%20b%.db"}
	if runtime.GOOS != "windows" { // not allowed in a Windows file name
		names = append(names, "what?mode=ro.db", "a b#1%41?x=1&y.db")
	}
	return names
}

func TestOpenSQLiteRejectsOtherDatabasesUnchanged(t *testing.T) {
	for _, name := range oddNames() {
		for _, wal := range []bool{false, true} {
			t.Run(name+map[bool]string{true: " wal"}[wal], func(t *testing.T) {
				dir := t.TempDir()
				path := writeSQLite(t, dir, name, wal,
					"CREATE TABLE history (url TEXT)",
					"INSERT INTO history VALUES ('how to use log2timeline')")
				before := dirHashes(t, dir)

				db, err := OpenSQLite(path)
				if err == nil {
					db.Close()
					t.Fatal("a database without log2timeline opened")
				}
				if !strings.Contains(err.Error(), "no such table: log2timeline") {
					t.Errorf("error = %v, want the missing log2timeline table", err)
				}
				checkUnchanged(t, dir, before)
			})
		}
	}
}

func TestOpenSQLiteRejectsNonDatabaseUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("log2timeline notes\n", 500)), 0o644); err != nil {
		t.Fatal(err)
	}
	before := dirHashes(t, dir)
	if db, err := OpenSQLite(path); err == nil {
		db.Close()
		t.Fatal("a text file opened")
	}
	checkUnchanged(t, dir, before)

	// A path with no file must not leave a new empty database.
	if db, err := OpenSQLite(filepath.Join(dir, "missing.db")); err == nil {
		db.Close()
		t.Fatal("a missing file opened")
	}
	checkUnchanged(t, dir, before)
}

func TestOpenSQLiteOddPathsAndWAL(t *testing.T) {
	// The oldest layout: only the main table, without bookmark or import_id.
	legacy := []string{
		`CREATE TABLE log2timeline (timezone TEXT, MACB TEXT, source TEXT, sourcetype TEXT,
			type TEXT, user TEXT, host TEXT, desc TEXT, filename TEXT, inode TEXT, notes TEXT,
			format TEXT, extra TEXT, datetime DATETIME, reportnotes TEXT, inreport TEXT, tag TEXT,
			color TEXT, offset INT, store_number INT, store_index INT, vss_store_number INT,
			URL TEXT, record_number TEXT, event_identifier TEXT, event_type TEXT,
			source_name TEXT, user_sid TEXT, computer_name TEXT)`,
		"INSERT INTO log2timeline (datetime, desc) VALUES ('2025-01-10 10:00:00', 'one')",
	}
	for _, name := range oddNames() {
		for _, wal := range []bool{false, true} {
			t.Run(name+map[bool]string{true: " wal"}[wal], func(t *testing.T) {
				dir := t.TempDir()
				path := writeSQLite(t, dir, name, wal, legacy...)
				db, err := OpenSQLite(path)
				if err != nil {
					t.Fatalf("OpenSQLite: %v", err)
				}
				defer db.Close()
				if n, err := db.CountEvents("", nil); err != nil || n != 1 {
					t.Errorf("CountEvents = %d, %v; want 1", n, err)
				}
			})
		}
	}
}

func TestCreateSQLiteOddPaths(t *testing.T) {
	for _, name := range oddNames() {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, name)
			db, err := CreateSQLite(path, nil)
			if err != nil {
				t.Fatalf("CreateSQLite: %v", err)
			}
			if err := db.InsertEvent(&model.Event{Datetime: "2025-01-10 10:00:00", Desc: "one"}); err != nil {
				t.Fatal(err)
			}
			db.Close()
			if got := dirHashes(t, dir); len(got) != 1 || got[name] == "" {
				t.Errorf("files = %v, want only %q", got, name)
			}
		})
	}
}

func TestFileContainsAcrossBlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	want := []byte("needle")
	for _, at := range []int{0, 1<<20 - 3, 2 << 20} {
		data := bytes.Repeat([]byte("n"), 3<<20)
		copy(data[at:], want)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if ok, err := fileContains(path, want); err != nil || !ok {
			t.Errorf("at %d: found %v, %v; want true", at, ok, err)
		}
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("n"), 3<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := fileContains(path, want); err != nil || ok {
		t.Errorf("found %v, %v in a file without it; want false", ok, err)
	}
}
