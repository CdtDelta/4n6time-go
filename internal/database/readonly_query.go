package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/cdtdelta/4n6time/internal/model"
)

// Reader runs read statements on a path that cannot change the database. It
// is valid only inside the Store.ReadOnly call that supplied it.
//
// Query, Count and Histogram take the same SQL as Store.ExecuteQueryContext,
// Store.ExecuteCountQueryContext and Store.GetTimelineHistogramContext.
type Reader interface {
	Query(sql string, args []interface{}) ([]*model.Event, error)
	// Each is Query with each row handed to fn as it is read.
	Each(sql string, args []interface{}, fn func(*model.Event) error) error
	Count(sql string, args []interface{}) (int64, error)
	Histogram(whereClause string, whereArgs []interface{}, window *HistogramWindow) ([]TimelineBucket, error)
}

// ErrReadOnlyTimeout is wrapped by Store.ReadOnly when a statement ran past
// the timeout and was stopped.
var ErrReadOnlyTimeout = errors.New("the query ran longer than the time limit and was stopped")

// sqlQuerier is the part of *sql.DB and *sql.Tx that read statements need.
type sqlQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// reader is the Reader both stores hand out: q is a read-only connection on
// SQLite and a READ ONLY transaction on PostgreSQL.
type reader struct {
	ctx       context.Context
	q         sqlQuerier
	dialect   Dialect
	rangeExpr string
}

func (r *reader) Query(sqlStr string, args []interface{}) ([]*model.Event, error) {
	rows, err := r.q.QueryContext(r.ctx, sqlStr, args...)
	if err != nil {
		return nil, fmt.Errorf("executing query: %w", err)
	}
	defer rows.Close()
	return pgScanFieldsOrderEvents(rows)
}

func (r *reader) Each(sqlStr string, args []interface{}, fn func(*model.Event) error) error {
	rows, err := r.q.QueryContext(r.ctx, sqlStr, args...)
	if err != nil {
		return fmt.Errorf("executing query: %w", err)
	}
	defer rows.Close()
	return scanFieldsOrderEach(rows, fn)
}

func (r *reader) Count(sqlStr string, args []interface{}) (int64, error) {
	var count int64
	if err := r.q.QueryRowContext(r.ctx, sqlStr, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("executing count query: %w", err)
	}
	return count, nil
}

func (r *reader) Histogram(whereClause string, whereArgs []interface{}, window *HistogramWindow) ([]TimelineBucket, error) {
	return runHistogram(r.ctx, r.q, r.dialect, r.rangeExpr, whereClause, whereArgs, window)
}

// readOnlyContext returns ctx limited to timeout. A timeout of zero or less
// means no limit.
func readOnlyContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, timeout)
}

// readOnlyResult turns a failure caused by the timeout into ErrReadOnlyTimeout.
// A caller's own cancellation is left as it is, so a superseded request still
// reads as cancelled.
func readOnlyResult(parent, limited context.Context, timeout time.Duration, err error) error {
	if err == nil {
		return nil
	}
	timedOut := errors.Is(limited.Err(), context.DeadlineExceeded) || isPGStatementTimeout(err)
	if timedOut && parent.Err() == nil {
		return fmt.Errorf("%w (limit %s): %v", ErrReadOnlyTimeout, timeout, err)
	}
	return err
}
