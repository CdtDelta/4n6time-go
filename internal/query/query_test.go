package query

import (
	"strings"
	"testing"
)

func TestSimplePredicate(t *testing.T) {
	p := Simple("source", Equal, "FILE")
	if p == nil {
		t.Fatal("expected non-nil predicate")
	}

	sql, args := p.WhereClause()
	if sql != "(source = ?)" {
		t.Errorf("expected '(source = ?)', got '%s'", sql)
	}
	if len(args) != 1 || args[0] != "FILE" {
		t.Errorf("expected args ['FILE'], got %v", args)
	}
}

func TestSimplePredicateInvalidField(t *testing.T) {
	p := Simple("DROP TABLE", Equal, "oops")
	if p != nil {
		t.Error("expected nil for invalid field name")
	}
}

func TestSimplePredicateInvalidOperator(t *testing.T) {
	p := Simple("source", "HACK", "value")
	if p != nil {
		t.Error("expected nil for invalid operator")
	}
}

func TestLikePredicate(t *testing.T) {
	p := Simple("desc", Like, "malware")
	sql, args := p.WhereClause()

	if want := `(desc LIKE ? ESCAPE '\')`; sql != want {
		t.Errorf("expected '%s', got '%s'", want, sql)
	}
	if len(args) != 1 || args[0] != "%malware%" {
		t.Errorf("expected args ['%%malware%%'], got %v", args)
	}
}

func TestNotLikePredicate(t *testing.T) {
	p := Simple("filename", NotLike, "tmp")
	sql, args := p.WhereClause()

	if want := `(filename NOT LIKE ? ESCAPE '\')`; sql != want {
		t.Errorf("expected '%s', got '%s'", want, sql)
	}
	if len(args) != 1 || args[0] != "%tmp%" {
		t.Errorf("expected args ['%%tmp%%'], got %v", args)
	}
}

func TestNotEqualPredicate(t *testing.T) {
	p := Simple("color", NotEqual, "RED")
	sql, args := p.WhereClause()

	if sql != "(color != ?)" {
		t.Errorf("expected '(color != ?)', got '%s'", sql)
	}
	if len(args) != 1 || args[0] != "RED" {
		t.Errorf("expected args ['RED'], got %v", args)
	}
}

func TestDateRangePredicate(t *testing.T) {
	p := DateRange("2025-01-01 00:00:00", "2025-06-30 23:59:59")
	sql, args := p.WhereClause()

	if sql != "(datetime BETWEEN datetime(?) AND datetime(?))" {
		t.Errorf("unexpected sql: %s", sql)
	}
	if len(args) != 2 {
		t.Fatalf("expected 2 args, got %d", len(args))
	}
	if args[0] != "2025-01-01 00:00:00" || args[1] != "2025-06-30 23:59:59" {
		t.Errorf("unexpected args: %v", args)
	}
}

func TestCombineAND(t *testing.T) {
	p1 := Simple("source", Equal, "FILE")
	p2 := Simple("host", Equal, "WORKSTATION1")

	combined := Combine([]*Predicate{p1, p2}, AND)
	sql, args := combined.WhereClause()

	if sql != "((source = ?) AND (host = ?))" {
		t.Errorf("unexpected sql: %s", sql)
	}
	if len(args) != 2 {
		t.Errorf("expected 2 args, got %d", len(args))
	}
}

func TestCombineOR(t *testing.T) {
	p1 := Simple("source", Equal, "FILE")
	p2 := Simple("source", Equal, "REG")

	combined := Combine([]*Predicate{p1, p2}, OR)
	sql, args := combined.WhereClause()

	if sql != "((source = ?) OR (source = ?))" {
		t.Errorf("unexpected sql: %s", sql)
	}
	if len(args) != 2 {
		t.Errorf("expected 2 args, got %d", len(args))
	}
}

