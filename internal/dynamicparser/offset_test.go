package dynamicparser

import "testing"

func TestNormalizeDatetime_Offsets(t *testing.T) {
	tests := []struct {
		in, want  string
		converted bool
	}{
		{"2024-01-15T04:50:00-05:00", "2024-01-15 09:50:00", true},
		{"2024-01-15T04:50:00.123456-05:00", "2024-01-15 09:50:00", true},
		{"2024-01-15T15:20:00+05:30", "2024-01-15 09:50:00", true},
		{"2024-01-15 04:50:00 -0500", "2024-01-15 09:50:00", true},
		{"2024-01-15T09:50:00.123456+00:00", "2024-01-15 09:50:00", false},
		{"2024-01-15T09:50:00Z", "2024-01-15 09:50:00", false},
		{"2024-01-15T09:50:00", "2024-01-15 09:50:00", false},
		{"2024-01-15 09:50:00", "2024-01-15 09:50:00", false},
		{"0000-00-00T00:00:00+00:00", "", false},
		{"Not set", "", false},
		// Text that is not a time comes back as written, for the import gate.
		{"garbage value that is long enough", "garbage value that is long enough", false},
		{"1706954400", "1706954400", false},
		{"02/03/2024 10:00:00", "02/03/2024 10:00:00", false},
		{"-", "", false},
	}
	for _, tc := range tests {
		got, converted := normalizeDatetime(tc.in)
		if got != tc.want || converted != tc.converted {
			t.Errorf("normalizeDatetime(%q) = %q, %v, want %q, %v", tc.in, got, converted, tc.want, tc.converted)
		}
	}
}

func TestRowToEvent_ConvertedDatetimeIsUTC(t *testing.T) {
	header := []string{"timezone", "datetime"}
	e := rowToEvent([]string{"America/New_York", "2024-01-15T04:50:00-05:00"}, buildColumnMap(header), header)
	if e.Datetime != "2024-01-15 09:50:00" || e.Timezone != "UTC" {
		t.Errorf("got %q %q, want 2024-01-15 09:50:00 UTC", e.Datetime, e.Timezone)
	}
	e = rowToEvent([]string{"EST", "2024-01-15 04:50:00"}, buildColumnMap(header), header)
	if e.Datetime != "2024-01-15 04:50:00" || e.Timezone != "EST" {
		t.Errorf("got %q %q, want the value and zone unchanged", e.Datetime, e.Timezone)
	}
}
