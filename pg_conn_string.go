package main

import (
	"fmt"
	"net"
	"net/url"
)

// defaultSSLMode is used when the caller names no SSL mode. "prefer" encrypts
// the connection whenever the server offers TLS and still connects to a
// server that does not, so it works wherever "disable" did. It does not check
// the server's certificate; "verify-full" does.
const defaultSSLMode = "prefer"

// postgresSSLModes are the libpq sslmode values the app accepts. The value
// goes into the connection string, so anything else is refused, not passed on.
var postgresSSLModes = map[string]bool{
	"disable":     true,
	"prefer":      true,
	"require":     true,
	"verify-ca":   true,
	"verify-full": true,
}

// postgresConnString builds the connection URL for every PostgreSQL action
// (connect, create, push, and the push target checks), with the same defaults
// and percent-encoding for each. Host defaults to localhost, port to 5432 and
// sslMode to defaultSSLMode.
func postgresConnString(host, port, dbName, user, password, sslMode string) (string, error) {
	if host == "" {
		host = "localhost"
	}
	if port == "" {
		port = "5432"
	}
	if sslMode == "" {
		sslMode = defaultSSLMode
	}
	if !postgresSSLModes[sslMode] {
		return "", fmt.Errorf("invalid SSL mode %q", sslMode)
	}
	q := url.Values{}
	q.Set("sslmode", sslMode)
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(host, port),
		Path:     dbName,
		RawQuery: q.Encode(),
	}
	return u.String(), nil
}
