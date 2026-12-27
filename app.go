package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/cdtdelta/4n6time/internal/database"
	"github.com/cdtdelta/4n6time/internal/importer"
	"github.com/cdtdelta/4n6time/internal/model"
	"github.com/cdtdelta/4n6time/internal/query"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App is the main application struct that Wails binds to the frontend.
// All exported methods become callable from JavaScript.
type App struct {
	ctx     context.Context
	store   database.Store
	driver  string // "sqlite" or "postgres"
	closing bool   // true once ForceQuit is called, lets OnBeforeClose pass through

	// Logging
	logFile    *os.File
	logEnabled bool
	logPath    string
	logPersist bool
	logMu      sync.Mutex

	// lastImportFailure is the failure from the most recent ImportCSV call,
	// read by the frontend's failure dialog (GetLastImportFailure).
	// importFailMu guards it, lastReadOnlyOpen, and lastOpenFailure.
	lastImportFailure *ImportFailure
	importFailMu      sync.Mutex

	// lastReadOnlyOpen is set when the most recent OpenDatabase failed because
	// the database needs a migration and is on read-only storage
	// (GetReadOnlyOpenFailure).
	lastReadOnlyOpen *ReadOnlyOpenFailure

	// lastOpenFailure is set when the most recent open, connect, or create
	// failed for any other reason (GetOpenFailure).
	lastOpenFailure *OpenFailure

	// One in-flight request per kind; starting one cancels the previous
	// (request_slots.go). gridReq covers QueryEvents and AdvancedSearch (page
	// and counts), histReq covers GetTimelineHistogram, and connectReq covers
	// ConnectPostgres and CreatePostgresDatabase (CancelPostgresConnect).
	gridReq    requestSlot
	histReq    requestSlot
	connectReq requestSlot
}

// NewApp creates a new App instance.
func NewApp() *App {
	return &App{}
}

// -- Logging Infrastructure --

// loggingConfig is the persistent logging configuration stored in the user's config directory.
type loggingConfig struct {
	Enabled  bool   `json:"enabled"`
	FilePath string `json:"filePath"`
	Persist  bool   `json:"persist"`
}

// LoggingStatus is returned to the frontend to show current logging state.
type LoggingStatus struct {
	Enabled  bool   `json:"enabled"`
	FilePath string `json:"filePath"`
	Persist  bool   `json:"persist"`
}

func loggingConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "4n6time", "logging.json")
}

func (a *App) logWrite(level, msg string) {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	if !a.logEnabled || a.logFile == nil {
		return
	}
	ts := time.Now().Format("2006-01-02 15:04:05")
	fmt.Fprintf(a.logFile, "%s [%s] %s\n", ts, level, logLine(msg))
}

// logLineBreaks replaces the characters a log reader treats as a line end
// with their visible escapes.
var logLineBreaks = strings.NewReplacer(
	"\r", `\r`,
	"\n", `\n`,
	"\u0085", `\u0085`, // next line
	"\u2028", `\u2028`, // line separator
	"\u2029", `\u2029`, // paragraph separator
)

// logLine keeps msg on one line. Messages carry file names, tags, labels and
// error text taken from evidence, and a line break in one of them would let
// that text start a new line that reads as a log entry of its own.
func logLine(msg string) string {
	return logLineBreaks.Replace(msg)
}

func (a *App) logInfo(msg string)  { a.logWrite("INFO", msg) }
func (a *App) logWarn(msg string)  { a.logWrite("WARN", msg) }
func (a *App) logError(msg string) { a.logWrite("ERROR", msg) }

func (a *App) loadLoggingConfig() {
	path := loggingConfigPath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var cfg loggingConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return
	}
	a.logPersist = cfg.Persist
	if cfg.Persist && cfg.Enabled && cfg.FilePath != "" {
		f, err := os.OpenFile(cfg.FilePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return
		}
		a.logFile = f
		a.logEnabled = true
		a.logPath = cfg.FilePath
	}
}

func (a *App) saveLoggingConfig() {
	path := loggingConfigPath()
	if path == "" {
		return
	}
	cfg := loggingConfig{
		Enabled:  a.logEnabled,
		FilePath: a.logPath,
		Persist:  a.logPersist,
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Dir(path), 0755)
	os.WriteFile(path, data, 0600)
}

// startup is called when the app starts. The context is saved
// so we can call runtime methods (dialogs, events, etc.)
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.loadLoggingConfig()
	a.logInfo("Application started, version " + Version)
}

// shutdown is called when the app is closing.
func (a *App) shutdown(ctx context.Context) {
	a.logInfo("Application shutting down")
	if a.store != nil {
		a.store.Close()
	}
	a.logMu.Lock()
	if a.logFile != nil {
		a.logFile.Close()
		a.logFile = nil
	}
	a.logMu.Unlock()
}

// OnBeforeClose is called by Wails when the user closes the window.
// If ForceQuit has already set the closing flag, allow the close to proceed.
// Otherwise emit an event so the frontend can show its confirmation dialog.
func (a *App) OnBeforeClose(ctx context.Context) (prevent bool) {
	if a.closing {
		return false // let Wails proceed with shutdown
	}
	runtime.EventsEmit(a.ctx, "app:before-close")
	return true
}

// ForceQuit sets the closing flag then calls runtime.Quit.
// The Wails shutdown lifecycle calls shutdown() which handles store cleanup.
func (a *App) ForceQuit() {
	a.closing = true
	runtime.Quit(a.ctx)
}

// -- File Operations --

// CloseDatabase closes the current database and returns to the welcome screen.
func (a *App) CloseDatabase() {
	if a.store != nil {
		if a.driver == "postgres" {
			a.logInfo("PostgreSQL disconnected")
		} else {
			a.logInfo("Database closed: " + a.store.Path())
		}
		a.store.Close()
		a.store = nil
		a.driver = ""
	}
}

// OpenDatabase opens a file dialog and loads an existing database.
func (a *App) OpenDatabase() (*DBInfo, error) {
	// Clear here as well as in loadDatabase, so a cancelled dialog does not
	// leave an earlier failure for the frontend to find.
	a.setReadOnlyOpenFailure(nil)
	a.setOpenFailure(nil)
	path, err := openDatabaseDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Open 4n6time Database",
		Filters: []runtime.FileFilter{
			{DisplayName: "SQLite Database (*.db)", Pattern: "*.db"},
			{DisplayName: "All Files (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, nil // user cancelled
	}

	return a.loadDatabase(path)
}

// openDatabaseDialog shows OpenDatabase's file chooser. Tests replace it,
// since the Wails dialog needs a runtime context.
var openDatabaseDialog = runtime.OpenFileDialog

// SelectImportFile opens the file dialog for a timeline file to import and
// returns the chosen path, or "" if the user cancelled.
func (a *App) SelectImportFile() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Import Timeline File",
		Filters: []runtime.FileFilter{
			{DisplayName: "Timeline Files (*.csv, *.jsonl, *.tln, *.l2ttln, *.txt)", Pattern: "*.csv;*.jsonl;*.tln;*.l2ttln;*.txt"},
			{DisplayName: "CSV Files (*.csv)", Pattern: "*.csv"},
			{DisplayName: "JSONL Files (*.jsonl)", Pattern: "*.jsonl"},
			{DisplayName: "TLN Files (*.tln, *.l2ttln, *.txt)", Pattern: "*.tln;*.l2ttln;*.txt"},
			{DisplayName: "All Files (*.*)", Pattern: "*.*"},
		},
	})
}

// SelectImportFolder opens the folder chooser for a recursive import and
// returns the chosen path, or "" if the user cancelled.
func (a *App) SelectImportFolder() (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select Folder to Import",
	})
}

// emit sends a Wails event. Without a runtime context (tests, or before startup)
// it does nothing, so the import methods can run headless.
func (a *App) emit(name string, data map[string]interface{}) {
	if a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, name, data)
}