func TestCombineThree(t *testing.T) {
	p1 := Simple("source", Equal, "FILE")
	p2 := Simple("host", Equal, "WS1")
	p3 := Simple("user", Equal, "admin")

	combined := Combine([]*Predicate{p1, p2, p3}, AND)
	sql, args := combined.WhereClause()

	// Should produce a left-leaning tree: ((p1 AND p2) AND p3)
	if !strings.Contains(sql, "AND") {
		t.Errorf("expected AND in sql: %s", sql)
	}
	if len(args) != 3 {
		t.Errorf("expected 3 args, got %d", len(args))
	}
}

func TestCombineSingle(t *testing.T) {
	p := Simple("source", Equal, "FILE")
	combined := Combine([]*Predicate{p}, AND)

	// Single predicate should just return itself
	sql, args := combined.WhereClause()
	if sql != "(source = ?)" {
		t.Errorf("expected simple predicate sql, got: %s", sql)
	}
	if len(args) != 1 {
		t.Errorf("expected 1 arg, got %d", len(args))
	}
}

func TestCombineEmpty(t *testing.T) {
	combined := Combine([]*Predicate{}, AND)
	if combined != nil {
		t.Error("expected nil for empty combine")
	}
}

func TestCombineSkipsNils(t *testing.T) {
	p := Simple("source", Equal, "FILE")
	combined := Combine([]*Predicate{nil, p, nil}, AND)

	sql, args := combined.WhereClause()
	if sql != "(source = ?)" {
		t.Errorf("expected simple predicate sql, got: %s", sql)
	}
	if len(args) != 1 {
		t.Errorf("expected 1 arg, got %d", len(args))
	}
}

func TestCombineAllNils(t *testing.T) {
	combined := Combine([]*Predicate{nil, nil}, AND)
	if combined != nil {
		t.Error("expected nil when all predicates are nil")
	}
}

func TestNilPredicateWhereClause(t *testing.T) {
	var p *Predicate
	sql, args := p.WhereClause()
	if sql != "" {
		t.Errorf("expected empty sql, got: %s", sql)
	}
	if args != nil {
		t.Errorf("expected nil args, got: %v", args)
	}
}

func TestPredicateFields(t *testing.T) {
	p1 := Simple("source", Equal, "FILE")
	p2 := DateRange("2025-01-01", "2025-12-31")
	p3 := Simple("source", Like, "REG") // duplicate field

	combined := Combine([]*Predicate{p1, p2, p3}, AND)
	fields := combined.Fields()

	// Should contain "source" and "datetime" (deduplicated)
	if len(fields) != 2 {
		t.Errorf("expected 2 fields, got %d: %v", len(fields), fields)
	}

	hasSource := false
	hasDatetime := false
	for _, f := range fields {
		if f == "source" {
			hasSource = true
		}
		if f == "datetime" {
			hasDatetime = true
		}
	}
	if !hasSource || !hasDatetime {
		t.Errorf("expected source and datetime, got: %v", fields)
	}
}

// --- Query builder tests ---

func TestQueryBuildNoPredicates(t *testing.T) {
	q := New(0)
	sql, args := q.Build()

	if !strings.HasPrefix(sql, "SELECT rowid,") {
		t.Errorf("expected SELECT rowid prefix, got: %s", sql)
	}
	if !strings.Contains(sql, "FROM log2timeline") {
		t.Errorf("expected FROM log2timeline, got: %s", sql)
	}
	if strings.Contains(sql, "WHERE") {
		t.Errorf("expected no WHERE clause, got: %s", sql)
	}
	if len(args) != 0 {
		t.Errorf("expected 0 args, got %d", len(args))
	}
}

func TestQueryBuildWithPredicate(t *testing.T) {
	q := New(0)
	q.AddPredicate(Simple("source", Equal, "FILE"))

	sql, args := q.Build()

	if !strings.Contains(sql, "WHERE (source = ?)") {
		t.Errorf("expected WHERE clause, got: %s", sql)
	}
	if len(args) != 1 || args[0] != "FILE" {
		t.Errorf("expected args ['FILE'], got %v", args)
	}
}

