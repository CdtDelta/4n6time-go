package query

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/cdtdelta/4n6time/internal/model"
)

// Logic determines how multiple predicates are combined.
type Logic int

const (
	AND Logic = iota
	OR
)

// Operator represents a SQL comparison operator.
type Operator string

const (
	Equal          Operator = "="
	NotEqual       Operator = "!="
	Like           Operator = "LIKE"
	NotLike        Operator = "NOT LIKE"
	GreaterOrEqual Operator = ">="
	LessOrEqual    Operator = "<="
)

// validOperators is the set of allowed operators for validation.
var validOperators = map[Operator]bool{
	Equal: true, NotEqual: true, Like: true, NotLike: true,
	GreaterOrEqual: true, LessOrEqual: true,
}

// Predicate represents a single filter condition or a composite of conditions.
// Predicates use parameterized values to prevent SQL injection.
type Predicate struct {
	kind  predicateKind
	field string
	op    Operator
	value string
	// arg, when set, is bound as the parameter value instead of value. Typed
	// predicates (SimpleInt) use it so integer columns compare as numbers.
	arg   interface{}
	date1 string
	date2 string
	left  *Predicate
	right *Predicate
	logic Logic
	// fields are the columns of a predAnyLike.
	fields []string
}

type predicateKind int

const (
	predNone predicateKind = iota
	predSimple
	predDate
	predComposite
	predAnyLike
)