// ImportCSV imports the timeline file at csvPath, creating a new database if
// none is open, and imports the events. csvPath comes from SelectImportFile.
// label is an optional examiner-supplied name (for example a hostname) stored
// on the import record; it may be empty. An empty csvPath cancels the import.
func (a *App) ImportCSV(csvPath, label string) (*DBInfo, error) {
	a.setLastImportFailure(nil)
	if csvPath == "" {
		return nil, nil
	}

	// fail describes every failure for the dialog and the log. Backend and
	// NewDatabase are updated once the target store is known.
	fail := ImportFailure{Path: csvPath, Backend: a.driver}

	// The registry defines detection order; the first matching format wins.
	format, formatLabel, err := importer.DetectFile(csvPath)
	if err != nil {
		fail.Stage = importStageDetect
		return nil, a.importFailed(fail, err)
	}
	formatName := format.Name

	importStart := time.Now()
	a.logInfo("Import started: " + formatName + " from " + csvPath)

	// Determine target store: import into existing database or create new SQLite
	var store database.Store
	importIntoExisting := a.store != nil && (a.driver == "postgres" || a.driver == "sqlite")

	if !importIntoExisting {
		// No database open: prompt for new SQLite file path
		dbPath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title:           "Save Database As",
			DefaultFilename: strings.TrimSuffix(filepath.Base(csvPath), filepath.Ext(csvPath)) + ".db",
			Filters: []runtime.FileFilter{
				{DisplayName: "SQLite Database (*.db)", Pattern: "*.db"},
			},
		})
		if err != nil {
			fail.Stage = importStageCreateDB
			return nil, a.importFailed(fail, err)
		}
		if dbPath == "" {
			return nil, nil
		}

		// Close any existing database
		if a.store != nil {
			a.store.Close()
			a.store = nil
		}

		fail.Backend = "sqlite"
		var createErr error
		store, createErr = database.CreateStore("sqlite", dbPath, nil)
		if createErr != nil {
			fail.Stage = importStageCreateDB
			return nil, a.importFailed(fail, fmt.Errorf("creating database: %w", createErr))
		}
		fail.NewDatabase = dbPath
	} else {
		store = a.store
	}

	a.emit("import:progress", map[string]interface{}{
		"phase": "reading", "message": "Reading " + formatName + " file...", "count": 0, "total": 0,
	})

	progress := &importer.Progress{
		Reading: func(count int) {
			a.emit("import:progress", map[string]interface{}{
				"phase": "reading", "message": fmt.Sprintf("Read %d events...", count), "count": count, "total": 0,
			})
		},
		Status: func(message string, count int) {
			a.emit("import:progress", map[string]interface{}{
				"phase": "reading", "message": message, "count": count, "total": 0,
			})
		},
		InsertStart: func(total int) {
			a.emit("import:progress", map[string]interface{}{
				"phase": "inserting", "message": "Inserting into database...", "count": 0, "total": total,
			})
		},
		Inserting: func(count, total int) {
			a.emit("import:progress", map[string]interface{}{
				"phase": "inserting", "message": fmt.Sprintf("Inserted %d of %d events...", count, total), "count": count, "total": total,
			})
		},
	}

	// closeOnError closes the store only if we created a new one (not for existing databases)
	closeOnError := func() {
		if !importIntoExisting {
			store.Close()
		}
	}

	// ImportFile records the import, stamps its events, and finalizes the record.
	// The import error text is the same one Format.Import produces.
	res, err := importer.ImportFile(csvPath, format, formatLabel, label, store, progress, a.logWrite)
	fail.ImportID = res.ID
	if err != nil {
		closeOnError()
		switch {
		case res.ID == 0:
			fail.Stage = importStageRecord
		case res.ImportErr != nil && res.RecordErr != nil:
			fail.Stage = importStageImportUnrecorded
		case res.ImportErr != nil:
			fail.Stage = importStageImport
		default:
			fail.Stage = importStageFinalize
			fail.EventsAdded = res.Count
		}
		return nil, a.importFailed(fail, err)
	}
	total := res.Count
	fail.EventsAdded = total

	// Update metadata tables
	a.emit("import:progress", map[string]interface{}{
		"phase": "metadata", "message": "Building metadata and indexes...", "count": 0, "total": 0,
	})
	if err := store.UpdateMetadata(); err != nil {
		closeOnError()
		fail.Stage = importStageMetadata
		return nil, a.importFailed(fail, fmt.Errorf("updating metadata: %w", err))
	}
	a.logInfo("Metadata update complete")

	if !importIntoExisting {
		a.store = store
		a.driver = "sqlite"
	}
	a.emit("import:progress", map[string]interface{}{
		"phase": "done", "message": fmt.Sprintf("Import complete: %d events", total), "count": total, "total": total,
	})
	a.logInfo(fmt.Sprintf("Import complete: %d %s events in %s", total, formatName, time.Since(importStart).Round(time.Millisecond)))

	info, err := a.getDBInfo()
	if err != nil {
		fail.Stage = importStageReload
		fail.NewDatabase = "" // the new database is open now
		return nil, a.importFailed(fail, err)
	}
	if info != nil {
		info.ImportedEvents = total
		info.ImportUnparseable = res.Unparseable
		info.ImportWarning = res.Warning
		a.logMu.Lock()
		info.ImportLogEnabled = a.logEnabled
		a.logMu.Unlock()
	}
	return info, nil
}

// ImportFolderRecursive walks dirPath, the folder chosen in SelectImportFolder,
// up to 3 levels deep, importing every file a recursive registry entry
// recognizes (EZ Tools CSV, UnifiedLog CSV and JSONL). label is applied to
// every import record created in the walk; it may be empty. An empty dirPath
// cancels the import. If no database is open, prompts for a new SQLite file.
func (a *App) ImportFolderRecursive(dirPath, label string) (*importer.ImportSummary, error) {
	if dirPath == "" {
		return nil, nil // user cancelled
	}

	importStart := time.Now()
	a.logInfo("Recursive folder import started: " + dirPath)

	var store database.Store
	importIntoExisting := a.store != nil && (a.driver == "postgres" || a.driver == "sqlite")

	if !importIntoExisting {
		dbPath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title:           "Save Database As",
			DefaultFilename: filepath.Base(dirPath) + ".db",
			Filters: []runtime.FileFilter{
				{DisplayName: "SQLite Database (*.db)", Pattern: "*.db"},
			},
		})
		if err != nil {
			return nil, err
		}
		if dbPath == "" {
			return nil, nil
		}

		if a.store != nil {
			a.store.Close()
			a.store = nil
		}

		store, err = database.CreateStore("sqlite", dbPath, nil)
		if err != nil {
			return nil, fmt.Errorf("creating database: %w", err)
		}
	} else {
		store = a.store
	}

	closeOnError := func() {
		if !importIntoExisting {
			store.Close()
		}
	}

	a.emit("import:progress", map[string]interface{}{
		"phase": "reading", "message": "Scanning folder tree...", "count": 0, "total": 0,
	})

	progressCallback := func(relPath string, count int) {
		a.emit("import:progress", map[string]interface{}{
			"phase":   "reading",
			"message": fmt.Sprintf("Imported %s (%d events)", relPath, count),
			"count":   count,
			"total":   0,
		})
	}

	summary, err := importer.ImportFolderRecursive(dirPath, store, label, a.logWrite, progressCallback)
	if err != nil {
		closeOnError()
		return nil, fmt.Errorf("recursive folder import: %w", err)
	}

	a.emit("import:progress", map[string]interface{}{
		"phase": "metadata", "message": "Building metadata and indexes...", "count": 0, "total": 0,
	})
	if err := store.UpdateMetadata(); err != nil {
		closeOnError()
		return nil, fmt.Errorf("updating metadata: %w", err)
	}
	a.logInfo("Metadata update complete")

	if !importIntoExisting {
		a.store = store
		a.driver = "sqlite"
	}

	a.emit("import:progress", map[string]interface{}{
		"phase":   "done",
		"message": fmt.Sprintf("Import complete: %d events from %d files", summary.TotalEvents, summary.TotalFilesProcessed),
		"count":   summary.TotalEvents,
		"total":   summary.TotalEvents,
	})
	a.logInfo(fmt.Sprintf("Recursive folder import complete: %d events, %d files in %s",
		summary.TotalEvents, summary.TotalFilesProcessed, time.Since(importStart).Round(time.Millisecond)))

	return summary, nil
}

// GetCurrentDBInfo returns database info for the currently open database.
// Returns nil without error if no database is open.
func (a *App) GetCurrentDBInfo() (*DBInfo, error) {
	if a.store == nil {
		return nil, nil
	}
	return a.getDBInfo()
}

// -- Query Operations --

// basePredicate builds the tab base query predicate for req, or nil when the
// request has no base. The grid and the simple-mode export both use it, so a
// tab shows the same rows whichever one produces them.
func basePredicate(req QueryRequest) (*query.Predicate, error) {
	if req.BaseField == "" {
		return nil, nil
	}
	if req.BaseField == importIDField {
		return importIDPredicate(baseOperator(req.BaseOp), req.BaseValue)
	}
	var op query.Operator
	switch req.BaseOp {
	case "=":
		op = query.Equal
	case "LIKE":
		op = query.Like
	default:
		op = query.Equal
	}
	return query.Simple(req.BaseField, op, req.BaseValue), nil
}

// keywordSearchFields are the columns simple-mode keyword search matches with
// LIKE, ORed together. Names use the model.Fields spelling (URL, not url):
// query.Simple drops any other name, which silently removes the column.
var keywordSearchFields = []string{
	"desc", "filename", "source", "sourcetype", "type",
	"user", "host", "extra", "tag", "URL", "source_name",
	"computer_name", "format", "notes",
}

