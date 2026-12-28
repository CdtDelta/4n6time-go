package database

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// errNotTimeline is returned for a valid SQLite file with no log2timeline
// table. The text is SQLite's own, which openFailureMessage in package main
// matches to explain that the file is not a 4n6time database.
var errNotTimeline = errors.New("no such table: log2timeline")

// checkTimelineDatabase returns nil when the SQLite file at path has a
// log2timeline table, which every 4n6time version creates. OpenSQLite calls it
// before anything that can write, because the open-time migration would add
// tables to any SQLite file, and the file picked by mistake may be evidence.
//
// The check changes nothing and leaves no -wal, -shm, or -journal file behind:
// immutable=1 makes SQLite read the main file only, without locks. That also
// makes it ignore a -wal or hot -journal beside the file, so when the main file
// does not show the table, those files are searched for its schema row.
func checkTimelineDatabase(path string) error {
	uri, err := sqliteFileURI(path)
	if err != nil {
		return err
	}
	conn, err := sql.Open("sqlite", uri+"?mode=ro&immutable=1")
	if err != nil {
		return err
	}
	defer conn.Close()

	var count int
	err = conn.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND lower(name) = 'log2timeline'").Scan(&count)
	if err == nil && count > 0 {
		return nil
	}
	if err == nil {
		err = errNotTimeline
	}

	for _, suffix := range []string{"-wal", "-journal"} {
		found, scanErr := fileContains(path+suffix, timelineSchemaRow)
		if scanErr != nil && !errors.Is(scanErr, fs.ErrNotExist) {
			return fmt.Errorf("reading %s: %w", filepath.Base(path)+suffix, scanErr)
		}
		if found {
			return nil
		}
	}
	return err
}

// timelineSchemaRow is how SQLite stores the start of the log2timeline row of
// sqlite_master: the type, name, and tbl_name columns, with nothing between
// them. Matching all three keeps text that only mentions log2timeline, such as
// a browser history, from passing.
var timelineSchemaRow = []byte("tablelog2timelinelog2timeline")

// fileContains reports whether the file at path contains want. It reads in
// blocks, since a -wal file can be large.
func fileContains(path string, want []byte) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	buf := make([]byte, 0, 1<<20+len(want))
	block := make([]byte, 1<<20)
	for {
		n, err := f.Read(block)
		buf = append(buf, block[:n]...)
		if bytes.Contains(buf, want) {
			return true, nil
		}
		// Keep the tail, so a match across two blocks is found.
		if keep := len(want) - 1; len(buf) > keep {
			buf = append(buf[:0], buf[len(buf)-keep:]...)
		}
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}

// sqliteFileURI returns path as a file: URI for SQLite, with characters such
// as ?, #, and % escaped.
func sqliteFileURI(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", path, err)
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows drive path: file:///C:/...
	}
	return "file://" + (&url.URL{Path: p}).EscapedPath(), nil
}

// sqliteBusyTimeout is how long a connection waits on a locked database
// before it gives up with SQLITE_BUSY.
const sqliteBusyTimeout = "_pragma=busy_timeout(5000)"

// sqliteDSN returns path as a file: URI that sets the busy timeout. The
// timeout is in the connection string because database/sql keeps a pool: a
// PRAGMA run once reaches one connection, and the others would fail at once
// on a locked database. The URI also escapes a "?" in the path, which the
// driver would otherwise read as the start of its options and so open, or
// create, a different file.
func sqliteDSN(path string) string {
	if path == "" || strings.HasPrefix(path, ":memory:") || strings.HasPrefix(path, "file:") {
		return path
	}
	uri, err := sqliteFileURI(path)
	if err != nil {
		return path
	}
	return uri + "?" + sqliteBusyTimeout
}