func TestQueryBuildWithOrderBy(t *testing.T) {
	q := New(0)
	q.OrderBy("datetime")

	sql, _ := q.Build()

	if !strings.Contains(sql, "ORDER BY datetime") {
		t.Errorf("expected ORDER BY datetime, got: %s", sql)
	}
}

func TestQueryOrderByInvalidField(t *testing.T) {
	q := New(0)
	err := q.OrderBy("DROP TABLE")
	if err == nil {
		t.Error("expected error for invalid order by field")
	}
}

func TestQueryOrderByRowid(t *testing.T) {
	q := New(0)
	err := q.OrderBy("rowid")
	if err != nil {
		t.Errorf("expected rowid to be valid, got error: %v", err)
	}
}

func TestQueryBuildWithPagination(t *testing.T) {
	q := New(1000)
	q.SetPage(1)

	sql, _ := q.Build()
	if !strings.Contains(sql, "LIMIT 1000 OFFSET 0") {
		t.Errorf("expected LIMIT 1000 OFFSET 0, got: %s", sql)
	}

	q.SetPage(3)
	sql, _ = q.Build()
	if !strings.Contains(sql, "LIMIT 1000 OFFSET 2000") {
		t.Errorf("expected LIMIT 1000 OFFSET 2000, got: %s", sql)
	}
}

func TestQuerySetPageIgnoresInvalid(t *testing.T) {
	q := New(100)
	q.SetPage(5)
	q.SetPage(0)  // should be ignored
	q.SetPage(-1) // should be ignored

	if q.PageNumber() != 5 {
		t.Errorf("expected page 5, got %d", q.PageNumber())
	}
}

func TestQueryBuildFull(t *testing.T) {
	q := New(1000)
	q.AddPredicate(Simple("source", Equal, "FILE"))
	q.AddPredicate(DateRange("2025-01-01", "2025-06-30"))
	q.SetLogic(AND)
	q.OrderBy("datetime")
	q.SetPage(2)

	sql, args := q.Build()

	if !strings.Contains(sql, "WHERE") {
		t.Errorf("expected WHERE, got: %s", sql)
	}
	if !strings.Contains(sql, "AND") {
		t.Errorf("expected AND, got: %s", sql)
	}
	if !strings.Contains(sql, "ORDER BY datetime") {
		t.Errorf("expected ORDER BY, got: %s", sql)
	}
	if !strings.Contains(sql, "LIMIT 1000 OFFSET 1000") {
		t.Errorf("expected LIMIT/OFFSET for page 2, got: %s", sql)
	}
	if len(args) != 3 {
		t.Errorf("expected 3 args, got %d: %v", len(args), args)
	}
}

func TestQueryBuildCount(t *testing.T) {
	q := New(1000)
	q.AddPredicate(Simple("host", Equal, "WS1"))

	sql, args := q.BuildCount()

	if !strings.HasPrefix(sql, "SELECT COUNT(rowid) FROM log2timeline") {
		t.Errorf("expected COUNT query, got: %s", sql)
	}
	if !strings.Contains(sql, "WHERE (host = ?)") {
		t.Errorf("expected WHERE clause, got: %s", sql)
	}
	if len(args) != 1 {
		t.Errorf("expected 1 arg, got %d", len(args))
	}
}

func TestQueryPredicateFields(t *testing.T) {
	q := New(0)
	q.AddPredicate(Simple("source", Equal, "FILE"))
	q.AddPredicate(Simple("host", Like, "WS"))
	q.AddPredicate(Simple("source", NotEqual, "EVT")) // duplicate field

	fields := q.PredicateFields()

	if len(fields) != 2 {
		t.Errorf("expected 2 unique fields, got %d: %v", len(fields), fields)
	}
}