// AnyLike creates a predicate that is true when value occurs in at least one
// of fields, ignoring case: what ORing a Like per field gives, as one
// expression over the fields joined together. A keyword search over fourteen
// columns ran fourteen pattern matches on every row; joined, it runs one
// (5,000,000 events, a word that matches two of them: 7.4 s to 5.2 s on
// SQLite and 9.3 s to 3.1 s on PostgreSQL). Invalid field names are dropped;
// with none left it returns nil.
func AnyLike(fields []string, value string) *Predicate {
	valid := make([]string, 0, len(fields))
	for _, f := range fields {
		if isValidField(f) {
			valid = append(valid, f)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	if len(valid) == 1 {
		return Simple(valid[0], Like, value)
	}
	return &Predicate{kind: predAnyLike, fields: valid, value: value}
}

// Simple creates a predicate that compares a field to a value.
// Returns nil if the field name is invalid or the operator is unrecognized.
func Simple(field string, op Operator, value string) *Predicate {
	if !isValidField(field) || !validOperators[op] {
		return nil
	}
	return &Predicate{
		kind:  predSimple,
		field: field,
		op:    op,
		value: value,
	}
}

// SimpleInt creates an equality or inequality predicate whose parameter is bound
// as an integer, for integer columns such as import_id. Other operators, and
// unknown fields, return nil.
func SimpleInt(field string, op Operator, value int64) *Predicate {
	if !isValidField(field) || (op != Equal && op != NotEqual) {
		return nil
	}
	return &Predicate{
		kind:  predSimple,
		field: field,
		op:    op,
		arg:   value,
	}
}

// DateRange creates a predicate filtering events between two datetimes (inclusive).
func DateRange(date1, date2 string) *Predicate {
	return &Predicate{
		kind:  predDate,
		date1: date1,
		date2: date2,
	}
}

// Combine joins multiple predicates with the given logic (AND or OR).
// Returns nil for an empty slice. Returns the single predicate if only one is given.
// Nil predicates in the slice are skipped.
func Combine(preds []*Predicate, logic Logic) *Predicate {
	// Filter out nils
	filtered := make([]*Predicate, 0, len(preds))
	for _, p := range preds {
		if p != nil {
			filtered = append(filtered, p)
		}
	}

	if len(filtered) == 0 {
		return nil
	}
	if len(filtered) == 1 {
		return filtered[0]
	}

	// Build a right-leaning tree, matching the original Python behavior
	result := &Predicate{
		kind:  predComposite,
		left:  filtered[0],
		right: filtered[1],
		logic: logic,
	}

	for i := 2; i < len(filtered); i++ {
		result = &Predicate{
			kind:  predComposite,
			left:  result,
			right: filtered[i],
			logic: logic,
		}
	}

	return result
}

// WhereClause returns the SQL WHERE fragment and its parameter values
// using the default dialect (SQLite).
// For example: "(source = ?)", []interface{}{"FILE"}
func (p *Predicate) WhereClause() (string, []interface{}) {
	sql, args, _ := p.whereClauseWithDialect(DefaultDialect, 1)
	return sql, args
}

// WhereClauseFor returns the SQL WHERE fragment and its parameter values for
// dialect d, with placeholders numbered from 1.
func (p *Predicate) WhereClauseFor(d QueryDialect) (string, []interface{}) {
	sql, args, _ := p.whereClauseWithDialect(d, 1)
	return sql, args
}

// whereClauseWithDialect generates the WHERE fragment using the specified dialect.
// startIdx is the 1-based parameter index for numbered placeholder styles.
// Returns the SQL fragment, parameter values, and the next available parameter index.
func (p *Predicate) whereClauseWithDialect(d QueryDialect, startIdx int) (string, []interface{}, int) {
	if p == nil {
		return "", nil, startIdx
	}

	switch p.kind {
	case predNone:
		return "", nil, startIdx

	case predSimple:
		placeholder := d.Placeholder(startIdx)
		quotedField := d.QuoteColumn(p.field)
		if p.arg != nil {
			return fmt.Sprintf("(%s %s %s)", quotedField, p.op, placeholder),
				[]interface{}{p.arg}, startIdx + 1
		}
		if p.op == Like || p.op == NotLike {
			pattern, fold := LikePattern(p.value)
			return "(" + d.LikeSQL(p.field, p.op == NotLike, placeholder, fold) + ")",
				[]interface{}{pattern}, startIdx + 1
		}
		return fmt.Sprintf("(%s %s %s)", quotedField, p.op, placeholder),
			[]interface{}{p.value}, startIdx + 1

	case predAnyLike:
		pattern, fold := LikePattern(p.value)
		return "(" + d.AnyLikeSQL(p.fields, d.Placeholder(startIdx), fold) + ")",
			[]interface{}{pattern}, startIdx + 1

	case predDate:
		return d.DateBetweenSQL(startIdx, startIdx+1),
			[]interface{}{p.date1, p.date2}, startIdx + 2

	case predComposite:
		leftSQL, leftArgs, nextIdx := p.left.whereClauseWithDialect(d, startIdx)
		rightSQL, rightArgs, nextIdx2 := p.right.whereClauseWithDialect(d, nextIdx)

		if leftSQL == "" && rightSQL == "" {
			return "", nil, nextIdx2
		}
		if leftSQL == "" {
			return rightSQL, rightArgs, nextIdx2
		}
		if rightSQL == "" {
			return leftSQL, leftArgs, nextIdx
		}

		logicStr := "AND"
		if p.logic == OR {
			logicStr = "OR"
		}

		sql := fmt.Sprintf("(%s %s %s)", leftSQL, logicStr, rightSQL)
		args := append(leftArgs, rightArgs...)
		return sql, args, nextIdx2

	default:
		return "", nil, startIdx
	}
}

// LikeEscape is the escape character every generated LIKE uses.
const LikeEscape = `\`

// UnicodeLowerFunc is the SQL function the SQLite dialect calls to lower-case
// text beyond ASCII. The database package registers it with the driver.
const UnicodeLowerFunc = "fn_lower"

// LikePattern turns text a user typed into a "contains" LIKE pattern. The
// wildcards % and _ and the escape character are escaped, so the text matches
// only itself: "100%" does not match "1000 done".
//
// fold reports that the text has letters outside ASCII. SQLite's LIKE ignores
// case for ASCII only, so the dialect then lower-cases the column with
// UnicodeLowerFunc, and the pattern comes back lower-cased to match.
func LikePattern(text string) (pattern string, fold bool) {
	for _, r := range text {
		if r > unicode.MaxASCII {
			fold = true
			break
		}
	}
	if fold {
		text = strings.ToLower(text)
	}
	r := strings.NewReplacer(LikeEscape, LikeEscape+LikeEscape, "%", LikeEscape+"%", "_", LikeEscape+"_")
	return "%" + r.Replace(text) + "%", fold
}

// IsTextField reports whether a log2timeline column holds text. The others
// (the integer columns and datetime) need a cast before PostgreSQL will
// compare them with LIKE.
func IsTextField(field string) bool {
	return !integerFields[field] && field != "datetime"
}

// Fields returns the list of field names referenced by this predicate tree.
func (p *Predicate) Fields() []string {
	if p == nil {
		return nil
	}

	switch p.kind {
	case predNone:
		return nil
	case predSimple:
		return []string{p.field}
	case predAnyLike:
		return append([]string(nil), p.fields...)
	case predDate:
		return []string{"datetime"}
	case predComposite:
		seen := make(map[string]bool)
		var result []string
		for _, f := range p.left.Fields() {
			if !seen[f] {
				seen[f] = true
				result = append(result, f)
			}
		}
		for _, f := range p.right.Fields() {
			if !seen[f] {
				seen[f] = true
				result = append(result, f)
			}
		}
		return result
	default:
		return nil
	}
}

// Query builds a full SELECT statement from predicates, ordering, and pagination.
type Query struct {
	predicates []*Predicate
	// base is the tab base query. It is ANDed with the whole filter set, so it
	// applies regardless of the filters' AND/OR logic.
	base *Predicate
	// constraints are ANDed with the base and the filter group, outside the
	// group's logic. Keyword search, bookmark-only, and the date range go here
	// so an OR filter group can never widen them.
	constraints []*Predicate
	logic       Logic
	orderBy     string
	pageSize    int
	page        int
	dialect     QueryDialect
}

// New creates a new Query with the given page size.
// Pass 0 for no pagination.
func New(pageSize int) *Query {
	return &Query{
		logic:    AND,
		pageSize: pageSize,
		page:     1,
		dialect:  DefaultDialect,
	}
}

// SetDialect sets the SQL dialect used for query generation.
func (q *Query) SetDialect(d QueryDialect) {
	q.dialect = d
}

// SetLogic sets how top-level predicates are combined (AND or OR).
func (q *Query) SetLogic(logic Logic) {
	q.logic = logic
}

// AddPredicate appends a predicate to the query. Nil predicates are ignored.
// SetBase sets the tab base predicate. nil clears it.
func (q *Query) SetBase(p *Predicate) {
	q.base = p
}

// AddConstraint appends a predicate that is ANDed with the base and the whole
// filter group, regardless of the group's logic. Nil predicates are ignored.
func (q *Query) AddConstraint(p *Predicate) {
	if p != nil {
		q.constraints = append(q.constraints, p)
	}
}

// wherePredicate returns the full WHERE predicate: the base, the filters
// combined with the query's logic, and each constraint, all ANDed. It returns
// nil when there is nothing to filter on.
func (q *Query) wherePredicate() *Predicate {
	parts := []*Predicate{q.base, Combine(q.predicates, q.logic)}
	parts = append(parts, q.constraints...)
	return Combine(parts, AND)
}

// BuildWhere returns the WHERE predicate (without the WHERE keyword) and its
// arguments, numbered from 1: the base, the filter group, and the constraints,
// exactly as Build, BuildCombined, and the counts apply them. It returns an
// empty string when there is nothing to filter on.
func (q *Query) BuildWhere() (string, []interface{}) {
	where, args := q.whereSQL()
	return strings.TrimPrefix(where, " WHERE "), args
}

// whereSQL renders " WHERE <predicate>" and its arguments.
// It returns an empty string when there is nothing to filter on.
func (q *Query) whereSQL() (string, []interface{}) {
	combined := q.wherePredicate()
	if combined == nil {
		return "", nil
	}
	sql, args, _ := combined.whereClauseWithDialect(q.dialect, 1)
	if sql == "" {
		return "", nil
	}
	return " WHERE " + sql, args
}

// orderSQL renders ORDER BY, or nothing when the query is unordered.
//
// Rows with no value in the order column (events with no time) come last on
// both databases; left alone, SQLite puts NULL first and PostgreSQL last. The
// row id breaks ties, so rows that share a timestamp keep one order from page
// to page instead of whatever order the database happens to return. desc is
// the exact reverse, for reading a page from the far end of an index.
func (q *Query) orderSQL(desc bool) string {
	if q.orderBy == "" {
		return ""
	}
	return q.orderSQLOn(q.dialect.QuoteColumn(q.orderBy), desc)
}

// orderSQLOn is orderSQL with the order column's expression given.
func (q *Query) orderSQLOn(col string, desc bool) string {
	id := q.dialect.IDColumn()
	if desc {
		return " ORDER BY " + col + " DESC NULLS FIRST, " + id + " DESC"
	}
	return " ORDER BY " + col + " ASC NULLS LAST, " + id + " ASC"
}

// Ordered reports whether the query has an ORDER BY.
func (q *Query) Ordered() bool { return q.orderBy != "" }

// BuildPageWindow generates the grid's page query: a slice of the evidence,
// limit rows from offset in the query's order, together with every examiner
// note that matches, all sorted in that order.
//
// A page over CombinedSource makes the database sort all the evidence, since
// no index covers a UNION. Here the evidence slice comes straight off the
// order column's index and only the slice and the notes, a few rows, are
// sorted. The caller works out which slice it needs and where the notes fall
// (see the grid pager in the app). With desc the slice is counted from the
// far end, so a page near the end of a large timeline does not walk the whole
// index; the result is still sorted ascending.
func (q *Query) BuildPageWindow(limit, offset int, desc bool) (string, []interface{}) {
	where, args := q.whereSQL()
	return q.pageWindowSQL(where, args, limit, offset, desc)
}

func (q *Query) pageWindowSQL(where string, args []interface{}, limit, offset int, desc bool) (string, []interface{}) {
	return q.pageWindowSQLOrdered(where, args, q.orderSQL(desc), limit, offset)
}

// unindexedSorter is implemented by a dialect whose database reads rows in
// index order when asked to sort by an indexed column, and can be told not to.
type unindexedSorter interface {
	// UnindexedSortColumn returns an expression with the value of the field
	// that sorts the same way and that the database will not use the field's
	// index to sort by. ok is false when the dialect has none for the field.
	UnindexedSortColumn(field string) (expr string, ok bool)
}

// BuildSortedPageWindow is BuildPageWindow for a WHERE that matches few rows.
// ok is false when the query has no WHERE or no order, or the dialect has no
// use for it, and the caller uses BuildPageWindow.
//
// BuildPageWindow reads the evidence in the order column's index order and
// stops when the slice is full. When few rows match, that walk covers most of
// the index before it finds them, looking each row up in the table as it
// goes. Here the database finds the matching rows by whatever is cheapest for
// the WHERE, usually one pass over the table, and sorts only those: 7.9 s to
// 1.9 s for a first page of 1,000 from 2,187 matches in 5,000,000 events on
// SQLite. PostgreSQL picks between the two by its estimate of how many rows
// match, and for a keyword it has nothing to estimate from, so it is told
// too: a first page of 196 matches in 7,800,000 events took 20 s by the
// index. The rows and their order are the same.
func (q *Query) BuildSortedPageWindow(limit, offset int, desc bool) (string, []interface{}, bool) {
	where, args := q.whereSQL()
	return q.sortedPageWindowSQL(where, args, limit, offset, desc)
}

func (q *Query) sortedPageWindowSQL(where string, args []interface{}, limit, offset int, desc bool) (string, []interface{}, bool) {
	s, ok := q.dialect.(unindexedSorter)
	if !ok || where == "" || q.orderBy == "" {
		return "", nil, false
	}
	col, ok := s.UnindexedSortColumn(q.orderBy)
	if !ok {
		return "", nil, false
	}
	order := q.orderSQLOn(col, desc)
	sql, args := q.pageWindowSQLOrdered(where, args, order, limit, offset)
	return sql, args, true
}

func (q *Query) pageWindowSQLOrdered(where string, args []interface{}, evidenceOrder string, limit, offset int) (string, []interface{}) {
	list := selectList(q.dialect)
	evidence := fmt.Sprintf("SELECT %s FROM log2timeline%s%s LIMIT %d OFFSET %d", list, where, evidenceOrder, limit, offset)
	sql := "SELECT " + list + " FROM (SELECT * FROM (" + evidence + ") AS evidence_page UNION ALL SELECT * FROM " +
		NotesSource(q.dialect) + where + ") AS log2timeline" + q.orderSQL(false)
	// The WHERE appears twice. Numbered placeholders ($1) are shared by both
	// copies; positional ones (?) need the arguments once per copy.
	if len(args) > 0 && q.dialect.Placeholder(1) == q.dialect.Placeholder(2) {
		args = append(append([]interface{}{}, args...), args...)
	}
	return sql, args
}

// BuildDeepPageWindow is BuildPageWindow for a page far into an unfiltered
// timeline on PostgreSQL. ok is false when the query has a WHERE or is not
// ordered by datetime, and the caller uses BuildPageWindow.
//
// OFFSET makes PostgreSQL visit the table row of everything it skips, which
// is what a middle page of a large timeline spent its time on. Here the skip
// is done in the datetime index alone: one index-only scan finds the datetime
// at the offset, a second counts the rows before that datetime, and the page
// is then read from that datetime on, skipping only the rows that share it.
//
// When the offset lands among the events with no time, the boundary is NULL
// and the evidence slice comes back empty (GREATEST keeps the OFFSET, which
// has no meaning then, from going negative); the caller sees fewer rows than it
// asked for and runs BuildPageWindow instead.
func (q *Query) BuildDeepPageWindow(limit, offset int, desc bool) (string, []interface{}, bool) {
	where, _ := q.whereSQL()
	if where != "" || q.orderBy != "datetime" {
		return "", nil, false
	}
	col, id := q.dialect.QuoteColumn(q.orderBy), q.dialect.IDColumn()
	list := selectList(q.dialect)
	var evidence string
	if desc {
		evidence = fmt.Sprintf("WITH page_start AS MATERIALIZED (SELECT %[1]s AS d FROM log2timeline ORDER BY %[1]s DESC NULLS FIRST LIMIT 1 OFFSET %[4]d) "+
			"SELECT %[2]s FROM log2timeline WHERE %[1]s <= (SELECT d FROM page_start) ORDER BY %[1]s DESC NULLS FIRST, %[3]s DESC LIMIT %[5]d "+
			"OFFSET GREATEST(0, %[4]d - (SELECT COUNT(*) FROM log2timeline WHERE %[1]s > (SELECT d FROM page_start)) - (SELECT COUNT(*) FROM log2timeline WHERE %[1]s IS NULL))",
			col, list, id, offset, limit)
	} else {
		evidence = fmt.Sprintf("WITH page_start AS MATERIALIZED (SELECT %[1]s AS d FROM log2timeline ORDER BY %[1]s ASC NULLS LAST LIMIT 1 OFFSET %[4]d) "+
			"SELECT %[2]s FROM log2timeline WHERE %[1]s >= (SELECT d FROM page_start) ORDER BY %[1]s ASC NULLS LAST, %[3]s ASC LIMIT %[5]d "+
			"OFFSET GREATEST(0, %[4]d - (SELECT COUNT(*) FROM log2timeline WHERE %[1]s < (SELECT d FROM page_start)))",
			col, list, id, offset, limit)
	}
	sql := "SELECT " + list + " FROM (SELECT * FROM (" + evidence + ") AS evidence_page UNION ALL SELECT * FROM " +
		NotesSource(q.dialect) + ") AS log2timeline" + q.orderSQL(false)
	return sql, nil, true
}

// tailSQL renders ORDER BY and LIMIT/OFFSET.
func (q *Query) tailSQL() string {
	sql := q.orderSQL(false)
	if q.pageSize > 0 {
		offset := q.pageSize * (q.page - 1)
		sql += fmt.Sprintf(" LIMIT %d OFFSET %d", q.pageSize, offset)
	}
	return sql
}

// BuildCombined generates the SELECT over evidence and projected examiner
// notes (see CombinedSource), with the WHERE applied once, outside the UNION.
func (q *Query) BuildCombined() (string, []interface{}) {
	where, args := q.whereSQL()
	return "SELECT " + selectList(q.dialect) + " FROM " + CombinedSource(q.dialect) + where + q.tailSQL(), args
}

// BuildNotesCount generates a COUNT over the projected examiner notes with the
// same WHERE and arguments as BuildCount. The caller adds the two counts, so
// the evidence count keeps any covering index a count over the UNION would lose.
func (q *Query) BuildNotesCount() (string, []interface{}) {
	where, args := q.whereSQL()
	return "SELECT COUNT(*) FROM " + NotesSource(q.dialect) + where, args
}

func (q *Query) AddPredicate(p *Predicate) {
	if p != nil {
		q.predicates = append(q.predicates, p)
	}
}

// RemovePredicate removes the first occurrence of a predicate from the query.
func (q *Query) RemovePredicate(p *Predicate) {
	for i, pred := range q.predicates {
		if pred == p {
			q.predicates = append(q.predicates[:i], q.predicates[i+1:]...)
			return
		}
	}
}

// ClearPredicates removes all predicates from the query.
func (q *Query) ClearPredicates() {
	q.predicates = nil
}

// OrderBy sets the column to sort results by.
// Pass an empty string to clear ordering.
// Returns an error if the field name is not valid.
func (q *Query) OrderBy(field string) error {
	if field == "" {
		q.orderBy = ""
		return nil
	}
	if !isValidField(field) && field != q.dialect.IDColumn() {
		return fmt.Errorf("invalid order by field: %s", field)
	}
	q.orderBy = field
	return nil
}

// SetPage sets the current page number (1-based).
func (q *Query) SetPage(page int) {
	if page >= 1 {
		q.page = page
	}
}

// PageNumber returns the current page number (1-based).
func (q *Query) PageNumber() int {
	return q.page
}

// Build generates the full SQL SELECT statement and its parameter values.
// Returns the SQL string and a slice of arguments for parameterized execution.
// It reads log2timeline only, so it never returns examiner notes.
func (q *Query) Build() (string, []interface{}) {
	where, args := q.whereSQL()
	return "SELECT " + selectList(q.dialect) + " FROM log2timeline" + where + q.tailSQL(), args
}

// BuildCount generates a COUNT over log2timeline (evidence only) using the
// same predicates.
func (q *Query) BuildCount() (string, []interface{}) {
	where, args := q.whereSQL()
	return "SELECT COUNT(" + q.dialect.IDColumn() + ") FROM log2timeline" + where, args
}

// ExaminerNoteSource and ExaminerNoteSourceType are the source and sourcetype
// every projected examiner note carries.
const (
	ExaminerNoteSource     = "EXAMINER"
	ExaminerNoteSourceType = "Examiner Note"
)

// integerFields are the log2timeline columns declared INT. Their NULLs are cast
// to INTEGER in the notes projection so PostgreSQL types them as the evidence
// side does; an untyped NULL in a standalone subquery would become text.
// offset is listed for completeness, but NotesProjection casts it to the
// dialect's OffsetSQLType instead.
var integerFields = map[string]bool{
	"offset": true, "store_number": true, "store_index": true,
	"vss_store_number": true, "bookmark": true, "import_id": true,
}

// selectList returns the ID column followed by model.Fields, quoted for d.
// This is the Pattern B order the Pattern B scan expects.
func selectList(d QueryDialect) string {
	quoted := make([]string, len(model.Fields))
	for i, f := range model.Fields {
		quoted[i] = d.QuoteColumn(f)
	}
	return d.IDColumn() + ", " + strings.Join(quoted, ", ")
}

// NotesProjection returns a SELECT that projects examiner_notes as
// log2timeline rows in Pattern B order: the ID negated, source EXAMINER,
// sourcetype Examiner Note, desc from description, datetime (normalized by
// NoteDatetimeSQL), tag, color, and bookmark from the note, and every other
// column NULL, including import_id.
func NotesProjection(d QueryDialect) string {
	cols := make([]string, 0, len(model.Fields)+1)
	cols = append(cols, "-id AS "+d.IDColumn())
	for _, f := range model.Fields {
		var expr string
		switch f {
		case "datetime":
			expr = d.NoteDatetimeSQL(f)
		case "tag", "color", "bookmark":
			expr = f
		case "desc":
			expr = "description"
		case "source":
			expr = "'" + ExaminerNoteSource + "'"
		case "sourcetype":
			expr = "'" + ExaminerNoteSourceType + "'"
		case "offset":
			expr = "CAST(NULL AS " + d.OffsetSQLType() + ")"
		default:
			if integerFields[f] {
				expr = "CAST(NULL AS INTEGER)"
			} else {
				expr = "CAST(NULL AS TEXT)"
			}
		}
		cols = append(cols, expr+" AS "+d.QuoteColumn(f))
	}
	return "SELECT " + strings.Join(cols, ", ") + " FROM examiner_notes"
}

// CombinedSource returns the derived table every notes-inclusive query reads:
// evidence UNION ALL projected notes. A WHERE on it applies to both sides with
// the same semantics, so no rule decides separately whether notes appear.
//
// It is aliased log2timeline so an advanced clause that qualifies a column,
// such as log2timeline.host, still resolves. The FROM log2timeline inside the
// subquery is resolved in the subquery's own scope, so it names the real table.
func CombinedSource(d QueryDialect) string {
	return "(SELECT " + selectList(d) + " FROM log2timeline UNION ALL " + NotesProjection(d) + ") AS log2timeline"
}

// NotesSource returns the projected notes as a derived table aliased
// log2timeline, for queries over the notes half alone (the notes count and the
// notes histogram). The alias matches CombinedSource for the same reason.
func NotesSource(d QueryDialect) string {
	return "(" + NotesProjection(d) + ") AS log2timeline"
}

// PredicateFields returns all field names referenced across all predicates.
func (q *Query) PredicateFields() []string {
	seen := make(map[string]bool)
	var result []string
	preds := q.predicates
	if q.base != nil {
		preds = append([]*Predicate{q.base}, preds...)
	}
	for _, p := range preds {
		for _, f := range p.Fields() {
			if !seen[f] {
				seen[f] = true
				result = append(result, f)
			}
		}
	}
	return result
}

// RawQuery wraps a user-provided SQL WHERE clause for direct execution.
// This is the equivalent of the original SQLQuery class.
type RawQuery struct {
	Query
	rawWhere string
}

// NewRaw creates a query from a raw WHERE clause string.
// The raw clause is used as-is, so the caller is responsible for safety.
// Pagination and ordering still work normally on top of it.
func NewRaw(pageSize int, whereClause string) *RawQuery {
	return &RawQuery{
		Query:    *New(pageSize),
		rawWhere: whereClause,
	}
}

// SetRawWhere updates the raw WHERE clause.
func (rq *RawQuery) SetRawWhere(where string) {
	rq.rawWhere = where
}

// ValidateRawWhere checks that a raw advanced-search WHERE clause is one
// expression that cannot end the SELECT it is placed in. The advanced search
// is a documented exception to parameterized queries: the caller supplies a
// raw SQL fragment that goes into the WHERE clause as written.
//
// This check is the second layer. The first is that every raw clause runs on
// a read-only path (database.Store.ReadOnly), so a clause that got past this
// check still could not change the database.
//
// modernc.org/sqlite runs semicolon-separated statements one after another,
// so a semicolon outside a quoted region would close the SELECT and start a
// new statement. To find the quoted regions the clause is read the way SQLite
// reads it: 'string', "identifier", `identifier` and [identifier]. A doubled
// closing quote inside the first three is an escaped quote. An earlier version
// tracked single quotes only, so a single quote inside a double-quoted name
// hid a later semicolon.
//
// Outside a quoted region the clause must not contain:
//
//   - a semicolon;
//   - a comment (-- or /*), which would need its own parsing and which a
//     filter never needs;
//   - a NUL character;
//   - a closing parenthesis with no opening one, or an opening one left
//     unclosed. The clause is wrapped in parentheses and ANDed with a tab's
//     base query, and unbalanced parentheses would let it leave that scope.
//
// A quoted region that never closes is rejected too.
//
// PostgreSQL has more string forms (E'...' with backslash escapes, dollar
// quoting). They are not read here. There the extended query protocol refuses
// more than one statement, and the read-only transaction refuses writes.
func ValidateRawWhere(where string) error {
	runes := []rune(where)
	depth := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch r {
		case '\'', '"', '`':
			end, ok := skipQuoted(runes, i, r)
			if !ok {
				return fmt.Errorf("unclosed %c quote in advanced search clause", r)
			}
			i = end
		case '[':
			end := -1
			for j := i + 1; j < len(runes); j++ {
				if runes[j] == ']' {
					end = j
					break
				}
			}
			if end < 0 {
				return fmt.Errorf("unclosed [ in advanced search clause")
			}
			i = end
		case '-':
			if i+1 < len(runes) && runes[i+1] == '-' {
				return fmt.Errorf("comments are not permitted in advanced search clauses")
			}
		case '/':
			if i+1 < len(runes) && runes[i+1] == '*' {
				return fmt.Errorf("comments are not permitted in advanced search clauses")
			}
		case ';':
			return fmt.Errorf("semicolons are not permitted in advanced search clauses")
		case 0:
			return fmt.Errorf("NUL characters are not permitted in advanced search clauses")
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return fmt.Errorf("unbalanced parentheses in advanced search clause")
			}
		}
	}
	if depth != 0 {
		return fmt.Errorf("unbalanced parentheses in advanced search clause")
	}
	return nil
}

