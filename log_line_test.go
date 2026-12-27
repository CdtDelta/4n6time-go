package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogLine(t *testing.T) {
	cases := map[string]string{
		"plain message": "plain message",
		"tab\tstays":    "tab\tstays",
		"name\n2024-01-01 00:00:00 [INFO] forged": `name\n2024-01-01 00:00:00 [INFO] forged`,
		"cr\rlf\r\nend":                `cr\rlf\r\nend`,
		"sep\u2028para\u2029nel\u0085": `sep\u2028para\u2029nel\u0085`,
	}
	for in, want := range cases {
		if got := logLine(in); got != want {
			t.Errorf("logLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestLogWriteOneLinePerEntry writes a message with a forged entry inside it
// and checks the file still holds one line.
func TestLogWriteOneLinePerEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("creating log: %v", err)
	}
	app := &App{logEnabled: true, logFile: f}
	app.logInfo("Imported evil.csv\n2024-01-01 00:00:00 [INFO] Export CSV: 0 events")
	f.Close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading log: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("log has %d lines, want 1:\n%s", len(lines), data)
	}
	if !strings.Contains(lines[0], `evil.csv\n2024-01-01`) {
		t.Errorf("line break was not escaped: %q", lines[0])
	}
}
