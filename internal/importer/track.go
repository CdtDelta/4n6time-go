package importer

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/cdtdelta/4n6time/internal/database"
	"github.com/cdtdelta/4n6time/internal/model"
)

// Logger receives import lifecycle messages. level is "INFO" or "ERROR".
// A nil Logger discards messages.
type Logger func(level, msg string)

func logAt(logf Logger, level, msg string) {
	if logf != nil {
		logf(level, msg)
	}
}

// stampingStore hands every event it inserts to the wrapped store with
// ImportID set to the l2t_imports row of the import that produced it, after
// the gate has checked it. Parsers insert only through the store passed to
// Format.Import, so wrapping that store is enough to attribute and check
// every event.
type stampingStore struct {
	database.Store
	importID int64
	gate     *gate
}

var _ database.Store = (*stampingStore)(nil)

// InsertEvent checks and stamps e and inserts it.
func (s *stampingStore) InsertEvent(e *model.Event) error {
	if e != nil {
		s.gate.check(e)
		e.ImportID = s.importID
	}
	return s.Store.InsertEvent(e)
}

// InsertEvents checks and stamps each event and inserts the batch.
func (s *stampingStore) InsertEvents(events []*model.Event, onProgress func(int)) (int, error) {
	for _, e := range events {
		if e != nil {
			s.gate.check(e)
			e.ImportID = s.importID
		}
	}
	return s.Store.InsertEvents(events, onProgress)
}

// BeginEventInsert is InsertEvents a batch at a time: every batch is checked
// and stamped on its way to the wrapped store's inserter.
func (s *stampingStore) BeginEventInsert(onProgress func(int)) (database.EventInserter, error) {
	ins, err := database.BeginInsert(s.Store, onProgress)
	if err != nil {
		return nil, err
	}
	return &stampingInserter{EventInserter: ins, store: s}, nil
}

var _ database.StreamInserter = (*stampingStore)(nil)

type stampingInserter struct {
	database.EventInserter
	store *stampingStore
}

func (i *stampingInserter) Add(events []*model.Event) error {
	for _, e := range events {
		if e != nil {
			i.store.gate.check(e)
			e.ImportID = i.store.importID
		}
	}
	return i.EventInserter.Add(events)
}

// trackedSpec describes the l2t_imports row for one file.
type trackedSpec struct {
	Filename string
	Label    string
	Format   string
}

// TrackedResult reports the outcome of one tracked import. Errors are kept
// apart so callers can tell a file that never reached the database from one
// that failed mid-import.
type TrackedResult struct {
	// ID is the l2t_imports row. Zero means the row could not be created and
	// the file was not imported.
	ID int64
	// Count is the number of events the import reported inserting.
	Count int
	// Unparseable is the parser's count of non-empty timestamp values it
	// skipped (Progress.Unparseable). It is zero for formats that do not
	// report one, and set only by ImportFile.
	Unparseable int
	// Warning is the parser's message about the imported events
	// (Progress.Warning), or empty.
	Warning string
	// Summary is what the import gate saw: dated, undated, and unparseable
	// counts and the first and last datetime.
	Summary model.ImportSummary
	// ImportErr is the error from the import itself. The row is then marked failed.
	ImportErr error
	// RecordErr is the error from creating or finalizing the row. When ID is
	// zero, the import did not run. When ID is set, the events were already
	// inserted and only the status update failed.
	RecordErr error
}

