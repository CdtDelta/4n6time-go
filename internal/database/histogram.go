package database

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"github.com/cdtdelta/4n6time/internal/query"
)

// runHistogram buckets the evidence and the projected examiner notes that
// match whereClause, with the same clause and arguments on each half, and
// merges the two by bucket. The counts stay separate: Count is evidence only
// and NotesCount is notes only.
//
// whereClause includes the WHERE keyword when non-empty. rangeExpr is the
// dialect's SELECT list for the minimum and maximum datetime as
// "YYYY-MM-DD HH:MM:SS" text.
//
// An explicit window (the user's simple-mode date range) is the window as
// given, so a note inside the user's range shows even when the matching
// evidence spans less of it. Otherwise the window is the matching evidence's
// range, so notes never stretch or coarsen the evidence chart, and only when
// no evidence matches does the notes' range stand in. A note counts only when
// its bucket falls inside the window's first and last bucket; notes outside
// are dropped, not clamped to an edge.
//
// Every query runs under ctx, so a superseded histogram stops early.
func runHistogram(ctx context.Context, conn sqlQuerier, d Dialect, rangeExpr, whereClause string, whereArgs []interface{}, window *HistogramWindow) ([]TimelineBucket, error) {
	sources := []string{"log2timeline", query.NotesSource(d)}

	// On SQLite a WHERE that restricts only datetime is answered from the
	// datetime index (see indexHistogram).
	var idx *indexHistogram
	if _, ok := d.(*SQLiteDialect); ok && window != nil && window.DatetimeOnly {
		idx = newIndexHistogram(ctx, conn, window.RangeFrom, window.RangeTo)
	}

	var minDate, maxDate string
	if window != nil {
		minDate, maxDate = window.From, window.To
	}
	// With no window given, the range comes from the matching rows. Reading
	// it used to be one pass over them and counting the buckets a second; on
	// a filter no index serves that is two table scans. One pass now does
	// both: the rows are counted by day, with each day's first and last
	// datetime, and the days are added up into months in Go when the range
	// asks for months. Only a range inside one day needs the hourly query.
	days := make([]*dayHistogram, len(sources))
	for i, src := range sources {
		if minDate != "" && maxDate != "" {
			break
		}
		var lo, hi string
		if idx != nil && i == 0 {
			l, h, err := idx.dateRange()
			if err != nil {
				return nil, fmt.Errorf("getting date range: %w", err)
			}
			lo, hi = l.String, h.String
		} else {
			day, err := histogramByDay(ctx, conn, d, rangeExpr, src, whereClause, whereArgs)
			if err != nil {
				return nil, err
			}
			days[i] = day
			lo, hi = day.lo, day.hi
		}
		if lo != "" && hi != "" {
			minDate, maxDate = lo, hi
			break
		}
	}
	if minDate == "" || maxDate == "" {
		return []TimelineBucket{}, nil
	}

	format := histogramBucketFormat(minDate, maxDate)
	counts := make([]map[string]int64, len(sources))
	for i, src := range sources {
		if idx != nil && i == 0 {
			m, ok, err := idx.counts(format)
			if err != nil {
				return nil, err
			}
			if ok {
				counts[i] = m
				continue
			}
		}
		if days[i] != nil {
			if m, ok := days[i].buckets(format); ok {
				counts[i] = m
				continue
			}
		}
		m, err := histogramCounts(ctx, conn, histogramSQL(d, format, src, whereClause), whereArgs)
		if err != nil {
			return nil, err
		}
		counts[i] = m
	}
	notes := windowBuckets(counts[1], histogramBucketKey(minDate, format), histogramBucketKey(maxDate, format))
	// An explicit window skips the range queries, so a range with no matching
	// rows lands here and stays empty, as it does without a window.
	return mergeHistogramBuckets(counts[0], notes), nil
}

// dayHistogram is one source's matching rows counted by day, with the first
// and last datetime among them ("" when nothing matched).
type dayHistogram struct {
	counts map[string]int64
	lo, hi string
}