// buildSimpleQuery builds the simple-mode query for req, shared by the grid,
// the count, and the simple export:
//
//	<base> AND (<filters joined by req.Logic>) AND <keyword> AND <bookmark-only> AND <date range>
//
// Keyword search, bookmark-only, and the date range are constraints, never
// members of the filter group, so OR logic cannot widen them. The caller sets
// the order and page.
func buildSimpleQuery(req QueryRequest, d query.QueryDialect, pageSize int) (*query.Query, error) {
	q := query.New(pageSize)
	q.SetDialect(d)
	if req.Logic == "OR" {
		q.SetLogic(query.OR)
	}

	for _, f := range req.Filters {
		if f.Field == importIDField {
			p, err := importIDPredicate(f.Operator, f.Value)
			if err != nil {
				return nil, err
			}
			q.AddPredicate(p)
			continue
		}
		var op query.Operator
		switch f.Operator {
		case "=":
			op = query.Equal
		case "!=":
			op = query.NotEqual
		case "LIKE":
			op = query.Like
		case "NOT LIKE":
			op = query.NotLike
		case ">=":
			op = query.GreaterOrEqual
		case "<=":
			op = query.LessOrEqual
		default:
			continue
		}
		// Normalize partial dates for datetime fields
		val := f.Value
		if f.Field == "datetime" {
			val = normalizeDate(val, op == query.LessOrEqual)
		}
		q.AddPredicate(query.Simple(f.Field, op, val))
	}

	if req.SearchText != "" {
		var searchPreds []*query.Predicate
		for _, field := range keywordSearchFields {
			searchPreds = append(searchPreds, query.Simple(field, query.Like, req.SearchText))
		}
		q.AddConstraint(query.Combine(searchPreds, query.OR))
	}
	if req.BookmarkOnly {
		q.AddConstraint(query.Simple("bookmark", query.Equal, "1"))
	}
	if req.DateFrom != "" {
		q.AddConstraint(query.Simple("datetime", query.GreaterOrEqual, normalizeDate(req.DateFrom, false)))
	}
	if req.DateTo != "" {
		q.AddConstraint(query.Simple("datetime", query.LessOrEqual, normalizeDate(req.DateTo, true)))
	}

	// Tab base query: ANDed with the whole filter set, outside its AND/OR logic.
	base, err := basePredicate(req)
	if err != nil {
		return nil, err
	}
	q.SetBase(base)
	return q, nil
}

// countCombined returns the evidence count plus the examiner notes count for
// one WHERE. Counting the two halves separately keeps the evidence count on a
// covering index where one applies; a count over the UNION would lose it.
func (a *App) countCombined(evidenceSQL string, evidenceArgs []interface{}, notesSQL string, notesArgs []interface{}) (int64, error) {
	return a.countCombinedContext(context.Background(), evidenceSQL, evidenceArgs, notesSQL, notesArgs)
}

// countCombinedContext is countCombined under ctx.
func (a *App) countCombinedContext(ctx context.Context, evidenceSQL string, evidenceArgs []interface{}, notesSQL string, notesArgs []interface{}) (int64, error) {
	evidence, err := a.store.ExecuteCountQueryContext(ctx, evidenceSQL, evidenceArgs)
	if err != nil {
		return 0, fmt.Errorf("counting evidence: %w", err)
	}
	notes, err := a.store.ExecuteCountQueryContext(ctx, notesSQL, notesArgs)
	if err != nil {
		return 0, fmt.Errorf("counting examiner notes: %w", err)
	}
	return evidence + notes, nil
}

// countUnfiltered is countCombined for a query with no WHERE: the evidence
// count comes from the cache (evidenceCount) instead of counting
// log2timeline, and the notes count stays live.
func (a *App) countUnfiltered(notesSQL string, notesArgs []interface{}) (int64, error) {
	return a.countUnfilteredContext(context.Background(), notesSQL, notesArgs)
}

// countUnfilteredContext is countUnfiltered under ctx. The cached evidence
// read is one row and runs without it.
func (a *App) countUnfilteredContext(ctx context.Context, notesSQL string, notesArgs []interface{}) (int64, error) {
	evidence, err := a.evidenceCount()
	if err != nil {
		return 0, fmt.Errorf("counting evidence: %w", err)
	}
	notes, err := a.store.ExecuteCountQueryContext(ctx, notesSQL, notesArgs)
	if err != nil {
		return 0, fmt.Errorf("counting examiner notes: %w", err)
	}
	return evidence + notes, nil
}

// QueryEventsPage returns a page of events matching the given filters.
type QueryRequest struct {
	Filters    []FilterItem `json:"filters"`
	Logic      string       `json:"logic"`
	OrderBy    string       `json:"orderBy"`
	Page       int          `json:"page"`
	PageSize   int          `json:"pageSize"`
	SearchText string       `json:"searchText"`
	// SearchMode is "simple" (default keyword LIKE) or "advanced" (raw SQL WHERE fragment).
	SearchMode   string `json:"searchMode"`
	BookmarkOnly bool   `json:"bookmarkOnly"`
	// BaseField/BaseOp/BaseValue: optional tab base query ANDed with all filters.
	BaseField string `json:"baseField"`
	BaseOp    string `json:"baseOp"`
	BaseValue string `json:"baseValue"`
	// DateFrom/DateTo: optional simple-mode date range, normalized with
	// normalizeDate (DateTo to the end of its period) and ANDed outside the
	// filter group. Datetime rows in Filters stay ordinary filters.
	DateFrom string `json:"dateFrom"`
	DateTo   string `json:"dateTo"`
}

type FilterItem struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
}

type QueryResponse struct {
	Events     []*model.Event `json:"events"`
	TotalCount int64          `json:"totalCount"`
	Page       int            `json:"page"`
	PageSize   int            `json:"pageSize"`
}

// QueryEvents returns one grid page and the total. It takes the grid request
// slot: a newer QueryEvents or AdvancedSearch cancels it, and it then returns
// errSuperseded.
func (a *App) QueryEvents(req QueryRequest) (*QueryResponse, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	ctx, done := a.gridReq.begin()
	defer done()

	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 1000
	}

	q, err := buildSimpleQuery(req, a.queryDialect(), pageSize)
	if err != nil {
		return nil, err
	}
	if req.OrderBy != "" {
		q.OrderBy(req.OrderBy)
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	q.SetPage(page)

	sqlStr, args := q.BuildCombined()
	countSQL, countArgs := q.BuildCount()
	notesCountSQL, notesCountArgs := q.BuildNotesCount()

	// A failed count leaves the total at 0 rather than failing the page, as before.
	// With no WHERE at all, the evidence half comes from the cached event count.
	var totalCount int64
	if where, _ := q.BuildWhere(); where == "" {
		totalCount, err = a.countUnfilteredContext(ctx, notesCountSQL, notesCountArgs)
	} else {
		totalCount, err = a.countCombinedContext(ctx, countSQL, countArgs, notesCountSQL, notesCountArgs)
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, errSuperseded
		}
		a.logError("Query count error: " + err.Error())
		totalCount = 0
	}

	events, err := a.store.ExecuteQueryContext(ctx, sqlStr, args)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errSuperseded
		}
		a.logError("Query error: " + err.Error())
		return nil, fmt.Errorf("querying events: %w", err)
	}

	return &QueryResponse{
		Events:     events,
		TotalCount: totalCount,
		Page:       page,
		PageSize:   pageSize,
	}, nil
}

// Time limits for statements that carry an advanced search clause. A grid
// page or a histogram that has not answered in five minutes is not going to
// be read; an export of a large result takes longer, so its limit is an hour.
// They are variables so tests can shorten them.
var (
	advancedSearchTimeout = 5 * time.Minute
	advancedExportTimeout = time.Hour
)

// AdvancedSearch executes a raw WHERE clause query with pagination.
// Returns the same result format as QueryEvents, and shares its grid request
// slot.
func (a *App) AdvancedSearch(whereClause string, page, pageSize int) (*QueryResponse, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	ctx, done := a.gridReq.begin()
	defer done()
	if pageSize <= 0 {
		pageSize = 1000
	}
	if page < 1 {
		page = 1
	}

	rq, err := a.buildAdvancedQuery(whereClause, pageSize, page)
	if err != nil {
		return nil, err
	}
	sqlStr, args := rq.BuildCombined()
	countSQL, countArgs := rq.BuildCount()
	notesCountSQL, notesCountArgs := rq.BuildNotesCount()

	// The clause is SQL the user typed, so every statement that carries it
	// runs on the store's read-only path.
	var totalCount int64
	var events []*model.Event
	stage := "count query"
	err = a.store.ReadOnly(ctx, advancedSearchTimeout, func(r database.Reader) error {
		evidence, err := r.Count(countSQL, countArgs)
		if err != nil {
			return fmt.Errorf("counting evidence: %w", err)
		}
		notes, err := r.Count(notesCountSQL, notesCountArgs)
		if err != nil {
			return fmt.Errorf("counting examiner notes: %w", err)
		}
		totalCount = evidence + notes
		stage = "query"
		events, err = r.Query(sqlStr, args)
		return err
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, errSuperseded
		}
		a.logError("Advanced search " + stage + " error: " + err.Error())
		return nil, fmt.Errorf("%s error: %w", stage, err)
	}

	return &QueryResponse{
		Events:     events,
		TotalCount: totalCount,
		Page:       page,
		PageSize:   pageSize,
	}, nil
}

