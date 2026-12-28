// Package timeparse is the one place a timestamp from an import becomes the
// stored datetime. Every parser and the import gate use it, so the same text
// gives the same answer whichever file it came from.
//
// It never guesses. A value either matches one of the listed layouts and is a
// real date and time, or it is reported as empty or invalid. Nothing is cut to
// length, padded with a made-up time, or stored as typed.
package timeparse

import (
	"strings"
	"time"
)

// Canonical is the layout of a stored datetime: UTC, to the second.
const Canonical = "2006-01-02 15:04:05"

// Kind says what a timestamp value turned out to be.
type Kind int

const (
	// Valid is a real date and time.
	Valid Kind = iota
	// Empty is a value that means "no time": blank, or one of the markers
	// tools write when a timestamp is not set.
	Empty
	// Invalid is text that is not empty and is not a timestamp this package
	// accepts.
	Invalid
)

func (k Kind) String() string {
	switch k {
	case Valid:
		return "valid"
	case Empty:
		return "empty"
	}
	return "invalid"
}

// layouts are the general forms accepted from any source, most common first.
// Go's parser also accepts a fraction after the seconds for each of them. A
// layout without an offset is read as UTC, which is how every supported tool
// writes it.
//
// Not here on purpose: date-only values (the time would be invented), slash
// dates (month and day order is a guess outside a tool known to write one
// order), and bare numbers (the unit and epoch are a guess). A parser that
// knows its tool's format parses those itself with ParseIn.
var layouts = []string{
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05 Z07:00",
	"2006-01-02T15:04:05Z0700",
	"2006-01-02 15:04:05Z0700",
	"2006-01-02 15:04:05 Z0700",
	"2006-01-02T15:04:05 Z07:00",
	"2006-01-02 15:04:05 UTC",
	"2006-01-02T15:04:05 UTC",
}

// emptyMarkers are whole values that mean no time was recorded. Compared
// without regard to case.
var emptyMarkers = map[string]bool{
	"":             true,
	"-":            true,
	"--":           true,
	"na":           true,
	"n/a":          true,
	"null":         true,
	"none":         true,
	"never":        true,
	"not set":      true,
	"not a time":   true,
	"invalid time": true,
}

// emptyPrefixes are date prefixes that mean no time was recorded: the zero
// dates tools write for an unset value. 0001-01-01 is .NET's DateTime.MinValue
// (EZ Tools), and 0000-00-00 is what earlier versions of this app and Plaso
// wrote.
var emptyPrefixes = []string{
	"0000-00-00",
	"0001-01-01",
	"00/00/0000",
	"01/01/0001",
}

// IsEmpty reports whether s means "no time".
func IsEmpty(s string) bool {
	s = strings.TrimSpace(s)
	if emptyMarkers[strings.ToLower(s)] {
		return true
	}
	for _, p := range emptyPrefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// Parse reads s with the general layouts. The returned time keeps the offset
// it was written with, so a caller can tell whether one was applied; use
// Format for the stored form. Leading and trailing white space is ignored.
func Parse(s string) (time.Time, Kind) {
	return ParseIn(s, layouts...)
}

// ParseIn reads s with the given layouts only, for a parser that knows the
// forms its tool writes. Empty markers are still recognized.
func ParseIn(s string, in ...string) (time.Time, Kind) {
	s = strings.TrimSpace(s)
	if IsEmpty(s) {
		return time.Time{}, Empty
	}
	for _, layout := range in {
		t, err := time.Parse(layout, s)
		if err != nil {
			continue
		}
		if !inRange(t) {
			return time.Time{}, Invalid
		}
		return t, Valid
	}
	return time.Time{}, Invalid
}

// inRange reports whether t can be stored: years 1 to 9999 in UTC, which both
// the canonical layout and PostgreSQL's TIMESTAMP can hold.
func inRange(t time.Time) bool {
	y := t.UTC().Year()
	return y >= 1 && y <= 9999
}

// Format returns t as a stored datetime: UTC, to the second. The fraction is
// dropped, not rounded, so an event never moves into the next second.
func Format(t time.Time) string {
	return t.UTC().Format(Canonical)
}

// Normalize reads s with the general layouts and returns the stored form. The
// string is empty unless the kind is Valid.
func Normalize(s string) (string, Kind) {
	t, kind := Parse(s)
	if kind != Valid {
		return "", kind
	}
	return Format(t), Valid
}

// IsCanonical reports whether s is already a stored datetime: exactly the
// canonical layout and a real date and time.
func IsCanonical(s string) bool {
	if len(s) != len(Canonical) {
		return false
	}
	t, err := time.Parse(Canonical, s)
	return err == nil && inRange(t)
}

// FromUnix returns the stored datetime for seconds since the Unix epoch, and
// false when the result is outside the range that can be stored.
func FromUnix(seconds int64) (string, bool) {
	t := time.Unix(seconds, 0).UTC()
	if !inRange(t) {
		return "", false
	}
	return t.Format(Canonical), true
}