func TestQueryRemovePredicate(t *testing.T) {
	q := New(0)
	p1 := Simple("source", Equal, "FILE")
	p2 := Simple("host", Equal, "WS1")

	q.AddPredicate(p1)
	q.AddPredicate(p2)
	q.RemovePredicate(p1)

	sql, args := q.Build()
	if !strings.Contains(sql, "host") {
		t.Errorf("expected host predicate to remain, got: %s", sql)
	}
	if strings.Contains(sql, "AND") {
		t.Errorf("expected no AND after removing predicate, got: %s", sql)
	}
	if len(args) != 1 {
		t.Errorf("expected 1 arg, got %d", len(args))
	}
}

func TestQueryClearPredicates(t *testing.T) {
	q := New(0)
	q.AddPredicate(Simple("source", Equal, "FILE"))
	q.AddPredicate(Simple("host", Equal, "WS1"))
	q.ClearPredicates()

	sql, args := q.Build()
	if strings.Contains(sql, "WHERE") {
		t.Errorf("expected no WHERE after clear, got: %s", sql)
	}
	if len(args) != 0 {
		t.Errorf("expected 0 args, got %d", len(args))
	}
}

func TestQueryORLogic(t *testing.T) {
	q := New(0)
	q.SetLogic(OR)
	q.AddPredicate(Simple("source", Equal, "FILE"))
	q.AddPredicate(Simple("source", Equal, "REG"))

	sql, _ := q.Build()
	if !strings.Contains(sql, "OR") {
		t.Errorf("expected OR logic, got: %s", sql)
	}
}

// --- RawQuery tests ---

func TestRawQueryBuild(t *testing.T) {
	rq := NewRaw(1000, "source = 'FILE' AND host = 'WS1'")
	rq.OrderBy("datetime")
	rq.SetPage(1)

	sql, args := rq.Build()

	if !strings.Contains(sql, "WHERE source = 'FILE' AND host = 'WS1'") {
		t.Errorf("expected raw WHERE clause, got: %s", sql)
	}
	if !strings.Contains(sql, "ORDER BY datetime") {
		t.Errorf("expected ORDER BY, got: %s", sql)
	}
	if !strings.Contains(sql, "LIMIT 1000 OFFSET 0") {
		t.Errorf("expected LIMIT/OFFSET, got: %s", sql)
	}
	if args != nil {
		t.Errorf("expected nil args for raw query, got: %v", args)
	}
}

func TestRawQueryEmpty(t *testing.T) {
	rq := NewRaw(0, "")
	sql, _ := rq.Build()

	if strings.Contains(sql, "WHERE") {
		t.Errorf("expected no WHERE for empty raw query, got: %s", sql)
	}
}

func TestRawQuerySetRawWhere(t *testing.T) {
	rq := NewRaw(0, "source = 'FILE'")
	rq.SetRawWhere("host = 'WS2'")

	sql, _ := rq.Build()
	if !strings.Contains(sql, "host = 'WS2'") {
		t.Errorf("expected updated WHERE, got: %s", sql)
	}
}

