package main

import (
	"database/sql"
	"reflect"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
)

// pfObjects lists every table, index, sequence, and view outside the system
// schemas, with its columns, so anything added or altered shows.
func pfObjects(t *testing.T, conn *sql.DB) []string {
	t.Helper()
	rows, err := conn.Query(`SELECT n.nspname || '.' || c.relname || ' ' || c.relkind::text || ' ' ||
			COALESCE(string_agg(a.attname || ':' || a.atttypid::regtype::text, ',' ORDER BY a.attnum), '')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0
		WHERE n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		GROUP BY n.nspname, c.relname, c.relkind ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	objects := []string{}
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			t.Fatal(err)
		}
		objects = append(objects, o)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return objects
}

// TestConnectLeavesOtherPostgresDatabaseUnchanged connects to databases with
// no log2timeline table: another program's, and an empty one. Both fail with
// the no-schema message, and neither gains a table.
func TestConnectLeavesOtherPostgresDatabaseUnchanged(t *testing.T) {
	for name, setup := range map[string]string{
		"other program": "CREATE TABLE cases (id SERIAL PRIMARY KEY, title TEXT)",
		"empty":         "",
	} {
		t.Run(name, func(t *testing.T) {
			connStr := mxCreatePGDatabase(t)
			conn, err := sql.Open("pgx", connStr)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if setup != "" {
				if _, err := conn.Exec(setup); err != nil {
					t.Fatal(err)
				}
			}
			before := pfObjects(t, conn)

			app := &App{}
			host, port, dbName, user, password, sslMode := ccPGParts(t, connStr)
			if _, err := app.ConnectPostgres(host, port, dbName, user, password, sslMode); err == nil {
				app.store.Close()
				t.Fatal("connected to a database without log2timeline")
			}
			if f := app.GetOpenFailure(); f == nil || f.Message != openMsgNoPGSchema {
				t.Errorf("failure = %+v, want message %q", f, openMsgNoPGSchema)
			}
			if needs, err := database.PostgresOffsetNeedsUpgrade(connStr); err != nil || needs {
				t.Errorf("PostgresOffsetNeedsUpgrade = %v, %v; want false", needs, err)
			}
			if after := pfObjects(t, conn); !reflect.DeepEqual(before, after) {
				t.Errorf("database changed:\nbefore %q\nafter  %q", before, after)
			}
		})
	}
}

// TestConnectFindsTimelineThroughSearchPath opens a timeline in a schema other
// than public, which the connection reaches through its search_path.
func TestConnectFindsTimelineThroughSearchPath(t *testing.T) {
	connStr := mxCreatePGDatabase(t)
	conn, err := sql.Open("pgx", connStr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec("CREATE SCHEMA casework"); err != nil {
		t.Fatal(err)
	}
	sep := " " // keyword form; the URL form takes a query parameter
	if strings.Contains(connStr, "://") {
		sep = "?"
		if strings.Contains(connStr, "?") {
			sep = "&"
		}
	}
	inSchema := connStr + sep + "search_path=casework"
	store, err := database.CreatePostgres(inSchema, nil)
	if err != nil {
		t.Fatalf("CreatePostgres: %v", err)
	}
	store.Close()

	store, err = database.OpenPostgres(inSchema)
	if err != nil {
		t.Fatalf("OpenPostgres through search_path: %v", err)
	}
	store.Close()

	before := pfObjects(t, conn)
	if store, err := database.OpenPostgres(connStr); err == nil {
		store.Close()
		t.Error("opened without the schema in the search_path")
	}
	if after := pfObjects(t, conn); !reflect.DeepEqual(before, after) {
		t.Errorf("database changed:\nbefore %q\nafter  %q", before, after)
	}
}
