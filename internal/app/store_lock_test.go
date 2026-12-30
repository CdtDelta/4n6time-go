package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cdtdelta/4n6time/internal/database"
)

// slStores returns one populated store per backend under test: SQLite
// always, PostgreSQL when TEST_PG_DSN is set.
func slStores(t *testing.T) map[string]database.Store {
	t.Helper()
	stores := map[string]database.Store{}
	sq := newSQLiteForPush(t, "lock.db")
	stores["sqlite"] = sq
	if roHavePG() {
		pg, err := database.CreatePostgres(mxCreatePGDatabase(t), nil)
		if err != nil {
			t.Fatalf("CreatePostgres: %v", err)
		}
		t.Cleanup(func() { pg.Close() })
		stores["postgres"] = pg
	}
	for name, s := range stores {
		if _, err := s.InsertEvents(ccEvents(3, "WS1"), nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := s.UpdateMetadata(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return stores
}

// slShortWait shortens the close and switch wait for one test.
func slShortWait(t *testing.T, d time.Duration) {
	t.Helper()
	old := storeChangeWait
	storeChangeWait = d
	t.Cleanup(func() { storeChangeWait = old })
}

// closeWatchStore records whether Close ran while a query was inside it.
type closeWatchStore struct {
	*blockingStore
	inside      atomic.Int32
	closedInUse atomic.Bool
	closed      atomic.Bool
}

func (s *closeWatchStore) ExecuteCountQueryContext(ctx context.Context, q string, args []interface{}) (int64, error) {
	s.inside.Add(1)
	defer s.inside.Add(-1)
	return s.blockingStore.ExecuteCountQueryContext(ctx, q, args)
}

func (s *closeWatchStore) Close() error {
	if s.inside.Load() > 0 {
		s.closedInUse.Store(true)
	}
	s.closed.Store(true)
	return s.blockingStore.Close()
}

// TestCloseWaitsForRunningQuery closes the database while a grid query is
// inside the store: the close cancels the query, waits for it to leave the
// store, and only then closes it.
func TestCloseWaitsForRunningQuery(t *testing.T) {
	for driver, store := range slStores(t) {
		t.Run(driver, func(t *testing.T) {
			ws := &closeWatchStore{blockingStore: &blockingStore{Store: store}}
			a := &App{store: ws, driver: driver}
			started := ws.arm()
			queryErr := make(chan error, 1)
			go func() {
				_, err := a.QueryEvents(QueryRequest{Page: 1, PageSize: 50})
				queryErr <- err
			}()
			rsWait(t, started)

			if err := a.CloseDatabase(); err != nil {
				t.Fatalf("CloseDatabase: %v", err)
			}
			if err := <-queryErr; !errors.Is(err, errSuperseded) {
				t.Errorf("query error = %v, want errSuperseded", err)
			}
			if !ws.closed.Load() {
				t.Errorf("the store was not closed")
			}
			if ws.closedInUse.Load() {
				t.Errorf("the store was closed while the query was still inside it")
			}
			if a.store != nil || a.driver != "" {
				t.Errorf("after close: store %v driver %q, want none", a.store, a.driver)
			}
			if _, err := a.QueryEvents(QueryRequest{Page: 1, PageSize: 50}); err == nil || !strings.Contains(err.Error(), "no database open") {
				t.Errorf("query after close: %v, want no database open", err)
			}
		})
	}
}

// gateStore holds UpdateMetadata, the last store call of an import, until
// released, and closes entered when the import reaches it.
type gateStore struct {
	database.Store
	entered chan struct{}
	release chan struct{}
	closed  atomic.Bool
}

func (s *gateStore) UpdateMetadata() error {
	close(s.entered)
	<-s.release
	return s.Store.UpdateMetadata()
}

func (s *gateStore) Close() error {
	s.closed.Store(true)
	return s.Store.Close()
}

// TestCloseAndSwitchRefusedDuringImport runs an import into the open
// database and, while it is still writing, tries to close the database and
// to open another one. Both are refused, the import finishes into the
// database it started in, and the close then works.
func TestCloseAndSwitchRefusedDuringImport(t *testing.T) {
	other := filepath.Join(t.TempDir(), "other.db")
	o, err := database.CreateStore("sqlite", other, nil)
	if err != nil {
		t.Fatal(err)
	}
	o.Close()

	for driver, store := range slStores(t) {
		t.Run(driver, func(t *testing.T) {
			slShortWait(t, 100*time.Millisecond)
			gs := &gateStore{Store: store, entered: make(chan struct{}), release: make(chan struct{})}
			a := &App{store: gs, driver: driver}
			before, err := store.CountEvents("", nil)
			if err != nil {
				t.Fatal(err)
			}

			importErr := make(chan error, 1)
			go func() {
				_, err := a.ImportCSV(ifTLN(t), "")
				importErr <- err
			}()
			rsWait(t, gs.entered)

			if err := a.CloseDatabase(); !errors.Is(err, errStoreBusy) {
				t.Errorf("CloseDatabase during import = %v, want errStoreBusy", err)
			}
			if _, err := a.loadDatabase(other); !errors.Is(err, errStoreBusy) {
				t.Errorf("open during import = %v, want errStoreBusy", err)
			}
			if gs.closed.Load() {
				t.Fatalf("the store was closed under a running import")
			}
			if a.store != database.Store(gs) || a.driver != driver {
				t.Errorf("the open database changed during the import")
			}
			// Reads still work while the import holds the database.
			if _, err := a.GetTags(); err != nil {
				t.Errorf("GetTags during import: %v", err)
			}

			close(gs.release)
			if err := <-importErr; err != nil {
				t.Fatalf("ImportCSV: %v", err)
			}
			after, err := store.CountEvents("", nil)
			if err != nil {
				t.Fatal(err)
			}
			if after <= before {
				t.Errorf("events after import = %d, before = %d", after, before)
			}
			if err := a.CloseDatabase(); err != nil {
				t.Errorf("CloseDatabase after import: %v", err)
			}
			if !gs.closed.Load() {
				t.Errorf("the store was not closed after the import")
			}
		})
	}
}

// TestSwitchDatabaseUnderLoad opens, replaces and closes the database while
// other goroutines query it. Every call must either work or report that no
// database is open or that it was superseded; none may reach a closed store.
// Run with -race to check the store field itself.
func TestSwitchDatabaseUnderLoad(t *testing.T) {
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "a.db"), filepath.Join(dir, "b.db")}
	for _, p := range paths {
		s, err := database.CreateStore("sqlite", p, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.InsertEvents(ccEvents(50, "WS1"), nil); err != nil {
			t.Fatal(err)
		}
		if err := s.UpdateMetadata(); err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
	pgConn := ""
	if roHavePG() {
		pgConn = mxCreatePGDatabase(t)
		s, err := database.CreatePostgres(pgConn, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.InsertEvents(ccEvents(50, "WS1"), nil); err != nil {
			t.Fatal(err)
		}
		s.Close()
	}

	a := &App{}
	t.Cleanup(func() { a.CloseDatabase() })
	allowed := func(err error) bool {
		return err == nil || errors.Is(err, errSuperseded) || strings.Contains(err.Error(), "no database open")
	}
	var bad sync.Map
	stop := make(chan struct{})
	var wg sync.WaitGroup
	calls := []func() error{
		func() error { _, err := a.QueryEvents(QueryRequest{Page: 1, PageSize: 20}); return err },
		func() error { _, err := a.GetTimelineHistogram(QueryRequest{}); return err },
		func() error { _, err := a.GetTags(); return err },
		func() error { _, err := a.GetMinMaxDate(); return err },
		func() error { _, err := a.GetFilterValues("", "", ""); return err },
		func() error {
			info, err := a.GetCurrentDBInfo()
			_ = info
			return err
		},
	}
	for i, call := range calls {
		wg.Add(1)
		go func(i int, call func() error) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if err := call(); !allowed(err) {
					bad.Store(i, err)
				}
			}
		}(i, call)
	}

	deadline := time.Now().Add(2 * time.Second)
	for n := 0; time.Now().Before(deadline); n++ {
		switch {
		case n%5 == 4:
			if err := a.CloseDatabase(); err != nil {
				t.Errorf("CloseDatabase: %v", err)
			}
		case pgConn != "" && n%3 == 2:
			s, err := database.OpenStore("postgres", pgConn)
			if err != nil {
				t.Fatalf("OpenStore postgres: %v", err)
			}
			if err := a.switchStore(s, "postgres"); err != nil {
				s.Close()
				t.Errorf("switch to PostgreSQL: %v", err)
			}
		default:
			if _, err := a.loadDatabase(paths[n%2]); err != nil {
				t.Errorf("loadDatabase: %v", err)
			}
		}
	}
	close(stop)
	wg.Wait()
	bad.Range(func(k, v interface{}) bool {
		t.Errorf("call %v reached a database it should not have: %v", k, v)
		return true
	})
}
