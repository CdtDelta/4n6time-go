package database

import (
	"database/sql/driver"
	"strings"

	"modernc.org/sqlite"

	"github.com/cdtdelta/4n6time/internal/query"
)

// SQLite's LIKE and lower() fold case for ASCII letters only, so a search
// for "müller" would miss "MÜLLER". This registers a lower() that knows
// Unicode. The query builder calls it only for search text that has letters
// outside ASCII; plain ASCII searches keep using the built-in LIKE.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction(query.UnicodeLowerFunc, 1,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			switch v := args[0].(type) {
			case string:
				return strings.ToLower(v), nil
			case []byte:
				return strings.ToLower(string(v)), nil
			default:
				// NULL and numbers pass through; LIKE compares numbers as text.
				return v, nil
			}
		})
}