// buildAdvancedQuery validates a raw advanced-search WHERE clause and builds
// the query that runs it. AdvancedSearch and ExportCSV share this so the
// exported rows always match the grid. Callers use BuildCombined, so the
// clause applies to evidence and projected examiner notes alike.
func (a *App) buildAdvancedQuery(whereClause string, pageSize, page int) (*query.RawQuery, error) {
	if err := query.ValidateRawWhere(whereClause); err != nil {
		return nil, err
	}

	// On PostgreSQL, auto-quote reserved word column names so users don't have to
	if a.driver == "postgres" {
		whereClause = quotePostgresReservedWords(whereClause)
	}

	rq := query.NewRaw(pageSize, whereClause)
	rq.SetDialect(a.queryDialect())
	rq.SetPage(page)
	rq.OrderBy("datetime")
	return rq, nil
}

// advancedClauseWithBase prepends a tab's base query to a raw advanced-search
// clause. It mirrors the prefix the frontend builds before calling
// AdvancedSearch, so ExportCSV, which receives the base query as separate
// fields, produces the same clause the grid ran. The field and operator are
// interpolated into SQL, so both are checked against fixed allowlists; the
// value is a quoted literal with embedded quotes doubled.
func advancedClauseWithBase(clause, baseField, baseOp, baseValue string) (string, error) {
	if baseField == "" {
		return clause, nil
	}
	if !isValidModelField(baseField) {
		return "", fmt.Errorf("invalid base field: %s", baseField)
	}
	if baseField == importIDField {
		n, err := importIDValue(baseOperator(baseOp), baseValue)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s = %d AND (%s)", importIDField, n, clause), nil
	}
	if baseOp != "=" && baseOp != "LIKE" {
		return "", fmt.Errorf("invalid base operator: %s", baseOp)
	}
	safeVal := strings.ReplaceAll(baseValue, "'", "''")
	return fmt.Sprintf("%s %s '%s' AND (%s)", baseField, baseOp, safeVal, clause), nil
}

// quotePostgresReservedWords replaces standalone occurrences of desc, user, and
// offset with their double-quoted versions ("desc", "user", "offset") so that
// PostgreSQL accepts them as column names. Only text outside single-quoted string
// literals is processed; quoted values are left untouched.
func quotePostgresReservedWords(where string) string {
	// Split on single quotes. Even-indexed segments (0, 2, 4, ...) are outside
	// string literals; odd-indexed segments are inside.
	parts := strings.Split(where, "'")
	re := regexp.MustCompile(`(?i)\b(desc|user|offset)\b`)
	for i := 0; i < len(parts); i += 2 {
		parts[i] = re.ReplaceAllStringFunc(parts[i], func(match string) string {
			return `"` + strings.ToLower(match) + `"`
		})
	}
	return strings.Join(parts, "'")
}

// splitIDs separates a slice of IDs into positive (regular event) and
// negative (examiner note) groups. Negative IDs are negated back to positive
// for use with the examiner_notes table.
func splitIDs(ids []int64) (regular, examiner []int64) {
	for _, id := range ids {
		if id > 0 {
			regular = append(regular, id)
		} else if id < 0 {
			examiner = append(examiner, -id)
		}
	}
	return
}

// BulkUpdateColor applies a color to multiple events. Positive IDs update
// log2timeline; negative IDs update examiner_notes. It returns each updated
// row's grid ID (negative for notes), tag, and color, so the frontend can
// patch the rows without reloading the page.
func (a *App) BulkUpdateColor(ids []int64, color string) ([]database.BulkEditRow, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	regular, examiner := splitIDs(ids)
	var updated []database.BulkEditRow
	if len(regular) > 0 {
		rows, err := a.store.BulkUpdateColor(regular, color)
		if err != nil {
			return nil, fmt.Errorf("bulk update color: %w", err)
		}
		updated = append(updated, rows...)
	}
	if len(examiner) > 0 {
		rows, err := a.store.BulkUpdateExaminerNoteColor(examiner, color)
		if err != nil {
			return nil, fmt.Errorf("bulk update examiner note color: %w", err)
		}
		for _, r := range rows {
			r.ID = -r.ID
			updated = append(updated, r)
		}
	}
	a.logInfo(fmt.Sprintf("Bulk color update: %d events, %d examiner notes, color=%s", len(regular), len(examiner), color))
	return updated, nil
}

// BulkAddTag appends a tag to multiple events. Only positive IDs (regular events)
// are updated; examiner note tags are immutable. It returns each updated
// row's ID, tag, and color; notes are never among them.
func (a *App) BulkAddTag(ids []int64, tag string) ([]database.BulkEditRow, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	regular, _ := splitIDs(ids)
	var updated []database.BulkEditRow
	if len(regular) > 0 {
		rows, err := a.store.BulkAddTag(regular, tag)
		if err != nil {
			return nil, fmt.Errorf("bulk add tag: %w", err)
		}
		updated = rows
	}
	a.logInfo(fmt.Sprintf("Bulk tag add: %d events, tag=%s", len(regular), tag))
	return updated, nil
}

// BulkSetBookmark sets the bookmark value on multiple events. Positive IDs update
// log2timeline; negative IDs update examiner_notes.
func (a *App) BulkSetBookmark(ids []int64, value int64) error {
	if a.store == nil {
		return fmt.Errorf("no database open")
	}
	regular, examiner := splitIDs(ids)
	if len(regular) > 0 {
		if err := a.store.BulkSetBookmark(regular, value); err != nil {
			return fmt.Errorf("bulk set bookmark: %w", err)
		}
	}
	if len(examiner) > 0 {
		if err := a.store.BulkSetExaminerNoteBookmark(examiner, value); err != nil {
			return fmt.Errorf("bulk set examiner note bookmark: %w", err)
		}
	}
	a.logInfo(fmt.Sprintf("Bulk bookmark: %d events, %d examiner notes, value=%d", len(regular), len(examiner), value))
	return nil
}

// ExportCSV exports the current filtered results to a CSV file.
func (a *App) ExportCSV(req QueryRequest) (string, error) {
	if a.store == nil {
		return "", fmt.Errorf("no database open")
	}

	// Reject an invalid advanced clause before asking where to save.
	if isAdvancedSearch(req) {
		if err := query.ValidateRawWhere(req.SearchText); err != nil {
			return "", err
		}
	}

	// Ask where to save
	savePath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Export to CSV",
		DefaultFilename: "export.csv",
		Filters: []runtime.FileFilter{
			{DisplayName: "CSV Files (*.csv)", Pattern: "*.csv"},
		},
	})
	if err != nil {
		return "", err
	}
	if savePath == "" {
		return "", nil // user cancelled
	}

	return a.exportCSVTo(savePath, req, func(msg string) {
		runtime.EventsEmit(a.ctx, "export:status", msg)
	})
}

// exportPageSize is the LIMIT used for exports, large enough to be unlimited.
const exportPageSize = 999999999

// isAdvancedSearch reports whether req carries a raw advanced-search clause.
// An advanced-mode request with empty search text runs the simple path, the
// same way the grid falls back to QueryEvents when there is no clause.
func isAdvancedSearch(req QueryRequest) bool {
	return req.SearchMode == "advanced" && req.SearchText != ""
}

