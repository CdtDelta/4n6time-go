// Package parsekit holds what every timeline parser shares: the result of a
// read, the writer that hands events on in batches, and small helpers for
// CSV input, MACB notation and the extra field.
//
// A parser reads its file once and passes events to a Sink a batch at a time,
// so a large file is never held in memory as one slice. Collect is the
// exception, for tests and callers that want the events themselves.
package parsekit

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"

	"github.com/cdtdelta/4n6time/internal/model"
	"github.com/cdtdelta/4n6time/internal/textutil"
)

// BatchSize is the number of events a Writer gathers before it calls its Sink.
const BatchSize = 5000

// MaxExamples caps the unparseable-value examples kept per file.
const MaxExamples = 10

// Sink receives parsed events in file order. The slice is reused for the next
// batch, so a Sink must not keep it; the events themselves are its to keep.
// A non-nil error stops the read.
type Sink func(batch []*model.Event) error

// Result is the outcome of reading one file, the same for every parser.
type Result struct {
	// Events holds the parsed events only when the read went through
	// Collect. A streamed read leaves it nil.
	Events []*model.Event
	// Count is the number of events produced.
	Count int
	// Excluded counts rows or lines that produced no event.
	Excluded int
	// Label names what was read when the parser tells kinds apart: the EZ
	// Tools format, or TLN against L2TTLN. Empty otherwise.
	Label string
	// UnparseableTimestamps counts timestamp values that were not empty and
	// not a time. Each one produced no event.
	UnparseableTimestamps int
	// UnparseableExamples describes up to MaxExamples of them, as
	// `row N, column C: "value"`.
	UnparseableExamples []string
	// NonUTC counts events per time zone, for zones other than UTC. Only the
	// L2T CSV parser fills it.
	NonUTC map[string]int
}

// Writer is what a parser writes its events to. It keeps the counts of the
// Result it embeds and passes events to the Sink in batches.
type Writer struct {
	Result
	sink  Sink
	batch []*model.Event
	err   error
}

// NewWriter returns a Writer that hands its events to sink.
func NewWriter(sink Sink) *Writer {
	return &Writer{sink: sink, batch: make([]*model.Event, 0, BatchSize)}
}

// Add counts events and queues them for the Sink. It returns the Sink's
// error, if any; after an error the Writer drops what it is given.
func (w *Writer) Add(events ...*model.Event) error {
	if w.err != nil {
		return w.err
	}
	for _, e := range events {
		w.batch = append(w.batch, e)
		w.Count++
		if len(w.batch) >= BatchSize {
			if err := w.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Failed reports whether the Sink has returned an error, so a parser that
// cannot return from inside a callback knows to stop.
func (w *Writer) Failed() bool { return w.err != nil }

func (w *Writer) flush() error {
	if w.err != nil || len(w.batch) == 0 {
		return w.err
	}
	w.err = w.sink(w.batch)
	clear(w.batch)
	w.batch = w.batch[:0]
	return w.err
}

// AddExample counts nothing; it records one unparseable value for the log,
// up to MaxExamples per file. value is shown as given, so the caller
// shortens it first.
func (w *Writer) AddExample(row int, column, value string) {
	if len(w.UnparseableExamples) >= MaxExamples {
		return
	}
	w.UnparseableExamples = append(w.UnparseableExamples,
		fmt.Sprintf(`row %d, column %s: "%s"`, row, column, value))
}

// Finish passes the last batch to the Sink and returns the Result.
func (w *Writer) Finish() (*Result, error) {
	if err := w.flush(); err != nil {
		return nil, err
	}
	res := w.Result
	return &res, nil
}

// Collect runs read with a Sink that keeps every event and returns the
// Result with Events filled.
func Collect(read func(Sink) (*Result, error)) (*Result, error) {
	var events []*model.Event
	res, err := read(func(batch []*model.Event) error {
		events = append(events, batch...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.Events = events
	return res, nil
}

// LenientCSV returns a CSV reader that accepts what forensic tools write:
// stray quotes inside fields and rows of differing length.
func LenientCSV(r io.Reader) *csv.Reader {
	reader := csv.NewReader(r)
	reader.LazyQuotes = true
	reader.FieldsPerRecord = -1
	return reader
}

// NewCSVReader is LenientCSV over r with a leading UTF-8 BOM removed.
func NewCSVReader(r io.Reader) *csv.Reader {
	return LenientCSV(textutil.NewBOMStrippingReader(r))
}

// MACBRules lists, for each MACB letter, the words that set it when they
// appear in a timestamp description. Matching ignores case.
type MACBRules struct {
	M, A, C, B []string
}

// FileTimeMACB is the rule set for file-system style descriptions.
var FileTimeMACB = MACBRules{
	M: []string{"modification", "modified", "written"},
	A: []string{"access"},
	C: []string{"change", "metadata", "entry", "mft"},
	B: []string{"creation", "birth", "created"},
}

// Map returns the MACB notation for desc, such as "M..." or "....".
func (r MACBRules) Map(desc string) string {
	lower := strings.ToLower(desc)
	macb := [4]byte{'.', '.', '.', '.'}
	for i, set := range [4]struct {
		words  []string
		letter byte
	}{{r.M, 'M'}, {r.A, 'A'}, {r.C, 'C'}, {r.B, 'B'}} {
		for _, word := range set.words {
			if strings.Contains(lower, word) {
				macb[i] = set.letter
				break
			}
		}
	}
	return string(macb[:])
}

// Extra builds an extra field: "key: value" pairs joined by "; ", with empty
// values left out. Callers clean a value before adding it.
type Extra struct {
	parts []string
}

// Add appends one pair unless value is empty.
func (x *Extra) Add(key, value string) {
	if value != "" {
		x.parts = append(x.parts, key+": "+value)
	}
}

// String returns the pairs joined by "; ".
func (x *Extra) String() string {
	return strings.Join(x.parts, "; ")
}