// runTracked records an l2t_imports row, runs the import with events stamped
// to that row, and finalizes the row as complete or failed. It never returns
// an error directly; the outcome is in the result so recursive import can
// keep going past a single bad file.
func runTracked(store database.Store, spec trackedSpec, p *Progress, logf Logger, run func(database.Store) (int, error)) TrackedResult {
	var res TrackedResult
	rec := model.ImportRecord{
		Filename: spec.Filename,
		Label:    strings.TrimSpace(spec.Label),
		Format:   spec.Format,
	}

	id, err := store.CreateImport(rec)
	if err != nil {
		res.RecordErr = fmt.Errorf("recording import: %w", err)
		logAt(logf, "ERROR", fmt.Sprintf("Could not record import of %s: %v", rec.Filename, err))
		return res
	}
	res.ID = id
	logAt(logf, "INFO", fmt.Sprintf("Import record %d created: file=%s format=%s label=%s",
		id, rec.Filename, rec.Format, rec.Label))

	g := newGate(time.Now())
	count, runErr := run(&stampingStore{Store: store, importID: id, gate: g})
	res.Count = count
	res.Summary = g.finish(p)
	if err := store.SaveImportSummary(id, res.Summary); err != nil {
		// The events are in; only the summary is missing from the record.
		logAt(logf, "ERROR", fmt.Sprintf("Import %d: %v", id, err))
	}
	logAt(logf, "INFO", fmt.Sprintf("Import %d summary: file=%s %s", id, rec.Filename, summaryLine(res.Summary)))
	status := model.ImportStatusComplete
	errText := ""
	if runErr != nil {
		res.ImportErr = runErr
		status = model.ImportStatusFailed
		errText = runErr.Error()
		logAt(logf, "ERROR", fmt.Sprintf("Import %d failed: file=%s format=%s: %s",
			id, rec.Filename, rec.Format, errText))
	}

	if err := store.FinalizeImport(id, count, status, errText); err != nil {
		res.RecordErr = fmt.Errorf("finalizing import %d: %w", id, err)
		logAt(logf, "ERROR", res.RecordErr.Error())
		return res
	}
	logAt(logf, "INFO", fmt.Sprintf("Import record %d finalized: file=%s format=%s events=%d status=%s",
		id, rec.Filename, rec.Format, count, status))
	return res
}

// logUnparseableExamples writes the skipped-value examples for one file as a
// single log line, so the examples stay together. It does nothing when the
// parser reported none.
func logUnparseableExamples(logf Logger, name string, p *Progress) {
	if p == nil || len(p.UnparseableExamples) == 0 {
		return
	}
	logAt(logf, "INFO", fmt.Sprintf("%s: unparseable timestamp examples: %s",
		name, strings.Join(p.UnparseableExamples, "; ")))
}

// ImportFile imports one file through format as a tracked import. The
// filename is the file's base name. formatLabel is the label DetectFile returned
// for the file (the per-tool name for EZ Tools, the entry name otherwise), so
// single-file and recursive import record the same format for the same file.
// label is trimmed; an empty label is stored as an empty string.
//
// The returned error is the first of: the row could not be created (nothing
// imported), the import failed (row marked failed, original error returned
// unchanged), or the row could not be finalized after a successful import.
func ImportFile(path string, format *Format, formatLabel, label string, store database.Store, p *Progress, logf Logger) (TrackedResult, error) {
	res := runTracked(store, trackedSpec{
		Filename: filepath.Base(path),
		Label:    label,
		Format:   formatLabel,
	}, p, logf, func(s database.Store) (int, error) {
		return format.Import(path, s, p)
	})
	res.Unparseable = int(res.Summary.Unparseable)
	if p != nil {
		res.Warning = p.Warning
	}
	if p != nil && p.Warning != "" {
		logAt(logf, "WARN", filepath.Base(path)+": "+p.Warning)
	}
	if res.Unparseable > 0 {
		logAt(logf, "INFO", fmt.Sprintf("%s: %d unparseable timestamp value(s)",
			filepath.Base(path), res.Unparseable))
	}
	logUnparseableExamples(logf, filepath.Base(path), p)
	switch {
	case res.RecordErr != nil && res.ID == 0:
		return res, res.RecordErr
	case res.ImportErr != nil:
		return res, res.ImportErr
	case res.RecordErr != nil:
		return res, res.RecordErr
	}
	return res, nil
}