// exportCSVTo runs the export query for req and writes the matching events to
// savePath. status receives progress messages. In advanced mode the query is
// built exactly as AdvancedSearch builds it, so the file matches the grid;
// filter panel filters and the bookmark toggle are ignored there, as they
// are by AdvancedSearch.
func (a *App) exportCSVTo(savePath string, req QueryRequest, status func(string)) (string, error) {
	var sqlStr string
	var args []interface{}

	if isAdvancedSearch(req) {
		if err := query.ValidateRawWhere(req.SearchText); err != nil {
			return "", err
		}
		clause, err := advancedClauseWithBase(req.SearchText, req.BaseField, req.BaseOp, req.BaseValue)
		if err != nil {
			return "", fmt.Errorf("building advanced export clause: %w", err)
		}
		rq, err := a.buildAdvancedQuery(clause, exportPageSize, 1)
		if err != nil {
			return "", err
		}
		sqlStr, args = rq.BuildCombined()
	} else {
		var err error
		sqlStr, args, err = a.buildSimpleExportQuery(req)
		if err != nil {
			return "", err
		}
	}

	status("Querying events...")

	var events []*model.Event
	var err error
	if isAdvancedSearch(req) {
		// SQL the user typed runs on the read-only path, as in AdvancedSearch.
		err = a.store.ReadOnly(context.Background(), advancedExportTimeout, func(r database.Reader) error {
			var err error
			events, err = r.Query(sqlStr, args)
			return err
		})
	} else {
		events, err = a.store.ExecuteQuery(sqlStr, args)
	}
	if err != nil {
		return "", fmt.Errorf("querying events: %w", err)
	}

	status(fmt.Sprintf("Writing %d events to CSV...", len(events)))

	// Resolve import filenames once so each row can name its source file.
	importFiles, err := a.importFileNames()
	if err != nil {
		return "", err
	}
	opts := exportOptions{FormulaSafe: a.GetFormulaSafeExport()}
	prefixed, err := writeExportCSV(savePath, events, importFiles, opts)
	if err != nil {
		return "", fmt.Errorf("writing CSV: %w", err)
	}

	status("Done")

	// The prefix changes exported text, so say how many cells it touched.
	safeNote := ""
	switch {
	case opts.FormulaSafe && prefixed > 0:
		safeNote = fmt.Sprintf(" Formula-safe export put a ' in front of %d cells that a spreadsheet would run as a formula.", prefixed)
	case !opts.FormulaSafe:
		safeNote = " Formula-safe export is off, so cells are written exactly as stored."
	}
	a.logInfo(fmt.Sprintf("Export CSV: %d events to %s (formula-safe %t, %d cells prefixed)", len(events), savePath, opts.FormulaSafe, prefixed))
	return fmt.Sprintf("Exported %d events to %s.%s", len(events), savePath, safeNote), nil
}

// buildSimpleExportQuery builds the simple-mode export query: the grid's
// query (buildSimpleQuery) with no pagination, ordered by datetime unless the
// request names an order.
func (a *App) buildSimpleExportQuery(req QueryRequest) (string, []interface{}, error) {
	q, err := buildSimpleQuery(req, a.queryDialect(), exportPageSize)
	if err != nil {
		return "", nil, err
	}
	orderBy := req.OrderBy
	if orderBy == "" {
		orderBy = "datetime"
	}
	q.OrderBy(orderBy)
	q.SetPage(1)
	sqlStr, args := q.BuildCombined()
	return sqlStr, args, nil
}

// -- Metadata Operations --

// GetDistinctValues returns distinct values for a given field (for filter dropdowns).
func (a *App) GetDistinctValues(field string) (map[string]int64, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	if field == importIDField {
		return a.store.GetDistinctValuesFiltered(field, importIDNotNull, nil)
	}
	return a.store.GetDistinctValues(field)
}

// buildBaseWhere constructs the WHERE clause and argument for a single base query predicate.
// Mirrors query.Simple: LIKE and NOT LIKE operators wrap the value with % wildcards so that
// GetFilteredDistinctValues and GetFilteredMinMaxDate match exactly what QueryEvents produces.
func buildBaseWhere(d query.QueryDialect, baseField, baseOp, baseValue string) (whereClause string, arg interface{}, err error) {
	col := d.QuoteColumn(baseField)
	ph := d.Placeholder(1)
	if baseField == importIDField {
		n, err := importIDValue(baseOp, baseValue)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("%s = %s", col, ph), n, nil
	}
	switch baseOp {
	case "LIKE", "NOT LIKE":
		return fmt.Sprintf("%s %s %s", col, baseOp, ph), "%" + baseValue + "%", nil
	default:
		return fmt.Sprintf("%s %s %s", col, baseOp, ph), baseValue, nil
	}
}

// isValidModelField reports whether name is a known log2timeline column.
func isValidModelField(name string) bool {
	for _, f := range model.Fields {
		if f == name {
			return true
		}
	}
	return false
}

// GetFilteredDistinctValues returns distinct values for a field scoped to a base query (tab filter).
// Used to populate filter dropdowns with only values relevant to the active tab's base query.
func (a *App) GetFilteredDistinctValues(field, baseField, baseOp, baseValue string) (map[string]int64, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	if !isValidModelField(field) {
		return nil, fmt.Errorf("invalid field: %s", field)
	}
	if !isValidModelField(baseField) {
		return nil, fmt.Errorf("invalid base field: %s", baseField)
	}
	switch baseOp {
	case "=", "!=", "LIKE", "NOT LIKE":
	default:
		return nil, fmt.Errorf("invalid operator: %s", baseOp)
	}
	d := a.queryDialect()
	whereClause, arg, err := buildBaseWhere(d, baseField, baseOp, baseValue)
	if err != nil {
		return nil, err
	}
	if field == importIDField {
		whereClause += " AND " + importIDNotNull
	}
	return a.store.GetDistinctValuesFiltered(field, whereClause, []interface{}{arg})
}

// GetFilteredMinMaxDate returns the date range of events scoped to a base query (tab filter).
func (a *App) GetFilteredMinMaxDate(baseField, baseOp, baseValue string) ([]string, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	if !isValidModelField(baseField) {
		return nil, fmt.Errorf("invalid base field: %s", baseField)
	}
	switch baseOp {
	case "=", "!=", "LIKE", "NOT LIKE":
	default:
		return nil, fmt.Errorf("invalid operator: %s", baseOp)
	}
	d := a.queryDialect()
	whereClause, arg, err := buildBaseWhere(d, baseField, baseOp, baseValue)
	if err != nil {
		return nil, err
	}
	min, max, err := a.store.GetMinMaxDateFiltered(whereClause, []interface{}{arg})
	if err != nil {
		return nil, err
	}
	return []string{min, max}, nil
}

// GetMinMaxDate returns the date range of events in the database.
func (a *App) GetMinMaxDate() ([]string, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	min, max, err := a.store.GetMinMaxDate()
	if err != nil {
		return nil, err
	}
	return []string{min, max}, nil
}

// TimelineBucket represents a single histogram bucket. Count is evidence only,
// which is what TimelineChart renders; NotesCount is examiner notes only.
type TimelineBucket struct {
	Timestamp  string `json:"timestamp"`
	Count      int64  `json:"count"`
	NotesCount int64  `json:"notesCount"`
}

// histogramJunkDateGuard excludes zeroed, pre-epoch, and far-future datetimes
// from the histogram. It is ANDed with the request's WHERE on both halves.
const histogramJunkDateGuard = "datetime > '1970-01-01' AND datetime < '2100-01-01'"

// GetTimelineHistogram returns evidence and examiner note counts bucketed by
// time interval. The WHERE is the grid's: buildSimpleQuery in simple mode
// (base, filter group, then keyword, bookmark-only, and the date range as
// constraints), and the base-prefixed raw clause in advanced mode, as the
// advanced export builds it. A simple-mode date range is passed as the
// histogram window; otherwise the store takes it from the matching rows.
func (a *App) GetTimelineHistogram(req QueryRequest) ([]TimelineBucket, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	// A newer histogram request cancels this one (errSuperseded).
	ctx, done := a.histReq.begin()
	defer done()

	var where string
	var whereArgs []interface{}
	var window *database.HistogramWindow
	if isAdvancedSearch(req) {
		// Filter panel filters, the date range, and bookmark-only are not
		// applied in advanced mode, matching AdvancedSearch and the export.
		if err := query.ValidateRawWhere(req.SearchText); err != nil {
			return nil, err
		}
		clause, err := advancedClauseWithBase(req.SearchText, req.BaseField, req.BaseOp, req.BaseValue)
		if err != nil {
			return nil, fmt.Errorf("building advanced histogram clause: %w", err)
		}
		if a.driver == "postgres" {
			clause = quotePostgresReservedWords(clause)
		}
		where = "(" + clause + ")"
	} else {
		q, err := buildSimpleQuery(req, a.queryDialect(), 0)
		if err != nil {
			return nil, err
		}
		where, whereArgs = q.BuildWhere()
		// An explicit date range is the histogram window, normalized as the
		// WHERE normalizes it, so notes anywhere in the range show.
		if req.DateFrom != "" && req.DateTo != "" {
			window = &database.HistogramWindow{From: normalizeDate(req.DateFrom, false), To: normalizeDate(req.DateTo, true)}
		}
	}

	whereClause := "WHERE " + histogramJunkDateGuard
	if where != "" {
		whereClause += " AND " + where
	}

	// The store runs the same WHERE over evidence and over the projected notes.
	// An advanced clause is SQL the user typed and runs on the read-only path.
	var dbBuckets []database.TimelineBucket
	var err error
	if isAdvancedSearch(req) {
		err = a.store.ReadOnly(ctx, advancedSearchTimeout, func(r database.Reader) error {
			var err error
			dbBuckets, err = r.Histogram(whereClause, whereArgs, window)
			return err
		})
	} else {
		dbBuckets, err = a.store.GetTimelineHistogramContext(ctx, whereClause, whereArgs, window)
	}
	if err != nil {
		return nil, supersededOr(ctx, err)
	}

	// Convert from database.TimelineBucket to main.TimelineBucket
	buckets := make([]TimelineBucket, len(dbBuckets))
	for i, b := range dbBuckets {
		buckets[i] = TimelineBucket(b)
	}
	return buckets, nil
}

