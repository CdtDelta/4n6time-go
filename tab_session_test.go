package main

import (
	"path/filepath"
	"testing"

	"github.com/cdtdelta/4n6time/internal/database"
)

// The first close of a new database saves its tabs, before any reopen has run
// the open-time migration, so the table must come with the schema.
func TestTabSessionSavedInNewDatabase(t *testing.T) {
	check := func(t *testing.T, driver, target string) {
		store, err := database.CreateStore(driver, target, nil)
		if err != nil {
			t.Fatalf("CreateStore: %v", err)
		}
		app := &App{store: store, driver: driver}
		const session = `{"tabs":[{"id":"tab-1"}]}`
		err = app.SaveTabSession(session)
		store.Close()
		if err != nil {
			t.Fatalf("SaveTabSession on a new database: %v", err)
		}

		reopened, err := database.OpenStore(driver, target)
		if err != nil {
			t.Fatalf("OpenStore: %v", err)
		}
		defer reopened.Close()
		app.store = reopened
		if got, err := app.LoadTabSession(); err != nil || got != session {
			t.Errorf("LoadTabSession = %q, %v; want %q", got, err, session)
		}
	}
	t.Run("sqlite", func(t *testing.T) { check(t, "sqlite", filepath.Join(t.TempDir(), "new.db")) })
	t.Run("postgres", func(t *testing.T) { check(t, "postgres", mxCreatePGDatabase(t)) })
}
