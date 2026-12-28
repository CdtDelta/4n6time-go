package timeparse

import "testing"

// TestNormalize is the list of what the general parser accepts and refuses.
// A new accepted form needs a line here.
func TestNormalize(t *testing.T) {
	cases := []struct {
		in   string
		want string
		kind Kind
	}{
		// Canonical and its near forms.
		{"2024-02-03 10:00:00", "2024-02-03 10:00:00", Valid},
		{"  2024-02-03 10:00:00\r", "2024-02-03 10:00:00", Valid},
		{"2024-02-03T10:00:00", "2024-02-03 10:00:00", Valid},
		{"2024-02-03 10:00:00.1234567", "2024-02-03 10:00:00", Valid},
		{"2024-02-03T10:00:00.999999", "2024-02-03 10:00:00", Valid},
		{"2024-02-29 23:59:59", "2024-02-29 23:59:59", Valid},
		{"1601-01-01 00:00:00", "1601-01-01 00:00:00", Valid},
		{"1969-12-31 23:59:59", "1969-12-31 23:59:59", Valid},

		// UTC markers.
		{"2024-02-03T10:00:00Z", "2024-02-03 10:00:00", Valid},
		{"2024-02-03 10:00:00Z", "2024-02-03 10:00:00", Valid},
		{"2024-02-03T10:00:00+00:00", "2024-02-03 10:00:00", Valid},
		{"2024-02-03T10:00:00.000000+00:00", "2024-02-03 10:00:00", Valid},
		{"2024-02-03 10:00:00 UTC", "2024-02-03 10:00:00", Valid},

		// Offsets are applied, never dropped.
		{"2024-02-03T10:00:00-05:00", "2024-02-03 15:00:00", Valid},
		{"2024-02-03 10:00:00 -05:00", "2024-02-03 15:00:00", Valid},
		{"2024-02-03 10:00:00+0530", "2024-02-03 04:30:00", Valid},
		{"2024-02-03T23:30:00.5-01:00", "2024-02-04 00:30:00", Valid},
		{"2024-01-01T00:00:00+02:00", "2023-12-31 22:00:00", Valid},

		// Empty markers.
		{"", "", Empty},
		{"   ", "", Empty},
		{"-", "", Empty},
		{"NA", "", Empty},
		{"Not a time", "", Empty},
		{"not set", "", Empty},
		{"Never", "", Empty},
		{"0000-00-00 00:00:00", "", Empty},
		{"0000-00-00T00:00:00+00:00", "", Empty},
		{"0001-01-01 00:00:00", "", Empty},
		{"0001-01-01 00:00:00.0000000", "", Empty},

		// Not a time: impossible dates, partial values, guesses.
		{"2024-13-45 99:99:99", "", Invalid},
		{"2024-02-30 10:00:00", "", Invalid},
		{"2023-02-29 10:00:00", "", Invalid},
		{"2024-02-03 25:00:00", "", Invalid},
		{"2024-02-03 10:60:00", "", Invalid},
		{"2024-02-03", "", Invalid},
		{"2024-02-03 10:00", "", Invalid},
		{"02/03/2024 10:00:00", "", Invalid},
		{"1706954400", "", Invalid},
		{"garbage value that is long enough", "", Invalid},
		{"2024-02-03 10:00:00 and more", "", Invalid},
		{"2024-02-03 10:00:00 EST", "", Invalid},
		{"0000-01-01 00:00:00", "", Invalid},
		{"12024-02-03 10:00:00", "", Invalid},
	}
	for _, c := range cases {
		got, kind := Normalize(c.in)
		if got != c.want || kind != c.kind {
			t.Errorf("Normalize(%q) = %q, %v; want %q, %v", c.in, got, kind, c.want, c.kind)
		}
	}
}

func TestIsCanonical(t *testing.T) {
	for in, want := range map[string]bool{
		"2024-02-03 10:00:00":   true,
		"1969-12-31 23:59:59":   true,
		"2024-02-03T10:00:00":   false,
		"2024-02-03 10:00:00.5": false,
		"2024-02-30 10:00:00":   false,
		"2024-13-45 99:99:99":   false,
		"0000-00-00 00:00:00":   false,
		"garbage value that ":   false,
		"":                      false,
		"2024-02-03 10:00:00Z":  false,
		"2024-2-3 10:00:00":     false,
		"2024-02-03 1:00:00":    false,
	} {
		if got := IsCanonical(in); got != want {
			t.Errorf("IsCanonical(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseInUsesOnlyGivenLayouts(t *testing.T) {
	slash := "01/02/2006 15:04:05 Z07:00"
	tm, kind := ParseIn("02/03/2024 10:00:00 -05:00", slash)
	if kind != Valid || Format(tm) != "2024-02-03 15:00:00" {
		t.Errorf("slash layout: got %q, %v", Format(tm), kind)
	}
	if _, kind := ParseIn("2024-02-03 10:00:00", slash); kind != Invalid {
		t.Errorf("a canonical value must not match a slash-only list, got %v", kind)
	}
	if _, kind := ParseIn("0001-01-01 00:00:00", slash); kind != Empty {
		t.Errorf("empty markers apply to every layout list, got %v", kind)
	}
}

func TestFromUnix(t *testing.T) {
	if got, ok := FromUnix(-86400); !ok || got != "1969-12-31 00:00:00" {
		t.Errorf("FromUnix(-86400) = %q, %v", got, ok)
	}
	if got, ok := FromUnix(1706954400); !ok || got != "2024-02-03 10:00:00" {
		t.Errorf("FromUnix(1706954400) = %q, %v", got, ok)
	}
	if _, ok := FromUnix(1 << 60); ok {
		t.Error("a value far outside year 9999 must be refused")
	}
}