// GetTags returns all distinct tags.
func (a *App) GetTags() ([]string, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	return a.store.GetDistinctTags()
}

// GetImports returns every import record in the open database, ordered by ID.
func (a *App) GetImports() ([]model.ImportRecord, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	return a.store.GetImports()
}

// GetImport returns one import record, or nil if the ID does not exist.
func (a *App) GetImport(id int64) (*model.ImportRecord, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	return a.store.GetImport(id)
}

// importFileNames maps each import record ID to its filename for CSV export.
func (a *App) importFileNames() (map[int64]string, error) {
	records, err := a.store.GetImports()
	if err != nil {
		return nil, fmt.Errorf("reading import records: %w", err)
	}
	names := make(map[int64]string, len(records))
	for _, rec := range records {
		names[rec.ID] = rec.Filename
	}
	return names, nil
}

// -- Event Operations --

// UpdateEventFields updates specific fields on an event.
// Rejects negative IDs since examiner notes use a different update path.
func (a *App) UpdateEventFields(rowid int64, fields map[string]interface{}) error {
	if a.store == nil {
		return fmt.Errorf("no database open")
	}
	if rowid < 0 {
		return fmt.Errorf("cannot update examiner note fields via UpdateEventFields; use dedicated methods")
	}
	return a.store.UpdateEvent(rowid, fields)
}

// ToggleBookmark toggles the bookmark flag on an event or examiner note.
// Negative IDs are routed to the examiner notes table.
func (a *App) ToggleBookmark(rowid int64) (int64, error) {
	if a.store == nil {
		return 0, fmt.Errorf("no database open")
	}
	if rowid < 0 {
		return a.store.ToggleExaminerNoteBookmark(-rowid)
	}
	return a.store.ToggleBookmark(rowid)
}

// AddExaminerNote creates a new examiner note and returns the negated ID. The
// datetime must parse under parseNoteDatetime and is stored in its canonical
// form on both backends.
func (a *App) AddExaminerNote(datetime, description string) (int64, error) {
	if a.store == nil {
		return 0, fmt.Errorf("no database open")
	}
	canonical, err := parseNoteDatetime(datetime)
	if err != nil {
		return 0, err
	}
	id, err := a.store.InsertExaminerNote(canonical, description, "", "")
	if err != nil {
		return 0, err
	}
	a.logInfo(fmt.Sprintf("Examiner note added (ID %d)", id))
	return id, nil
}

// DeleteExaminerNote deletes an examiner note. The frontend passes the negated ID;
// this method converts it to the positive internal ID.
func (a *App) DeleteExaminerNote(negatedID int64) error {
	if a.store == nil {
		return fmt.Errorf("no database open")
	}
	if negatedID >= 0 {
		return fmt.Errorf("expected a negative examiner note ID, got %d", negatedID)
	}
	err := a.store.DeleteExaminerNote(-negatedID)
	if err != nil {
		return err
	}
	a.logInfo(fmt.Sprintf("Examiner note deleted (ID %d)", negatedID))
	return nil
}

// UpdateExaminerNoteColor updates the color of an examiner note.
// The frontend passes the negated ID.
func (a *App) UpdateExaminerNoteColor(negatedID int64, color string) error {
	if a.store == nil {
		return fmt.Errorf("no database open")
	}
	if negatedID >= 0 {
		return fmt.Errorf("expected a negative examiner note ID, got %d", negatedID)
	}
	return a.store.UpdateExaminerNoteColor(-negatedID, color)
}

// ToggleExaminerNoteBookmark toggles the bookmark on an examiner note.
// The frontend passes the negated ID.
func (a *App) ToggleExaminerNoteBookmark(negatedID int64) (int64, error) {
	if a.store == nil {
		return 0, fmt.Errorf("no database open")
	}
	if negatedID >= 0 {
		return 0, fmt.Errorf("expected a negative examiner note ID, got %d", negatedID)
	}
	return a.store.ToggleExaminerNoteBookmark(-negatedID)
}

// -- Saved Queries --

// GetSavedQueries returns all saved queries.
func (a *App) GetSavedQueries() ([]database.SavedQuery, error) {
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}
	return a.store.GetSavedQueries()
}

// SaveQuery stores a named query.
func (a *App) SaveQuery(name, queryStr string) error {
	if a.store == nil {
		return fmt.Errorf("no database open")
	}
	return a.store.SaveQuery(name, queryStr)
}

// DeleteSavedQuery removes a saved query.
func (a *App) DeleteSavedQuery(name string) error {
	if a.store == nil {
		return fmt.Errorf("no database open")
	}
	return a.store.DeleteQuery(name)
}

// -- PostgreSQL Connection --

// ConnectPostgres connects to an existing 4n6time PostgreSQL database.
func (a *App) ConnectPostgres(host, port, dbName, user, password, sslMode string) (*DBInfo, error) {
	connStr, err := postgresConnString(host, port, dbName, user, password, sslMode)
	if err != nil {
		return nil, err
	}

	// Open the new store first; the current database stays open if this fails.
	// CancelPostgresConnect cancels the attempt through ctx.
	ctx, done := a.connectReq.begin()
	defer done()
	a.setOpenFailure(nil)
	store, err := database.OpenStoreContext(ctx, "postgres", connStr)
	if err != nil {
		if ctx.Err() != nil {
			a.logInfo("PostgreSQL connect cancelled: " + database.MaskConnStr(connStr))
			return nil, nil
		}
		wrapped := fmt.Errorf("connecting to PostgreSQL: %w", err)
		a.recordOpenFailure("postgres", openActionConnect, database.MaskConnStr(connStr), wrapped)
		return nil, wrapped
	}
	if ctx.Err() != nil {
		store.Close()
		a.logInfo("PostgreSQL connect cancelled: " + database.MaskConnStr(connStr))
		return nil, nil
	}

	a.switchStore(store, "postgres")
	a.logInfo("Connected to PostgreSQL: " + database.MaskConnStr(connStr))
	return a.getDBInfo()
}

// CancelPostgresConnect cancels a ConnectPostgres or CreatePostgresDatabase
// in progress. The cancelled call returns nil, nil: no store switch, the
// current database (if any) stays open, and no failure is recorded.
func (a *App) CancelPostgresConnect() {
	a.connectReq.cancelCurrent()
}

// CreatePostgresDatabase creates the 4n6time schema on a PostgreSQL database and connects to it.
func (a *App) CreatePostgresDatabase(host, port, dbName, user, password, sslMode string) (*DBInfo, error) {
	connStr, err := postgresConnString(host, port, dbName, user, password, sslMode)
	if err != nil {
		return nil, err
	}

	// Open the new store first; the current database stays open if this fails.
	// CancelPostgresConnect cancels the attempt through ctx; the schema
	// transaction rolls back.
	ctx, done := a.connectReq.begin()
	defer done()
	a.setOpenFailure(nil)
	store, err := database.CreateStoreContext(ctx, "postgres", connStr, nil)
	if err != nil {
		if ctx.Err() != nil {
			a.logInfo("PostgreSQL create cancelled: " + database.MaskConnStr(connStr))
			return nil, nil
		}
		wrapped := fmt.Errorf("creating PostgreSQL schema: %w", err)
		a.recordOpenFailure("postgres", openActionCreate, database.MaskConnStr(connStr), wrapped)
		return nil, wrapped
	}
	if ctx.Err() != nil {
		store.Close()
		a.logInfo("PostgreSQL create cancelled: " + database.MaskConnStr(connStr))
		return nil, nil
	}

	a.switchStore(store, "postgres")
	a.logInfo("Created PostgreSQL schema and connected: " + database.MaskConnStr(connStr))
	return a.getDBInfo()
}

