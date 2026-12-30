package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/cdtdelta/4n6time/internal/model"
)

// EventInserter takes the events of one import a batch at a time and writes
// them in a single transaction, so an import of any size is all in or all
// out without the whole file being held in memory.
//
// Exactly one of Commit and Rollback ends it. Rollback after either is a
// no-op, so a caller can defer it.
type EventInserter interface {
	// Add writes one batch. It does not keep the slice.
	Add(events []*model.Event) error
	// Commit adds the inserted count to the cached event count and commits.
	// It returns the number of events inserted.
	Commit() (int, error)
	// Rollback discards everything added.
	Rollback()
}

// StreamInserter is a store that can insert events in batches. Both real
// stores implement it.
type StreamInserter interface {
	// BeginEventInsert opens the transaction. onProgress, if non-nil, is
	// called with the running count about every 10,000 events.
	BeginEventInsert(onProgress func(count int)) (EventInserter, error)
}

// BeginInsert returns store's EventInserter. For a store that is not a
// StreamInserter it returns one that gathers the batches and hands them to
// InsertEvents in Commit, which keeps the all-or-nothing behavior at the cost
// of holding the events in memory.
func BeginInsert(store Store, onProgress func(count int)) (EventInserter, error) {
	if s, ok := store.(StreamInserter); ok {
		return s.BeginEventInsert(onProgress)
	}
	return &gatheringInserter{store: store, onProgress: onProgress}, nil
}

// insertAll is InsertEvents on top of an EventInserter.
func insertAll(s StreamInserter, events []*model.Event, onProgress func(count int)) (int, error) {
	ins, err := s.BeginEventInsert(onProgress)
	if err != nil {
		return 0, err
	}
	defer ins.Rollback()
	if err := ins.Add(events); err != nil {
		return 0, err
	}
	return ins.Commit()
}

type gatheringInserter struct {
	store      Store
	onProgress func(int)
	events     []*model.Event
}

func (g *gatheringInserter) Add(events []*model.Event) error {
	g.events = append(g.events, events...)
	return nil
}

func (g *gatheringInserter) Commit() (int, error) {
	events := g.events
	g.events = nil
	if len(events) == 0 {
		return 0, nil
	}
	return g.store.InsertEvents(events, g.onProgress)
}

func (g *gatheringInserter) Rollback() { g.events = nil }

// progressStep is how often an inserter reports its count.
const progressStep = 10000

// --- SQLite ---

type sqliteInserter struct {
	db         *SQLiteStore
	tx         *sql.Tx
	stmt       *sql.Stmt
	existing   int64
	indexes    []sqliteIndexDef
	aside      bool
	count      int
	onProgress func(int)
	done       bool
}

// BeginEventInsert opens the transaction for one import.
func (db *SQLiteStore) BeginEventInsert(onProgress func(count int)) (EventInserter, error) {
	tx, err := db.conn.Begin()
	if err != nil {
		return nil, fmt.Errorf("beginning transaction: %w", err)
	}
	existing, err := sqliteExistingEvents(tx, db.dialect)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	return &sqliteInserter{db: db, tx: tx, existing: existing, onProgress: onProgress}, nil
}

func (s *sqliteInserter) Add(events []*model.Event) error {
	if s.done {
		return fmt.Errorf("inserting events: the insert has ended")
	}
	// Once the import is large enough for it to pay, the indexes are set
	// aside and built after the rows instead of being updated for every
	// row. A batch that is the whole import decides this before its first
	// row, as InsertEvents always has.
	if !s.aside && sqliteDeferIndexes(s.count+len(events), s.existing) {
		if s.stmt != nil {
			s.stmt.Close()
			s.stmt = nil
		}
		defs, err := sqliteDropIndexes(s.tx)
		if err != nil {
			return err
		}
		s.indexes, s.aside = defs, true
	}
	if s.stmt == nil {
		stmt, err := s.tx.Prepare(s.db.dialect.InsertEventSQL())
		if err != nil {
			return fmt.Errorf("preparing insert statement: %w", err)
		}
		s.stmt = stmt
	}
	for _, e := range events {
		_, err := s.stmt.Exec(
			e.Timezone, e.MACB, e.Source, e.SourceType, e.Type,
			e.User, e.Host, e.Desc, e.Filename, e.Inode,
			e.Notes, e.Format, e.Extra, eventDatetimeArg(e.Datetime), e.ReportNotes,
			e.InReport, e.Tag, e.Color, e.Offset, e.StoreNumber,
			e.StoreIndex, e.VSSStoreNumber, e.URL, e.RecordNumber,
			e.EventID, e.EventType, e.SourceName, e.UserSID, e.ComputerName,
			e.Bookmark, importIDArg(e.ImportID),
		)
		if err != nil {
			return fmt.Errorf("inserting event %d: %w", s.count+1, err)
		}
		s.count++
		if s.onProgress != nil && s.count%progressStep == 0 {
			s.onProgress(s.count)
		}
	}
	return nil
}

func (s *sqliteInserter) Commit() (int, error) {
	if s.done {
		return 0, fmt.Errorf("inserting events: the insert has ended")
	}
	defer s.Rollback()
	if s.stmt != nil {
		s.stmt.Close()
		s.stmt = nil
	}
	if err := sqliteRestoreIndexes(s.tx, s.indexes); err != nil {
		return 0, err
	}
	// Same transaction as the rows: a failed import never changes the count.
	if err := incrementStat(s.tx, s.db.dialect, StatEventCount, s.count); err != nil {
		return 0, err
	}
	if err := s.tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing transaction: %w", err)
	}
	s.done = true
	return s.count, nil
}

