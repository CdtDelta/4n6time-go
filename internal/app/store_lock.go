package app

import (
	"errors"
	"time"

	"github.com/cdtdelta/4n6time/internal/database"
)

// The open database (App.store and App.driver) is shared by every call the
// frontend makes, and Wails runs each call on its own goroutine. These rules
// keep a call from using a store another call has closed:
//
//   - A method that uses the open database holds the read lock of storeMu
//     for as long as it runs: defer a.useStore()() as its first line, or
//     useStoreLong for an import, export, push or migration. Helpers assume
//     the lock is held and do not take it again.
//   - Closing or replacing the database takes the write lock, through
//     lockStoreForChange. While a long operation runs it refuses at once
//     with errStoreBusy. Otherwise it cancels the grid and chart requests,
//     holds back new calls, and waits for the running ones to finish.
//
// storeGate makes "check for long operations, then lock" one step: every
// call passes through it on the way in.

// errStoreBusy is returned when the open database cannot be closed or
// replaced because something is still using it.
var errStoreBusy = errors.New("the open database is busy with an import, export or another long operation; wait for it to finish and try again")

// storeChangeWait is how long a close or switch waits for running calls
// that are not long operations. Tests shorten it.
var storeChangeWait = 5 * time.Second

// useStore holds the open database for one call. The returned function
// releases it.
func (a *App) useStore() func() {
	a.storeGate.Lock()
	a.storeMu.RLock()
	a.storeGate.Unlock()
	return a.storeMu.RUnlock
}

// useStoreLong is useStore for a call that can run for minutes. A close or
// switch is refused while one runs, instead of waiting for it.
func (a *App) useStoreLong() func() {
	a.storeGate.Lock()
	a.storeLongOps++
	a.storeMu.RLock()
	a.storeGate.Unlock()
	return func() {
		a.storeMu.RUnlock()
		a.storeGate.Lock()
		a.storeLongOps--
		a.storeGate.Unlock()
	}
}

// lockStoreForChange takes the write lock. It reports false, with nothing
// locked, if a long operation is running or the running calls did not
// finish within wait.
func (a *App) lockStoreForChange(wait time.Duration) bool {
	a.storeGate.Lock()
	defer a.storeGate.Unlock()
	if a.storeLongOps > 0 {
		return false
	}
	return a.waitForStoreUsers(wait)
}

// waitForStoreUsers takes the write lock once the calls holding the read
// lock have finished, giving up after wait. The caller holds storeGate, so
// no new call can start.
func (a *App) waitForStoreUsers(wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		a.gridReq.cancelCurrent()
		a.histReq.cancelCurrent()
		if a.storeMu.TryLock() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// closeStoreLocked closes the open database. The caller holds the write lock.
func (a *App) closeStoreLocked() {
	if a.store == nil {
		return
	}
	if a.driver == "postgres" {
		a.logInfo("PostgreSQL disconnected")
	} else {
		a.logInfo("Database closed: " + a.store.Path())
	}
	a.store.Close()
	a.store = nil
	a.driver = ""
}

// switchStore makes store the open database, closing the previous one. Open,
// connect, and create paths call it only after the new store opened, so a
// failed open never leaves the app with no database. If the previous
// database is busy, nothing changes and the caller still owns store.
func (a *App) switchStore(store database.Store, driver string) error {
	if !a.lockStoreForChange(storeChangeWait) {
		return errStoreBusy
	}
	defer a.storeMu.Unlock()
	if a.store != nil && a.store != store {
		a.closeStoreLocked()
	}
	a.store = store
	a.driver = driver
	return nil
}

// openStorePath returns the open database's path, or "" if none is open.
func (a *App) openStorePath() string {
	defer a.useStore()()
	if a.store == nil {
		return ""
	}
	return a.store.Path()
}

// openDriver returns the open database's driver, or "" if none is open.
func (a *App) openDriver() string {
	defer a.useStore()()
	return a.driver
}

// currentDBInfo is getDBInfo under the read lock.
func (a *App) currentDBInfo() (*DBInfo, error) {
	defer a.useStore()()
	if a.store == nil {
		return nil, errors.New("no database open")
	}
	return a.getDBInfo()
}
