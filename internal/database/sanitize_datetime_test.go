package database

import "testing"

func TestPGSanitizeDatetime(t *testing.T) {
	tests := []struct {
		in   string
		want interface{}
	}{
		{"2024-02-29 04:50:00", "2024-02-29 04:50:00"},
		{"2024-01-15T04:50:00.123456Z", "2024-01-15T04:50:00.123456"},
		{"2024-01-15 23:59:60", "2024-01-15 23:59:60"},
		{"2024-01-15 24:00:00", "2024-01-15 24:00:00"},
		{"2024-02-31 04:50:00", nil},
		{"2024-13-01 04:50:00", nil},
		{"2024-01-15 25:00:00", nil},
		{"0000-00-00 00:00:00", nil},
		{"Not a time", nil},
		{"", nil},
	}
	for _, tc := range tests {
		if got := pgSanitizeDatetime(tc.in); got != tc.want {
			t.Errorf("pgSanitizeDatetime(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