func TestValidateRawWhere(t *testing.T) {
	tests := []struct {
		name    string
		where   string
		wantErr string // substring of the expected error; "" means valid
	}{
		{"plain clause", "source = 'FILE' AND host = 'WS1'", ""},
		{"semicolon inside literal", "desc = 'a;b'", ""},
		{"escaped quote", "desc = 'it''s here'", ""},
		{"escaped quote then semicolon in literal", "desc = 'it''s;here'", ""},
		{"double dash inside literal", "desc = 'a--b'", ""},
		{"block comment opener inside literal", "desc = 'a/*b'", ""},
		{"bare semicolon", "1=1; DROP TABLE log2timeline", "semicolons are not permitted"},
		{"line comment quote bypass", "1=1 --'\n; DROP TABLE log2timeline; --", "comments are not permitted"},
		{"block comment quote bypass", "1=1 /* ' */ ; DROP TABLE log2timeline", "comments are not permitted"},
		{"trailing line comment", "source = 'FILE' --", "comments are not permitted"},
		{"semicolon after escaped quote closes literal", "desc = 'it''s'; DROP TABLE log2timeline", "semicolons are not permitted"},
		// A single quote inside a double-quoted name must not open a literal.
		{"single quote in double-quoted name", `"x'" = 'q' OR 1=1; DELETE FROM log2timeline; --'`, "semicolons are not permitted"},
		{"single quote in backtick name", "`x'` = 'q' OR 1=1; DELETE FROM log2timeline; --'", "semicolons are not permitted"},
		{"single quote in bracket name", "[x'] = 'q' OR 1=1; DELETE FROM log2timeline; --'", "semicolons are not permitted"},
		{"semicolon inside double-quoted name", `"a;b" = 1`, ""},
		{"escaped double quote in name", `"a""b;c" = 1`, ""},
		{"double-quoted reserved word", `"desc" LIKE '%x%' AND "user" = 'bob'`, ""},
		{"unclosed single quote", "desc = 'abc", "unclosed ' quote"},
		{"unclosed double quote", `"desc = 1`, `unclosed " quote`},
		{"unclosed bracket", "[desc = 1", "unclosed ["},
		{"NUL", "1=1\x00", "NUL characters"},
		{"balanced parentheses", "(host = 'a' OR host = 'b') AND (source = 'FILE')", ""},
		{"parenthesis inside literal", "desc = 'a)b(' AND host = 'a'", ""},
		{"close before open", "1=1) OR (1=1", "unbalanced parentheses"},
		{"unclosed parenthesis", "(host = 'a'", "unbalanced parentheses"},
		{"backslash path in literal", `filename LIKE '%C:\Users\bob%'`, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateRawWhere(tt.where)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateRawWhere(%q) = %v, want nil", tt.where, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateRawWhere(%q) = nil, want error containing %q", tt.where, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateRawWhere(%q) = %q, want error containing %q", tt.where, err.Error(), tt.wantErr)
			}
		})
	}
}

// Text a user types matches only itself: the LIKE wildcards are escaped.
func TestLikePatternEscapesWildcards(t *testing.T) {
	cases := []struct {
		in, want string
		fold     bool
	}{
		{"malware", "%malware%", false},
		{"100%", `%100\%%`, false},
		{"a_b", `%a\_b%`, false},
		{`C:\Temp`, `%C:\\Temp%`, false},
		{"MÜLLER", "%müller%", true},
	}
	for _, c := range cases {
		got, fold := LikePattern(c.in)
		if got != c.want || fold != c.fold {
			t.Errorf("LikePattern(%q) = %q, %v; want %q, %v", c.in, got, fold, c.want, c.fold)
		}
	}
}

// A pattern with letters outside ASCII goes through the Unicode lower function
// on SQLite, whose LIKE folds case for ASCII only.
func TestLikePredicateFoldsNonASCII(t *testing.T) {
	sql, args := Simple("desc", Like, "Müller").WhereClause()
	if want := `(fn_lower(desc) LIKE ? ESCAPE '\')`; sql != want {
		t.Errorf("sql = %s, want %s", sql, want)
	}
	if len(args) != 1 || args[0] != "%müller%" {
		t.Errorf("args = %v", args)
	}
}

// A raw query's tab base is the same predicate SQL a simple query uses, ANDed
// in front of the raw clause, in every statement the query builds.
func TestRawQueryBase(t *testing.T) {
	rq := NewRaw(0, "source = 'FILE' OR source = 'REG'")
	rq.SetBase(Simple("host", Like, "ws"))
	want := `(host LIKE ? ESCAPE '\') AND (source = 'FILE' OR source = 'REG')`
	where, args := rq.BuildWhere()
	if where != want || len(args) != 1 || args[0] != "%ws%" {
		t.Errorf("BuildWhere = %q %v, want %q", where, args, want)
	}
	for name, build := range map[string]func() (string, []interface{}){
		"Build": rq.Build, "BuildCount": rq.BuildCount, "BuildCombined": rq.BuildCombined, "BuildNotesCount": rq.BuildNotesCount,
	} {
		sql, args := build()
		if !strings.Contains(sql, " WHERE "+want) || len(args) != 1 {
			t.Errorf("%s = %q %v", name, sql, args)
		}
	}
}