// PushToPostgres copies all events from the currently open SQLite database to a new PostgreSQL database.
// The SQLite database remains open after the push completes.
func (a *App) PushToPostgres(host, port, dbName, user, password, sslMode string) (string, error) {
	if a.store == nil || a.driver != "sqlite" {
		return "", fmt.Errorf("no SQLite database is open")
	}

	connStr, err := postgresConnString(host, port, dbName, user, password, sslMode)
	if err != nil {
		return "", err
	}

	pushStart := time.Now()
	a.logInfo("Push to PostgreSQL started: " + database.MaskConnStr(connStr))

	// Verify SQLite has data before creating the PostgreSQL schema
	sourceCount, err := a.evidenceCount()
	if err != nil {
		return "", fmt.Errorf("counting SQLite events: %w", err)
	}
	if sourceCount == 0 {
		return "", fmt.Errorf("SQLite database has no events to push")
	}

	runtime.EventsEmit(a.ctx, "import:progress", map[string]interface{}{
		"phase": "reading", "message": fmt.Sprintf("SQLite database has %d events, connecting to PostgreSQL...", sourceCount), "count": 0, "total": 0,
	})

	// Create PostgreSQL store with schema
	pgStore, err := database.CreateStore("postgres", connStr, nil)
	if err != nil {
		return "", fmt.Errorf("creating PostgreSQL schema: %w", err)
	}
	defer pgStore.Close()

	// Copy import records first so the event import IDs have rows to point at.
	importIDMap, err := copyImportRecords(a.store, pgStore, a.logWrite)
	if err != nil {
		return "", fmt.Errorf("copying import records to PostgreSQL: %w", err)
	}

	// Read all events from SQLite using the same pattern as ExportCSV
	runtime.EventsEmit(a.ctx, "import:progress", map[string]interface{}{
		"phase": "reading", "message": fmt.Sprintf("Reading %d events from SQLite...", sourceCount), "count": 0, "total": sourceCount,
	})

	sqlStr, args := buildPushReadQuery()

	events, err := a.store.ExecuteQuery(sqlStr, args)
	if err != nil {
		return "", fmt.Errorf("reading events from SQLite: %w", err)
	}

	// Examiner notes must not reach log2timeline. The read above cannot return
	// them; this guard catches any that would, and the notes copy below handles them.
	events, droppedNotes := evidenceOnly(events)
	if droppedNotes > 0 {
		a.logError(fmt.Sprintf("Push: dropped %d examiner note rows from the evidence read; notes are copied to examiner_notes separately", droppedNotes))
	}

	runtime.EventsEmit(a.ctx, "import:progress", map[string]interface{}{
		"phase": "reading", "message": fmt.Sprintf("Read %d events from SQLite", len(events)), "count": len(events), "total": sourceCount,
	})

	if len(events) == 0 {
		return "", fmt.Errorf("query returned 0 events from SQLite (expected %d); the database may be empty or the query failed", sourceCount)
	}

	if cleared := remapImportIDs(events, importIDMap); cleared > 0 {
		a.logError(fmt.Sprintf("Push: %d events referenced missing import records and were pushed without provenance", cleared))
	}

	// Insert into PostgreSQL
	total := len(events)
	runtime.EventsEmit(a.ctx, "import:progress", map[string]interface{}{
		"phase": "inserting", "message": fmt.Sprintf("Inserting %d events into PostgreSQL...", total), "count": 0, "total": total,
	})

	inserted, err := pgStore.InsertEvents(events, func(count int) {
		runtime.EventsEmit(a.ctx, "import:progress", map[string]interface{}{
			"phase": "inserting", "message": fmt.Sprintf("Inserted %d of %d events into PostgreSQL...", count, total), "count": count, "total": total,
		})
	})
	if err != nil {
		return "", fmt.Errorf("inserting events into PostgreSQL (inserted %d of %d before failure): %w", inserted, total, err)
	}

	runtime.EventsEmit(a.ctx, "import:progress", map[string]interface{}{
		"phase": "inserting", "message": fmt.Sprintf("Successfully inserted %d events into PostgreSQL", inserted), "count": inserted, "total": total,
	})

	// Copy examiner notes
	runtime.EventsEmit(a.ctx, "import:progress", map[string]interface{}{
		"phase": "inserting", "message": "Copying examiner notes...", "count": inserted, "total": total,
	})
	examNotes, err := a.store.GetExaminerNotes()
	if err != nil {
		// Not fatal; log and continue
		a.logError("Failed to read examiner notes for push: " + err.Error())
	}
	notesInserted := 0
	for _, note := range examNotes {
		_, err := pgStore.InsertExaminerNote(note.Datetime, note.Desc, note.Tag, note.Color)
		if err != nil {
			a.logError("Failed to push examiner note: " + err.Error())
			continue
		}
		notesInserted++
	}
	if notesInserted > 0 {
		a.logInfo(fmt.Sprintf("Pushed %d examiner notes to PostgreSQL", notesInserted))
	}

	// Update PostgreSQL metadata
	runtime.EventsEmit(a.ctx, "import:progress", map[string]interface{}{
		"phase": "metadata", "message": "Building PostgreSQL metadata and indexes...", "count": 0, "total": 0,
	})
	if err := pgStore.UpdateMetadata(); err != nil {
		return "", fmt.Errorf("updating PostgreSQL metadata: %w", err)
	}
	a.logInfo("Metadata update complete (PostgreSQL)")

	runtime.EventsEmit(a.ctx, "import:progress", map[string]interface{}{
		"phase": "done", "message": fmt.Sprintf("Push complete: %d events transferred to PostgreSQL", inserted), "count": inserted, "total": total,
	})
	a.logInfo(fmt.Sprintf("Push complete: %d events + %d notes in %s", inserted, notesInserted, time.Since(pushStart).Round(time.Millisecond)))

	msg := fmt.Sprintf("Pushed %d events to PostgreSQL", inserted)
	if notesInserted > 0 {
		msg += fmt.Sprintf(" (%d examiner notes)", notesInserted)
	}
	return msg, nil
}

// buildPushReadQuery builds the SQLite read that PushToPostgres copies into
// PostgreSQL log2timeline. It uses Build, which reads log2timeline only, so it
// is evidence-only by construction; it must never use BuildCombined. Notes are
// copied to examiner_notes separately, and copying them here would store each
// one as an editable evidence row.
func buildPushReadQuery() (string, []interface{}) {
	q := query.New(999999999) // effectively unlimited, matches ExportCSV pattern
	q.SetDialect(query.DefaultDialect)
	q.OrderBy("datetime")
	q.SetPage(1)
	return q.Build()
}

// evidenceOnly returns the events that are evidence rows (positive IDs) and
// the number of examiner note rows (negative IDs) it dropped. The input slice
// is not modified. An all-evidence input comes back unchanged.
func evidenceOnly(events []*model.Event) ([]*model.Event, int) {
	dropped := 0
	for _, e := range events {
		if e.ID < 0 {
			dropped++
		}
	}
	if dropped == 0 {
		return events, 0
	}
	out := make([]*model.Event, 0, len(events)-dropped)
	for _, e := range events {
		if e.ID >= 0 {
			out = append(out, e)
		}
	}
	return out, dropped
}

// -- Tab Settings --

type appSettings struct {
	TabLimit        int    `json:"tabLimit"`
	AutoRestoreTabs bool   `json:"autoRestoreTabs"`
	PostgresHost    string `json:"postgresHost"`
	// FormulaSafeExport is a pointer so that a settings file written before
	// the setting existed reads as unset, which means on.
	FormulaSafeExport *bool `json:"formulaSafeExport,omitempty"`
}

func appSettingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "4n6time", "settings.json")
}

// GetTabLimit returns the configured maximum number of tabs (default 5).
func (a *App) GetTabLimit() int {
	path := appSettingsPath()
	if path == "" {
		return 5
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 5
	}
	var s appSettings
	if err := json.Unmarshal(data, &s); err != nil || s.TabLimit <= 0 {
		return 5
	}
	return s.TabLimit
}

