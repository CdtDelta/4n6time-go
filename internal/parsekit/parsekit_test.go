package parsekit

import (
	"errors"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/model"
)

func TestWriterBatchesAndCounts(t *testing.T) {
	var sizes []int
	w := NewWriter(func(batch []*model.Event) error {
		sizes = append(sizes, len(batch))
		return nil
	})
	total := BatchSize*2 + 7
	for i := 0; i < total; i++ {
		if err := w.Add(&model.Event{}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := w.Finish()
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != total {
		t.Errorf("Count = %d, want %d", res.Count, total)
	}
	if len(sizes) != 3 || sizes[0] != BatchSize || sizes[1] != BatchSize || sizes[2] != 7 {
		t.Errorf("batch sizes = %v", sizes)
	}
}

func TestWriterStopsAfterSinkError(t *testing.T) {
	boom := errors.New("boom")
	calls := 0
	w := NewWriter(func([]*model.Event) error { calls++; return boom })
	for i := 0; i < BatchSize*3; i++ {
		w.Add(&model.Event{})
	}
	if !w.Failed() {
		t.Fatal("Failed() = false after a sink error")
	}
	if _, err := w.Finish(); !errors.Is(err, boom) {
		t.Errorf("Finish error = %v, want boom", err)
	}
	if calls != 1 {
		t.Errorf("sink called %d times, want 1", calls)
	}
}

func TestCollectKeepsOrder(t *testing.T) {
	res, err := Collect(func(sink Sink) (*Result, error) {
		w := NewWriter(sink)
		for i := 0; i < BatchSize+3; i++ {
			w.Add(&model.Event{Offset: int64(i)})
		}
		return w.Finish()
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != BatchSize+3 {
		t.Fatalf("got %d events", len(res.Events))
	}
	for i, e := range res.Events {
		if e == nil || e.Offset != int64(i) {
			t.Fatalf("event %d out of order or nil", i)
		}
	}
}

func TestAddExampleCaps(t *testing.T) {
	w := NewWriter(func([]*model.Event) error { return nil })
	for i := 1; i <= MaxExamples+5; i++ {
		w.AddExample(i, "When", "junk")
	}
	if len(w.UnparseableExamples) != MaxExamples {
		t.Errorf("kept %d examples", len(w.UnparseableExamples))
	}
	if w.UnparseableExamples[0] != `row 1, column When: "junk"` {
		t.Errorf("example = %q", w.UnparseableExamples[0])
	}
}

func TestFileTimeMACB(t *testing.T) {
	for desc, want := range map[string]string{
		"Content Modification Time": "M...",
		"Last Access Time":          ".A..",
		"Metadata Change":           "..C.",
		"Creation Time":             "...B",
		"MFT entry modified":        "M.C.",
		"Last Run":                  "....",
	} {
		if got := FileTimeMACB.Map(desc); got != want {
			t.Errorf("Map(%q) = %q, want %q", desc, got, want)
		}
	}
}

func TestNewCSVReaderStripsBOMAndIsLenient(t *testing.T) {
	r := NewCSVReader(strings.NewReader("\xEF\xBB\xBFa,b\n1,say \"hi\",3\n"))
	header, err := r.Read()
	if err != nil || header[0] != "a" {
		t.Fatalf("header = %v, %v", header, err)
	}
	row, err := r.Read()
	if err != nil || len(row) != 3 {
		t.Fatalf("row = %v, %v", row, err)
	}
}

func TestExtra(t *testing.T) {
	var x Extra
	x.Add("a", "1")
	x.Add("b", "")
	x.Add("c", "3")
	if got := x.String(); got != "a: 1; c: 3" {
		t.Errorf("Extra = %q", got)
	}
}
