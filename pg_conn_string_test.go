package main

import (
	"net/url"
	"strings"
	"testing"
)

func TestPostgresConnString(t *testing.T) {
	got, err := postgresConnString("", "", "case1", "bob", "p@ss/w:rd", "")
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("parsing %q: %v", got, err)
	}
	if u.Hostname() != "localhost" || u.Port() != "5432" {
		t.Errorf("host %q port %q, want localhost 5432", u.Hostname(), u.Port())
	}
	if mode := u.Query().Get("sslmode"); mode != "prefer" {
		t.Errorf("default sslmode %q, want prefer", mode)
	}
	if pw, _ := u.User.Password(); pw != "p@ss/w:rd" {
		t.Errorf("password round trip gave %q", pw)
	}
	if u.Path != "/case1" {
		t.Errorf("path %q, want /case1", u.Path)
	}

	for _, mode := range []string{"disable", "prefer", "require", "verify-ca", "verify-full"} {
		got, err := postgresConnString("db.example", "5433", "c", "u", "p", mode)
		if err != nil {
			t.Errorf("mode %s: %v", mode, err)
			continue
		}
		if !strings.HasSuffix(got, "sslmode="+mode) {
			t.Errorf("mode %s: got %q", mode, got)
		}
	}

	// The mode goes into the connection string, so extra options must not ride in on it.
	for _, mode := range []string{"disable&sslrootcert=/tmp/x", "DISABLE", "allow", "require host=evil"} {
		if _, err := postgresConnString("h", "5432", "c", "u", "p", mode); err == nil {
			t.Errorf("mode %q was accepted", mode)
		}
	}

	got, err = postgresConnString("::1", "5432", "c", "u", "p", "disable")
	if err != nil {
		t.Fatalf("IPv6: %v", err)
	}
	if u, err := url.Parse(got); err != nil || u.Hostname() != "::1" || u.Port() != "5432" {
		t.Errorf("IPv6 host did not round trip: %q (%v)", got, err)
	}
}
