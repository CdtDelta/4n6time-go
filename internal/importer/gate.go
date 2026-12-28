package importer

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cdtdelta/4n6time/internal/model"
	"github.com/cdtdelta/4n6time/internal/timeparse"
)

// maxGateExamples caps the rejected-datetime examples kept per import.
const maxGateExamples = 10

// maxRawDatetime is the longest rejected datetime text kept on the event and
// shown in an example, in characters.
const maxRawDatetime = 200

// unparsedDatetimeKey is the extra key under which the gate keeps the text of
// a datetime it could not read, so the original value is not lost.
const unparsedDatetimeKey = "unparsed_datetime"

// plausibleFrom is the start of the range the summary treats as expected.
// Earlier events are stored as read and counted as out of range: real ones
// exist (FAT timestamps, old documents), but a file full of them usually
// means the wrong epoch or unit.
var plausibleFrom = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)

// gate checks every event an import inserts. Every parser inserts through the
// stamping store, so this is the one point all imported events pass.
//
// After check, an event's datetime is either the canonical form or empty (no
// time), and its text fields are valid UTF-8 with no NUL bytes. The gate
// counts what it saw and what it changed, which becomes the import's summary.
type gate struct {
	// plausibleTo is the end of the expected range: a day after the import.
	plausibleTo time.Time
	summary     model.ImportSummary
	// rejected is the number of events whose datetime was text the gate
	// could not read. It is part of summary.Unparseable.
	rejected int
	examples []string
	seen     int
}

func newGate(now time.Time) *gate {
	return &gate{plausibleTo: now.UTC().Add(24 * time.Hour)}
}

// check validates one event in place.
func (g *gate) check(e *model.Event) {
	if g == nil {
		return
	}
	g.seen++
	if cleanEventText(e) {
		g.summary.TextCleaned++
	}

	raw := e.Datetime
	datetime := raw
	if !timeparse.IsCanonical(raw) {
		var kind timeparse.Kind
		datetime, kind = timeparse.Normalize(raw)
		if kind == timeparse.Invalid {
			g.reject(e, raw)
		}
	}
	e.Datetime = datetime

	if datetime == "" {
		g.summary.Undated++
		return
	}
	g.summary.Dated++
	if g.summary.Earliest == "" || datetime < g.summary.Earliest {
		g.summary.Earliest = datetime
	}
	if datetime > g.summary.Latest {
		g.summary.Latest = datetime
	}
	if t, err := time.Parse(timeparse.Canonical, datetime); err == nil {
		if t.Before(plausibleFrom) || t.After(g.plausibleTo) {
			g.summary.OutOfRange++
		}
	}
}

// reject records a datetime that is not a time. The event is kept with no
// time, and the text is kept in its extra field.
func (g *gate) reject(e *model.Event, raw string) {
	g.rejected++
	g.summary.Unparseable++
	shown := shortRaw(raw)
	if len(g.examples) < maxGateExamples {
		g.examples = append(g.examples, fmt.Sprintf(`event %d: "%s"`, g.seen, shown))
	}
	note := unparsedDatetimeKey + ": " + shown
	if e.Extra == "" {
		e.Extra = note
	} else {
		e.Extra += "; " + note
	}
}

// shortRaw flattens line breaks and cuts a value to maxRawDatetime characters.
func shortRaw(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxRawDatetime {
		s = string([]rune(s)[:maxRawDatetime])
	}
	return s
}

// cleanEventText makes every text field of e valid UTF-8 with no NUL bytes and
// reports whether anything changed. PostgreSQL rejects both, which would fail
// the whole import; SQLite would store them and then disagree with a pushed
// copy. Invalid bytes become U+FFFD, the replacement character.
func cleanEventText(e *model.Event) bool {
	changed := false
	for _, f := range []*string{
		&e.Timezone, &e.MACB, &e.Source, &e.SourceType, &e.Type, &e.User,
		&e.Host, &e.Desc, &e.Filename, &e.Inode, &e.Notes, &e.Format,
		&e.Extra, &e.Datetime, &e.ReportNotes, &e.InReport, &e.Tag, &e.Color,
		&e.URL, &e.RecordNumber, &e.EventID, &e.EventType, &e.SourceName,
		&e.UserSID, &e.ComputerName,
	} {
		s := *f
		if utf8.ValidString(s) && strings.IndexByte(s, 0) < 0 {
			continue
		}
		s = strings.ToValidUTF8(s, "\uFFFD")
		s = strings.ReplaceAll(s, "\x00", "")
		*f = s
		changed = true
	}
	return changed
}

// finish returns the import's summary and hands the gate's counts to the
// parser's progress, so the callers that read Progress see one total: the
// values the parser skipped plus the events the gate stored with no time.
func (g *gate) finish(p *Progress) model.ImportSummary {
	s := g.summary
	if p == nil {
		return s
	}
	s.Unparseable += int64(p.Unparseable)
	p.Unparseable += g.rejected
	for _, ex := range g.examples {
		if len(p.UnparseableExamples) >= maxGateExamples {
			break
		}
		p.UnparseableExamples = append(p.UnparseableExamples, ex)
	}
	return s
}

// summaryLine is the summary as one log line.
func summaryLine(s model.ImportSummary) string {
	span := "no dated events"
	if s.Earliest != "" {
		span = "earliest=" + s.Earliest + " latest=" + s.Latest
	}
	return fmt.Sprintf("dated=%d undated=%d unparseable=%d out_of_range=%d text_cleaned=%d %s",
		s.Dated, s.Undated, s.Unparseable, s.OutOfRange, s.TextCleaned, span)
}
