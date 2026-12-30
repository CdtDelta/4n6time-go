package app

import (
	"database/sql"
	"errors"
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

// pfSQLiteApp returns an App with a SQLite database of three events open.
func pfSQLiteApp(t *testing.T) *App {
	t.Helper()
	store := newSQLiteForPush(t, "source.db")
	if _, err := store.InsertEvents(ccEvents(3, "WS1"), nil); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateMetadata(); err != nil {
		t.Fatal(err)
	}
	return &App{store: store, driver: "sqlite"}
}

// TestCreateAndPushAskBeforeAddingToOtherDatabase checks that Create &
// Connect and Push leave a database with another program's tables untouched
// unless told to go ahead, and need no such word for an empty database.
func TestCreateAndPushAskBeforeAddingToOtherDatabase(t *testing.T) {
	const otherProgram = "CREATE TABLE cases (id SERIAL PRIMARY KEY, title TEXT); CREATE SCHEMA billing; CREATE TABLE billing.invoices (id INT)"
	actions := map[string]func(app *App, connStr string, allow bool) error{
		"create": func(app *App, connStr string, allow bool) error {
			host, port, dbName, user, password, sslMode := ccPGParts(t, connStr)
			_, err := app.CreatePostgresDatabase(host, port, dbName, user, password, sslMode, allow)
			return err
		},
		"push": func(app *App, connStr string, allow bool) error {
			host, port, dbName, user, password, sslMode := ccPGParts(t, connStr)
			_, err := app.PushToPostgres(host, port, dbName, user, password, sslMode, allow)
			return err
		},
	}
	for name, act := range actions {
		t.Run(name, func(t *testing.T) {
			newApp := func() *App {
				if name == "push" {
					return pfSQLiteApp(t)
				}
				app := &App{}
				t.Cleanup(func() { app.CloseDatabase() })
				return app
			}
			timelineEvents := func(conn *sql.DB) int {
				var n int
				if err := conn.QueryRow("SELECT count(*) FROM log2timeline").Scan(&n); err != nil {
					t.Fatalf("counting log2timeline: %v", err)
				}
				return n
			}

			t.Run("other program", func(t *testing.T) {
				connStr := mxCreatePGDatabase(t)
				conn, err := sql.Open("pgx", connStr)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if _, err := conn.Exec(otherProgram); err != nil {
					t.Fatal(err)
				}
				before := pfObjects(t, conn)

				app := newApp()
				host, port, dbName, user, password, sslMode := ccPGParts(t, connStr)
				target, err := app.CheckPostgresTarget(host, port, dbName, user, password, sslMode)
				if err != nil {
					t.Fatal(err)
				}
				if !target.SomeoneElses() || target.OtherTableCount != 2 ||
					!reflect.DeepEqual(target.OtherTables, []string{"billing.invoices", "public.cases"}) {
					t.Errorf("target = %+v, want 2 other tables and no timeline", target)
				}

				err = act(app, connStr, false)
				if !errors.Is(err, database.ErrOtherTables) {
					t.Fatalf("without a go-ahead: %v, want ErrOtherTables", err)
				}
				for _, want := range []string{"billing.invoices", "public.cases", "nothing was changed"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not name %q", err, want)
					}
				}
				if after := pfObjects(t, conn); !reflect.DeepEqual(before, after) {
					t.Fatalf("database changed without a go-ahead:\nbefore %q\nafter  %q", before, after)
				}
				if name == "create" && app.store != nil {
					t.Errorf("a refused create left a database open")
				}

				if err := act(app, connStr, true); err != nil {
					t.Fatalf("with a go-ahead: %v", err)
				}
				want := 0
				if name == "push" {
					want = 3
				}
				if n := timelineEvents(conn); n != want {
					t.Errorf("log2timeline has %d events, want %d", n, want)
				}
				var cases int
				if err := conn.QueryRow("SELECT count(*) FROM cases").Scan(&cases); err != nil {
					t.Errorf("the other program's table is gone: %v", err)
				}
			})

			t.Run("empty", func(t *testing.T) {
				connStr := mxCreatePGDatabase(t)
				app := newApp()
				host, port, dbName, user, password, sslMode := ccPGParts(t, connStr)
				target, err := app.CheckPostgresTarget(host, port, dbName, user, password, sslMode)
				if err != nil || target.SomeoneElses() || target.HasTimeline {
					t.Errorf("empty database: target %+v, %v", target, err)
				}
				if err := act(app, connStr, false); err != nil {
					t.Fatalf("empty database: %v", err)
				}
				// It is a timeline now, so a second run needs no go-ahead either.
				target, err = app.CheckPostgresTarget(host, port, dbName, user, password, sslMode)
				if err != nil || !target.HasTimeline || target.SomeoneElses() {
					t.Errorf("after the first run: target %+v, %v", target, err)
				}
				if name == "create" {
					if err := act(app, connStr, false); err != nil {
						t.Errorf("create on an existing timeline: %v", err)
					}
				}
			})
		})
	}
}