// SetTabLimit persists the maximum number of tabs to settings.json.
func (a *App) SetTabLimit(limit int) error {
	if limit < 1 {
		limit = 1
	}
	path := appSettingsPath()
	if path == "" {
		return fmt.Errorf("could not determine config directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	var s appSettings
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	s.TabLimit = limit
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings: %w", err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	return nil
}

// SaveTabSession persists the tab session JSON to the database.
// Passing an empty string clears any previously stored session.
func (a *App) SaveTabSession(sessionJSON string) error {
	if a.store == nil {
		return nil
	}
	return a.store.SaveTabSession(sessionJSON)
}

// LoadTabSession retrieves the stored tab session JSON from the database.
// Returns an empty string if no session has been saved.
func (a *App) LoadTabSession() (string, error) {
	if a.store == nil {
		return "", nil
	}
	return a.store.LoadTabSession()
}

// GetAutoRestoreTabs returns the auto-restore tabs setting (default false).
func (a *App) GetAutoRestoreTabs() bool {
	path := appSettingsPath()
	if path == "" {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var s appSettings
	if err := json.Unmarshal(data, &s); err != nil {
		return false
	}
	return s.AutoRestoreTabs
}

// SetAutoRestoreTabs persists the auto-restore tabs preference to settings.json.
func (a *App) SetAutoRestoreTabs(enabled bool) error {
	path := appSettingsPath()
	if path == "" {
		return fmt.Errorf("could not determine config directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	var s appSettings
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	s.AutoRestoreTabs = enabled
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings: %w", err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	return nil
}

// GetFormulaSafeExport returns whether CSV export makes cells formula-safe
// (see formulaSafeCell). It is on unless the setting was turned off.
func (a *App) GetFormulaSafeExport() bool {
	path := appSettingsPath()
	if path == "" {
		return true
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	var s appSettings
	if err := json.Unmarshal(data, &s); err != nil || s.FormulaSafeExport == nil {
		return true
	}
	return *s.FormulaSafeExport
}

// SetFormulaSafeExport persists the formula-safe export setting to settings.json.
func (a *App) SetFormulaSafeExport(enabled bool) error {
	path := appSettingsPath()
	if path == "" {
		return fmt.Errorf("could not determine config directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	var s appSettings
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	s.FormulaSafeExport = &enabled
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings: %w", err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	return nil
}

// GetPostgresHost returns the saved default PostgreSQL hostname, or "localhost" if unset.
func (a *App) GetPostgresHost() string {
	path := appSettingsPath()
	if path == "" {
		return "localhost"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "localhost"
	}
	var s appSettings
	if err := json.Unmarshal(data, &s); err != nil || s.PostgresHost == "" {
		return "localhost"
	}
	return s.PostgresHost
}

// SetPostgresHost persists the default PostgreSQL hostname to settings.json.
func (a *App) SetPostgresHost(host string) error {
	path := appSettingsPath()
	if path == "" {
		return fmt.Errorf("could not determine config directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	var s appSettings
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	s.PostgresHost = host
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings: %w", err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	return nil
}

// -- Internal Helpers --

// GetVersion returns the application version string.
func (a *App) GetVersion() string {
	return Version
}

// queryDialect returns the appropriate QueryDialect for the current database driver.
func (a *App) queryDialect() query.QueryDialect {
	if a.driver == "postgres" {
		return &database.PostgresDialect{}
	}
	return query.DefaultDialect
}

// normalizeDate expands partial date strings to full timestamps suitable for
// SQL queries on both SQLite and PostgreSQL. When isEnd is false, the date is
// expanded to the start of the period; when true, to the end of the period.
// Full timestamps (containing a space, i.e. "YYYY-MM-DD HH:MM:SS") pass through unchanged.
func normalizeDate(value string, isEnd bool) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return value
	}

	// Already a full timestamp (contains date and time separated by space)
	if strings.Contains(value, " ") {
		return value
	}

	// Year only: "2025"
	if matched, _ := regexp.MatchString(`^\d{4}$`, value); matched {
		if isEnd {
			return value + "-12-31 23:59:59"
		}
		return value + "-01-01 00:00:00"
	}

	// Year-month: "2025-02"
	if matched, _ := regexp.MatchString(`^\d{4}-\d{2}$`, value); matched {
		if isEnd {
			// Parse year and month to find last day
			t, err := time.Parse("2006-01", value)
			if err != nil {
				return value
			}
			// Go to first of next month, subtract one day
			lastDay := t.AddDate(0, 1, -1)
			return lastDay.Format("2006-01-02") + " 23:59:59"
		}
		return value + "-01 00:00:00"
	}

	// Date only: "2025-02-15"
	if matched, _ := regexp.MatchString(`^\d{4}-\d{2}-\d{2}$`, value); matched {
		if isEnd {
			return value + " 23:59:59"
		}
		return value + " 00:00:00"
	}

	// Unrecognized format, return as-is
	return value
}

// DBInfo contains summary info about the loaded database.
type DBInfo struct {
	Path       string `json:"path"`
	Driver     string `json:"driver"`
	EventCount int64  `json:"eventCount"`
	MinDate    string `json:"minDate"`
	MaxDate    string `json:"maxDate"`
	// ImportedEvents and ImportUnparseable describe the single-file import
	// that just ran. ImportCSV sets them; every other caller leaves them zero.
	// They are not omitted when zero, so the frontend always sees a number.
	ImportedEvents    int `json:"importedEvents"`
	ImportUnparseable int `json:"importUnparseable"`
	// ImportWarning is a message about the events that import added, such as
	// times that are not in UTC. Empty when there is nothing to say.
	ImportWarning string `json:"importWarning"`
	// ImportLogEnabled reports whether logging was on when the import ran, so
	// the notice can say whether the log holds the skipped values.
	ImportLogEnabled bool `json:"importLogEnabled"`
	// OffsetNeedsUpgrade is true for a PostgreSQL database whose offset column
	// is still INT (created before v0.18.1). The frontend offers the upgrade.
	OffsetNeedsUpgrade bool `json:"offsetNeedsUpgrade"`
}

func (a *App) loadDatabase(path string) (*DBInfo, error) {
	a.setReadOnlyOpenFailure(nil)
	a.setOpenFailure(nil)

	// Open the new store first; the current database stays open and current
	// if this fails. The frontend saves the current tab session before it
	// calls OpenDatabase.
	store, err := database.OpenStore("sqlite", path)
	if err != nil {
		wrapped := fmt.Errorf("opening database: %w", err)
		if errors.Is(err, database.ErrReadOnlyUpgrade) {
			a.logWarn("Database on read-only storage needs an upgrade and was not opened: " + path + ": " + err.Error())
			a.setReadOnlyOpenFailure(&ReadOnlyOpenFailure{Path: path, File: filepath.Base(path), Error: err.Error()})
		} else {
			a.recordOpenFailure("sqlite", openActionOpen, path, wrapped)
		}
		return nil, wrapped
	}

	a.switchStore(store, "sqlite")
	a.logInfo("Database opened: " + path)
	return a.getDBInfo()
}

// switchStore makes store the open database, closing the previous one. Open,
// connect, and create paths call it only after the new store opened, so a
// failed open never leaves the app with no database.
func (a *App) switchStore(store database.Store, driver string) {
	if a.store != nil && a.store != store {
		a.CloseDatabase()
	}
	a.store = store
	a.driver = driver
}

func (a *App) getDBInfo() (*DBInfo, error) {
	count, err := a.evidenceCount()
	if err != nil {
		return nil, err
	}

	min, max, err := a.store.GetMinMaxDate()
	if err != nil {
		// Not fatal, just means empty db
		min = ""
		max = ""
	}

	// A failed type check is not fatal: the database still works, and the
	// check runs again before the next import.
	needsUpgrade, err := a.store.OffsetNeedsUpgrade()
	if err != nil {
		a.logError("Offset column check failed: " + err.Error())
		needsUpgrade = false
	}

	return &DBInfo{
		Path:               a.store.Path(),
		Driver:             a.driver,
		EventCount:         count,
		MinDate:            min,
		MaxDate:            max,
		OffsetNeedsUpgrade: needsUpgrade,
	}, nil
}

// -- Logging Controls --

// EnableLogging opens a save file dialog for the user to choose a log file location,
// then begins writing timestamped log entries to that file.
func (a *App) EnableLogging() (string, error) {
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Save Log File",
		DefaultFilename: "4n6time.log",
		Filters: []runtime.FileFilter{
			{DisplayName: "Log Files (*.log)", Pattern: "*.log"},
			{DisplayName: "Text Files (*.txt)", Pattern: "*.txt"},
			{DisplayName: "All Files (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil // user cancelled
	}

	a.logMu.Lock()
	if a.logFile != nil {
		a.logFile.Close()
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		a.logMu.Unlock()
		return "", fmt.Errorf("opening log file: %w", err)
	}
	a.logFile = f
	a.logEnabled = true
	a.logPath = path
	a.logMu.Unlock()

	a.saveLoggingConfig()
	a.logInfo("Logging enabled, writing to " + path)
	return path, nil
}

// DisableLogging closes the log file and stops logging.
func (a *App) DisableLogging() error {
	a.logInfo("Logging disabled")

	a.logMu.Lock()
	if a.logFile != nil {
		a.logFile.Close()
		a.logFile = nil
	}
	a.logEnabled = false
	a.logMu.Unlock()

	a.saveLoggingConfig()
	return nil
}

// GetLoggingStatus returns whether logging is enabled and the current log file path.
func (a *App) GetLoggingStatus() LoggingStatus {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	return LoggingStatus{
		Enabled:  a.logEnabled,
		FilePath: a.logPath,
		Persist:  a.logPersist,
	}
}

// SetLoggingPersist controls whether logging settings persist between sessions.
func (a *App) SetLoggingPersist(persist bool) {
	a.logMu.Lock()
	a.logPersist = persist
	a.logMu.Unlock()
	a.saveLoggingConfig()
	if persist {
		a.logInfo("Logging persistence enabled")
	} else {
		a.logInfo("Logging persistence disabled")
	}
}
