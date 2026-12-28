package main

import (
	"github.com/cdtdelta/4n6time/internal/model"
)

// maxMergedNotes is the most matching examiner notes the grid pager carries
// with each page. Past it the pager falls back to sorting the whole UNION,
// which is slow on a large timeline but always right. Notes are written by
// hand, so a case has tens of them, not thousands.
const maxMergedNotes = 2000

// reverseScanFrom is the evidence offset past which a page in the second half
// of the result is read from the far end of the index. A variable so tests
// can take the reverse path on a small fixture.
var reverseScanFrom int64 = 10000

// pageQuery is the part of query.Query and query.RawQuery the pager needs.
type pageQuery interface {
	Ordered() bool
	BuildCombined() (string, []interface{})
	BuildPageWindow(limit, offset int, desc bool) (string, []interface{})
}

// loadGridPage returns one page of the grid: evidence and examiner notes that
// match q, in q's order. q carries the page number and size for the fallback
// query; page and pageSize are the same values.
//
// The grid's order is one sequence of evidence and notes together. Sorting
// that whole sequence for every page is what made a large timeline slow, so
// the pager asks for a slice of the evidence, read in index order, plus all
// the matching notes, and lets the database sort just those. It then counts
// along the sorted rows to find each one's place in the full sequence.
//
// With n matching notes, the page's rows offset..offset+pageSize of the full
// sequence can only hold evidence rows offset-n..offset+pageSize of the
// evidence alone, since at most n notes come before any row. A note's place
// is known exactly when it sorts between two rows of the slice or the slice
// reaches an end of the evidence; a note before the slice's first row or
// after its last is outside the page either way. The database does every
// comparison, so the order is its order.
func loadGridPage(q pageQuery, page, pageSize int, evidenceTotal, notesTotal int64,
	run func(sql string, args []interface{}) ([]*model.Event, error)) ([]*model.Event, error) {
	if !q.Ordered() || pageSize <= 0 || notesTotal > maxMergedNotes {
		sql, args := q.BuildCombined()
		return run(sql, args)
	}

	offset := int64(page-1) * int64(pageSize)
	end := offset + int64(pageSize)
	from := offset - notesTotal
	if from < 0 {
		from = 0
	}
	if from > evidenceTotal {
		from = evidenceTotal
	}
	to := end
	if to > evidenceTotal {
		to = evidenceTotal
	}
	limit := to - from

	desc := from >= reverseScanFrom && from > evidenceTotal/2
	sqlOffset := from
	if desc {
		sqlOffset = evidenceTotal - to
	}
	sql, args := q.BuildPageWindow(int(limit), int(sqlOffset), desc)
	rows, err := run(sql, args)
	if err != nil {
		return nil, err
	}

	events := make([]*model.Event, 0, pageSize)
	var seenEvidence, seenNotes int64
	for _, e := range rows {
		var place int64
		if e.ID < 0 { // an examiner note
			inside := true
			switch {
			case seenEvidence == 0 && from > 0:
				inside = false // before the slice: before the page
			case seenEvidence >= limit && to < evidenceTotal:
				inside = false // after the slice: after the page
			}
			place = from + seenEvidence + seenNotes
			seenNotes++
			if !inside {
				continue
			}
		} else {
			place = from + seenEvidence + seenNotes
			seenEvidence++
		}
		if place >= offset && place < end {
			events = append(events, e)
		}
	}
	return events, nil
}