// buckets returns the counts in format, when they can be had from the days:
// as they are for daily buckets, summed for monthly ones. Hourly buckets
// cannot, and report false.
func (h *dayHistogram) buckets(format string) (map[string]int64, bool) {
	switch format {
	case "%Y-%m-%d":
		return h.counts, true
	case "%Y-%m":
		months := map[string]int64{}
		for day, n := range h.counts {
			if len(day) < 7 {
				return nil, false
			}
			months[day[:7]] += n
		}
		return months, true
	}
	return nil, false
}

// histogramByDay counts one source's matching rows by day and finds their
// range, in a single pass. The day label is the one histogramSQL produces for
// daily buckets, and rangeExpr formats the range as the range query did.
func histogramByDay(ctx context.Context, conn sqlQuerier, d Dialect, rangeExpr, src, whereClause string, whereArgs []interface{}) (*dayHistogram, error) {
	where := ""
	if whereClause != "" {
		where = " " + whereClause
	}
	var q string
	if _, ok := d.(*PostgresDialect); ok {
		q = "SELECT " + d.DateFormatSQL("date_trunc('day', datetime)", "%Y-%m-%d") + " AS bucket, COUNT(*), " + rangeExpr +
			" FROM " + src + where + " GROUP BY date_trunc('day', datetime)"
	} else {
		q = "SELECT " + d.DateFormatSQL("datetime", "%Y-%m-%d") + " AS bucket, COUNT(*), " + rangeExpr +
			" FROM " + src + where + " GROUP BY bucket"
	}
	rows, err := conn.QueryContext(ctx, q, whereArgs...)
	if err != nil {
		return nil, fmt.Errorf("histogram query: %w", err)
	}
	defer rows.Close()
	h := &dayHistogram{counts: map[string]int64{}}
	for rows.Next() {
		var bucket string
		var n int64
		var lo, hi sql.NullString
		if err := rows.Scan(&bucket, &n, &lo, &hi); err != nil {
			return nil, fmt.Errorf("scanning bucket: %w", err)
		}
		h.counts[bucket] += n
		if lo.String != "" && (h.lo == "" || lo.String < h.lo) {
			h.lo = lo.String
		}
		if hi.String > h.hi {
			h.hi = hi.String
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("histogram query: %w", err)
	}
	return h, nil
}

// pgBucketUnit maps a bucket format to its date_trunc unit.
var pgBucketUnit = map[string]string{
	"%Y-%m-%d %H:00:00": "hour",
	"%Y-%m-%d":          "day",
	"%Y-%m":             "month",
}

// histogramSQL is the grouped bucket query for one source. whereClause
// includes the WHERE keyword when non-empty.
//
// PostgreSQL groups on date_trunc and formats each bucket once: to_char on
// every row cost about half of the whole query on a large timeline.
func histogramSQL(d Dialect, format, src, whereClause string) string {
	where := ""
	if whereClause != "" {
		where = " " + whereClause
	}
	if _, ok := d.(*PostgresDialect); ok {
		if unit, ok := pgBucketUnit[format]; ok {
			return "SELECT " + d.DateFormatSQL("b", format) + " AS bucket, cnt FROM (SELECT date_trunc('" + unit +
				"', datetime) AS b, COUNT(*) AS cnt FROM " + src + where + " GROUP BY 1) AS buckets ORDER BY bucket"
		}
	}
	return "SELECT " + d.DateFormatSQL("datetime", format) + " as bucket, COUNT(*) as cnt FROM " + src + where +
		" GROUP BY bucket ORDER BY bucket"
}

// histogramDatetimeLayout is the stored text form of a datetime.
const histogramDatetimeLayout = "2006-01-02 15:04:05"

// histogramBucketBounds returns the first instant of the bucket key names and
// of the bucket after it, as stored datetime text.
func histogramBucketBounds(key, format string) (start, end string, ok bool) {
	switch format {
	case "%Y-%m-%d":
		key += " 00:00:00"
	case "%Y-%m":
		key += "-01 00:00:00"
	}
	t, err := time.Parse(histogramDatetimeLayout, key)
	if err != nil {
		return "", "", false
	}
	var next time.Time
	switch format {
	case "%Y-%m-%d %H:00:00":
		next = t.Add(time.Hour)
	case "%Y-%m-%d":
		next = t.AddDate(0, 0, 1)
	case "%Y-%m":
		next = t.AddDate(0, 1, 0)
	default:
		return "", "", false
	}
	return t.Format(histogramDatetimeLayout), next.Format(histogramDatetimeLayout), true
}

// indexHistogram answers the histogram's evidence half on SQLite from the
// datetime index alone, for a WHERE that restricts only datetime. The grouped
// query formats and sorts every row, and MIN with MAX in one query walks the
// whole index; together they took about 13 seconds on 7.8 million events.
//
// Every query here has exactly one lower and one upper bound on datetime, so
// SQLite seeks to it. Given the guard's bounds and a tighter pair it may seek
// on the guard's and walk from there, which is why the bounds are merged in Go
// and the caller's WHERE is not reused.
//
// Stored datetimes are "YYYY-MM-DD HH:MM:SS" text, whose order is time order,
// so a bucket is the half-open text range [start, end).
type indexHistogram struct {
	ctx  context.Context
	conn sqlQuerier
	// The merged bounds: the plausible date guard, tightened by the range.
	lo, hi         string
	loIncl, hiIncl bool
}

func newIndexHistogram(ctx context.Context, conn sqlQuerier, from, to string) *indexHistogram {
	h := &indexHistogram{ctx: ctx, conn: conn, lo: plausibleDateLow, hi: plausibleDateHigh}
	if from != "" && from > h.lo {
		h.lo, h.loIncl = from, true
	}
	if to != "" && to < h.hi {
		h.hi, h.hiIncl = to, true
	}
	return h
}

// where is the WHERE for one lower and one upper bound, plus the guard's
// exclusion of the Unix zero.
func (h *indexHistogram) where(loIncl, hiIncl bool) string {
	return h.bounds(loIncl, hiIncl) + " AND datetime <> '" + plausibleDateZero + "'"
}

// bounds is where without the exclusion: a pure range, which SQLite counts
// about three times faster than a range with a test on every entry.
func (h *indexHistogram) bounds(loIncl, hiIncl bool) string {
	lo, hi := ">", "<"
	if loIncl {
		lo = ">="
	}
	if hiIncl {
		hi = "<="
	}
	return " WHERE datetime " + lo + " ? AND datetime " + hi + " ?"
}

// dateRange returns the first and last matching datetime, each read from its
// end of the index.
func (h *indexHistogram) dateRange() (lo, hi sql.NullString, err error) {
	where := h.where(h.loIncl, h.hiIncl)
	if err = h.conn.QueryRowContext(h.ctx, "SELECT MIN(datetime) FROM log2timeline"+where, h.lo, h.hi).Scan(&lo); err != nil {
		return
	}
	err = h.conn.QueryRowContext(h.ctx, "SELECT MAX(datetime) FROM log2timeline"+where, h.lo, h.hi).Scan(&hi)
	return
}

// counts returns the evidence count by bucket: find the next datetime at or
// after the cursor, count its bucket, move the cursor to the bucket's end.
// Each step is a seek or a range count in the index, and empty buckets cost
// nothing. ok is false, and the caller runs the grouped query, when a value
// is not in the stored form.
func (h *indexHistogram) counts(format string) (map[string]int64, bool, error) {
	out := map[string]int64{}
	cursor, cursorIncl := h.lo, h.loIncl
	for {
		var next sql.NullString
		err := h.conn.QueryRowContext(h.ctx, "SELECT MIN(datetime) FROM log2timeline"+h.where(cursorIncl, h.hiIncl), cursor, h.hi).Scan(&next)
		if err != nil {
			return nil, false, fmt.Errorf("histogram query: %w", err)
		}
		if !next.Valid {
			return out, true, nil
		}
		if len(next.String) < len(histogramDatetimeLayout) || next.String[10] != ' ' {
			return nil, false, nil
		}
		key := histogramBucketKey(next.String, format)
		start, end, ok := histogramBucketBounds(key, format)
		if !ok || next.String < start || next.String >= end {
			return nil, false, nil
		}
		// The bucket, cut to the merged bounds where they fall inside it.
		from, fromIncl := start, true
		if cursor > start || (cursor == start && !cursorIncl) {
			from, fromIncl = cursor, cursorIncl
		}
		to, toIncl := end, false
		if h.hi < end {
			to, toIncl = h.hi, h.hiIncl
		}
		var n int64
		err = h.conn.QueryRowContext(h.ctx, "SELECT COUNT(*) FROM log2timeline"+h.bounds(fromIncl, toIncl), from, to).Scan(&n)
		if err != nil {
			return nil, false, fmt.Errorf("histogram query: %w", err)
		}
		// Only the bucket that holds the Unix zero has rows to leave out.
		zero := plausibleDateZero
		if (zero > from || (zero == from && fromIncl)) && (zero < to || (zero == to && toIncl)) {
			var zeroes int64
			err = h.conn.QueryRowContext(h.ctx, "SELECT COUNT(*) FROM log2timeline WHERE datetime = ?", zero).Scan(&zeroes)
			if err != nil {
				return nil, false, fmt.Errorf("histogram query: %w", err)
			}
			n -= zeroes
		}
		out[key] = n
		cursor, cursorIncl = end, true
	}
}

// windowBuckets keeps the buckets whose key lies between first and last
// inclusive. Keys share one fixed-width format, so text order is time order.
func windowBuckets(counts map[string]int64, first, last string) map[string]int64 {
	out := make(map[string]int64, len(counts))
	for k, n := range counts {
		if k >= first && k <= last {
			out[k] = n
		}
	}
	return out
}

// histogramBucketKey cuts a "YYYY-MM-DD HH:MM:SS" datetime to the bucket label
// that format produces, matching what DateFormatSQL returns for the row. A
// datetime too short to cut is returned whole. An ISO "T" separator is read as
// a space, because strftime and to_char always write a space.
func histogramBucketKey(dt, format string) string {
	if len(dt) > 10 && dt[10] == 'T' {
		dt = dt[:10] + " " + dt[11:]
	}
	switch format {
	case "%Y-%m-%d %H:00:00":
		if len(dt) >= 13 {
			return dt[:13] + ":00:00"
		}
	case "%Y-%m-%d":
		if len(dt) >= 10 {
			return dt[:10]
		}
	case "%Y-%m":
		if len(dt) >= 7 {
			return dt[:7]
		}
	}
	return dt
}

// histogramCounts runs one grouped bucket query and returns count by bucket.
func histogramCounts(ctx context.Context, conn sqlQuerier, histSQL string, args []interface{}) (map[string]int64, error) {
	rows, err := conn.QueryContext(ctx, histSQL, args...)
	if err != nil {
		return nil, fmt.Errorf("histogram query: %w", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var bucket string
		var n int64
		if err := rows.Scan(&bucket, &n); err != nil {
			return nil, fmt.Errorf("scanning bucket: %w", err)
		}
		out[bucket] = n
	}
	return out, rows.Err()
}

// mergeHistogramBuckets joins evidence and notes counts by bucket, sorted by
// bucket. A bucket with only notes has Count 0.
func mergeHistogramBuckets(evidence, notes map[string]int64) []TimelineBucket {
	keys := make([]string, 0, len(evidence)+len(notes))
	for k := range evidence {
		keys = append(keys, k)
	}
	for k := range notes {
		if _, ok := evidence[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	buckets := make([]TimelineBucket, 0, len(keys))
	for _, k := range keys {
		buckets = append(buckets, TimelineBucket{Timestamp: k, Count: evidence[k], NotesCount: notes[k]})
	}
	return buckets
}

// histogramBucketFormat chooses the strftime-style bucket format from the
// range's "YYYY-MM-DD HH:MM:SS" endpoints: hourly within one day, daily within
// one month or one year, monthly across years.
func histogramBucketFormat(minDate, maxDate string) string {
	if len(minDate) < 10 || len(maxDate) < 10 {
		return "%Y-%m-%d %H:00:00"
	}
	switch {
	case minDate[:10] == maxDate[:10]:
		return "%Y-%m-%d %H:00:00"
	case minDate[:7] == maxDate[:7]:
		return "%Y-%m-%d"
	case minDate[:4] != maxDate[:4]:
		return "%Y-%m"
	default:
		return "%Y-%m-%d"
	}
}