func (s *sqliteInserter) Rollback() {
	if s.done {
		return
	}
	s.done = true
	if s.stmt != nil {
		s.stmt.Close()
	}
	s.tx.Rollback()
}

// --- PostgreSQL ---

// pgBatchSavepoint names the savepoint around each COPY, so a batch COPY
// refuses can be taken back and sent row by row without losing the batches
// before it.
const pgBatchSavepoint = "event_batch"

type pgInserter struct {
	db         *PostgresStore
	ctx        context.Context
	conn       *sql.Conn
	cols       []string
	stmt       *sql.Stmt
	count      int
	onProgress func(int)
	done       bool
}

// BeginEventInsert opens the transaction for one import on a connection of
// its own.
func (db *PostgresStore) BeginEventInsert(onProgress func(count int)) (EventInserter, error) {
	ctx := context.Background()
	conn, err := db.conn.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "BEGIN"); err != nil {
		conn.Close()
		return nil, fmt.Errorf("beginning transaction: %w", err)
	}
	// COPY quotes the column names, so they must be in the case PostgreSQL
	// stored them: unquoted names in CREATE TABLE were folded to lower case.
	cols := make([]string, len(insertEventColumns))
	for i, c := range insertEventColumns {
		cols[i] = strings.ToLower(c)
	}
	return &pgInserter{db: db, ctx: ctx, conn: conn, cols: cols, onProgress: onProgress}, nil
}

func (p *pgInserter) exec(query string) error {
	_, err := p.conn.ExecContext(p.ctx, query)
	return err
}

func (p *pgInserter) Add(events []*model.Event) error {
	if p.done {
		return fmt.Errorf("inserting events: the insert has ended")
	}
	if len(events) >= pgCopyMinRows {
		if err := p.exec("SAVEPOINT " + pgBatchSavepoint); err != nil {
			return fmt.Errorf("starting batch: %w", err)
		}
		copyErr := p.copyBatch(events)
		if copyErr == nil {
			if err := p.exec("RELEASE SAVEPOINT " + pgBatchSavepoint); err != nil {
				return fmt.Errorf("finishing batch: %w", err)
			}
			p.count += len(events)
			return nil
		}
		// Nothing of the batch is in. Sent row by row, it either succeeds
		// or names the event and the column that failed.
		if err := p.exec("ROLLBACK TO SAVEPOINT " + pgBatchSavepoint); err != nil {
			return fmt.Errorf("copying events: %w (and the batch could not be taken back: %v)", copyErr, err)
		}
		if PGCopyFallbackHook != nil {
			PGCopyFallbackHook(copyErr)
		}
	}
	return p.insertByRow(events)
}

// copyBatch sends events with the PostgreSQL COPY protocol, which is one
// stream for the batch instead of one statement and one round trip per row.
func (p *pgInserter) copyBatch(events []*model.Event) error {
	sent := 0
	src := pgx.CopyFromFunc(func() ([]any, error) {
		if sent >= len(events) {
			return nil, nil
		}
		args, err := pgCopyEventArgs(events[sent])
		if err != nil {
			return nil, fmt.Errorf("event %d: %w", p.count+sent+1, err)
		}
		sent++
		if p.onProgress != nil && (p.count+sent)%progressStep == 0 {
			p.onProgress(p.count + sent)
		}
		return args, nil
	})

	var copied int64
	err := p.conn.Raw(func(driverConn any) error {
		c, ok := driverConn.(*stdlib.Conn)
		if !ok {
			return fmt.Errorf("unexpected driver connection %T", driverConn)
		}
		var err error
		copied, err = c.Conn().CopyFrom(p.ctx, pgx.Identifier{"log2timeline"}, p.cols, src)
		return err
	})
	if err != nil {
		return fmt.Errorf("copying events: %w", err)
	}
	if int(copied) != len(events) {
		return fmt.Errorf("copying events: %d of %d rows written", copied, len(events))
	}
	return nil
}

// insertByRow inserts events with one prepared INSERT per row.
func (p *pgInserter) insertByRow(events []*model.Event) error {
	if p.stmt == nil {
		stmt, err := p.conn.PrepareContext(p.ctx, p.db.dialect.InsertEventSQL())
		if err != nil {
			return fmt.Errorf("preparing insert statement: %w", err)
		}
		p.stmt = stmt
	}
	for _, e := range events {
		args := pgInsertEventArgs(e)
		if _, err := p.stmt.ExecContext(p.ctx, args...); err != nil {
			return wrapInsertError(err, p.count+1, args)
		}
		p.count++
		if p.onProgress != nil && p.count%progressStep == 0 {
			p.onProgress(p.count)
		}
	}
	return nil
}

func (p *pgInserter) Commit() (int, error) {
	if p.done {
		return 0, fmt.Errorf("inserting events: the insert has ended")
	}
	defer p.Rollback()
	// Same transaction as the rows: a failed import never changes the count,
	// and concurrent imports add up under the row lock.
	if err := incrementStat(connRunner{p.ctx, p.conn}, p.db.dialect, StatEventCount, p.count); err != nil {
		return 0, err
	}
	if err := p.exec("COMMIT"); err != nil {
		p.exec("ROLLBACK")
		p.close()
		return 0, fmt.Errorf("committing transaction: %w", err)
	}
	p.close()
	return p.count, nil
}

func (p *pgInserter) Rollback() {
	if p.done {
		return
	}
	p.exec("ROLLBACK")
	p.close()
}

func (p *pgInserter) close() {
	p.done = true
	if p.stmt != nil {
		p.stmt.Close()
	}
	p.conn.Close()
}