// skipQuoted returns the index of the quote that closes the region opened at
// runes[start] by quote. A doubled quote inside the region is an escaped
// quote. ok is false when the region never closes.
func skipQuoted(runes []rune, start int, quote rune) (end int, ok bool) {
	for j := start + 1; j < len(runes); j++ {
		if runes[j] != quote {
			continue
		}
		if j+1 < len(runes) && runes[j+1] == quote {
			j++
			continue
		}
		return j, true
	}
	return 0, false
}

// Build generates the SQL using the raw WHERE clause plus ordering and pagination.
// It reads log2timeline only. Raw queries take no parameterized arguments.
func (rq *RawQuery) Build() (string, []interface{}) {
	where, args := rq.rawWhereSQL()
	return "SELECT " + selectList(rq.dialect) + " FROM log2timeline" + where + rq.tailSQL(), args
}

// BuildCount generates a COUNT over log2timeline using the raw WHERE clause.
func (rq *RawQuery) BuildCount() (string, []interface{}) {
	where, args := rq.rawWhereSQL()
	return "SELECT COUNT(" + rq.dialect.IDColumn() + ") FROM log2timeline" + where, args
}

// BuildCombined generates the SELECT over evidence and projected examiner
// notes with the raw WHERE applied once, outside the UNION.
func (rq *RawQuery) BuildCombined() (string, []interface{}) {
	where, args := rq.rawWhereSQL()
	return "SELECT " + selectList(rq.dialect) + " FROM " + CombinedSource(rq.dialect) + where + rq.tailSQL(), args
}

