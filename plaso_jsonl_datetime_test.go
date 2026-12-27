package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
)

// importPlasoJSONL holds one synthetic raw-format event per Plaso date and time
// class from issue 2, all at 2024-01-15 09:50:00 UTC, and one unset time.
const importPlasoJSONL = `{"__container_type__": "event", "__type__": "AttributeContainer", "data_type": "test:posix", "date_time": {"__class_name__": "PosixTime", "__type__": "DateTimeValues", "timestamp": 1705312200}, "message": "PosixTime", "parser": "p", "timestamp": 1705312200000000, "timestamp_desc": "Creation Time"}
{"__container_type__": "event", "__type__": "AttributeContainer", "data_type": "test:posix_ns", "date_time": {"__class_name__": "PosixTimeInNanoseconds", "__type__": "DateTimeValues", "timestamp": 1705312200123456789}, "message": "PosixTimeInNanoseconds", "parser": "p", "timestamp": 1705312200123457, "timestamp_desc": "Creation Time"}
{"__container_type__": "event", "__type__": "AttributeContainer", "data_type": "test:te", "date_time": {"__class_name__": "TimeElements", "__type__": "DateTimeValues", "time_elements_tuple": [2024, 1, 15, 4, 50, 0], "time_zone_offset": -300}, "message": "TimeElements", "parser": "p", "timestamp": 1705312200000000, "timestamp_desc": "Creation Time"}
{"__container_type__": "event", "__type__": "AttributeContainer", "data_type": "test:te_us", "date_time": {"__class_name__": "TimeElementsInMicroseconds", "__type__": "DateTimeValues", "time_elements_tuple": [2024, 1, 15, 9, 50, 0, 123456]}, "message": "TimeElementsInMicroseconds", "parser": "p", "timestamp": 1705312200123456, "timestamp_desc": "Creation Time"}
{"__container_type__": "event", "__type__": "AttributeContainer", "data_type": "test:notset", "date_time": {"__class_name__": "NotSet", "__type__": "DateTimeValues", "string": "Not set"}, "message": "NotSet", "parser": "p", "timestamp": 0, "timestamp_desc": "Not a time"}
`

func TestImportPlasoJSONLDatetimes(t *testing.T) {
	check := func(t *testing.T, app *App, unset string) {
		path := writeImportFile(t, filepath.Join(t.TempDir(), "plaso.jsonl"), importPlasoJSONL)
		if _, err := app.ImportCSV(path, ""); err != nil {
			t.Fatalf("ImportCSV: %v", err)
		}
		result, err := app.QueryEvents(QueryRequest{Page: 1, PageSize: 100})
		if err != nil {
			t.Fatalf("QueryEvents: %v", err)
		}
		if len(result.Events) != 5 {
			t.Fatalf("got %d events, want 5", len(result.Events))
		}
		for _, e := range result.Events {
			if e.Desc == "NotSet" {
				if e.Datetime != unset {
					t.Errorf("NotSet datetime = %q, want %q", e.Datetime, unset)
				}
				continue
			}
			if got := strings.Replace(e.Datetime, "T", " ", 1); !strings.HasPrefix(got, "2024-01-15 09:50:00") {
				t.Errorf("%s datetime = %q, want 2024-01-15 09:50:00", e.Desc, e.Datetime)
			}
		}
	}

	t.Run("sqlite", func(t *testing.T) {
		check(t, newImportTestApp(t), "Not a time")
	})
	t.Run("postgres", func(t *testing.T) {
		store, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
		if err != nil {
			t.Fatalf("CreatePostgres: %v", err)
		}
		t.Cleanup(func() { store.Close() })
		check(t, &App{store: store, driver: "postgres"}, "")
	})
}