// BuildNotesCount generates a COUNT over the projected examiner notes using
// the raw WHERE clause. Add it to BuildCount for the combined total.
func (rq *RawQuery) BuildNotesCount() (string, []interface{}) {
	where, args := rq.rawWhereSQL()
	return "SELECT COUNT(*) FROM " + NotesSource(rq.dialect) + where, args
}

// BuildPageWindow is Query.BuildPageWindow for the raw clause.
func (rq *RawQuery) BuildPageWindow(limit, offset int, desc bool) (string, []interface{}) {
	where, args := rq.rawWhereSQL()
	return rq.pageWindowSQL(where, args, limit, offset, desc)
}

// BuildDeepPageWindow reports ok false: a raw clause always has a WHERE.
// BuildSortedPageWindow is Query.BuildSortedPageWindow over the raw WHERE.
func (rq *RawQuery) BuildSortedPageWindow(limit, offset int, desc bool) (string, []interface{}, bool) {
	where, args := rq.rawWhereSQL()
	return rq.sortedPageWindowSQL(where, args, limit, offset, desc)
}

func (rq *RawQuery) BuildDeepPageWindow(limit, offset int, desc bool) (string, []interface{}, bool) {
	return "", nil, false
}

// BuildWhere returns the WHERE predicate (without the WHERE keyword) and its
// arguments: the tab base, when one is set with SetBase, ANDed with the raw
// clause in parentheses.
func (rq *RawQuery) BuildWhere() (string, []interface{}) {
	where, args := rq.rawWhereSQL()
	return strings.TrimPrefix(where, " WHERE "), args
}

// rawWhereSQL renders " WHERE ..." for the raw clause. The tab base is the
// same predicate a simple-mode query uses, so a tab shows the same base rows
// in both search modes. The raw clause has no placeholders, so the base's
// arguments are numbered from 1.
func (rq *RawQuery) rawWhereSQL() (string, []interface{}) {
	var baseSQL string
	var args []interface{}
	if rq.base != nil {
		baseSQL, args, _ = rq.base.whereClauseWithDialect(rq.dialect, 1)
	}
	switch {
	case baseSQL == "" && rq.rawWhere == "":
		return "", nil
	case baseSQL == "":
		return " WHERE " + rq.rawWhere, nil
	case rq.rawWhere == "":
		return " WHERE " + baseSQL, args
	}
	return " WHERE " + baseSQL + " AND (" + rq.rawWhere + ")", args
}

// isValidField checks a field name against the known columns.
func isValidField(name string) bool {
	for _, f := range model.Fields {
		if f == name {
			return true
		}
	}
	return false
}
