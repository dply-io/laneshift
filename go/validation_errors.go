package laneshift

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

var errNoPresence = errors.New("laneshift: exists/unique rules need Validator.DB")

// ValidationErrors is the MessageBag of a failed validation, in Laravel's order.
type ValidationErrors struct {
	fields []string
	msgs   map[string][]string
	// Err is set when a database check failed (as opposed to the data being invalid).
	Err error
}

func (e *ValidationErrors) add(field, msg string) {
	if e.msgs == nil {
		e.msgs = map[string][]string{}
	}
	if _, ok := e.msgs[field]; !ok {
		e.fields = append(e.fields, field)
	}
	e.msgs[field] = append(e.msgs[field], msg)
}

func (e *ValidationErrors) has(field string) bool { return len(e.msgs[field]) > 0 }

// Fields lists the failed fields in order.
func (e *ValidationErrors) Fields() []string { return append([]string(nil), e.fields...) }

// Get returns the messages of one field.
func (e *ValidationErrors) Get(field string) []string { return e.msgs[field] }

// Message is ValidationException::summarize: the first message, plus "(and N more error[s])".
func (e *ValidationErrors) Message() string {
	var all []string
	for _, f := range e.fields {
		all = append(all, e.msgs[f]...)
	}
	if len(all) == 0 {
		return "The given data was invalid."
	}
	msg := all[0]
	switch n := len(all) - 1; {
	case n == 1:
		msg += " (and 1 more error)"
	case n > 1:
		msg += fmt.Sprintf(" (and %d more errors)", n)
	}
	return msg
}

func (e *ValidationErrors) Error() string { return e.Message() }

// MarshalJSON writes {"message":...,"errors":{...}} with the fields in order, like the 422 Laravel
// answers for JSON requests.
func (e *ValidationErrors) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`{"message":`)
	m, _ := json.Marshal(e.Message())
	b.Write(m)
	b.WriteString(`,"errors":{`)
	for i, f := range e.fields {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f)
		v, _ := json.Marshal(e.msgs[f])
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteString(`}}`)
	return b.Bytes(), nil
}

// Write answers 422 with the JSON body (500 when a database check failed).
func (e *ValidationErrors) Write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	if e.Err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"message":"Server Error"}`))
		return
	}
	w.WriteHeader(http.StatusUnprocessableEntity)
	b, _ := e.MarshalJSON()
	w.Write(b)
}

// SQLPresence is a PresenceVerifier over database/sql. Identifiers are validated, values bound.
type SQLPresence struct {
	DB *sql.DB
	// Placeholder renders the n-th (1-based) bind marker; nil means "?".
	Placeholder func(n int) string
}

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (s *SQLPresence) ph(n int) string {
	if s.Placeholder != nil {
		return s.Placeholder(n)
	}
	return "?"
}

func ident(parts ...string) error {
	for _, p := range parts {
		if !identRe.MatchString(p) {
			return fmt.Errorf("laneshift: bad SQL identifier %q", p)
		}
	}
	return nil
}

func (s *SQLPresence) where(col string, args []any, extra []Cond, exclude any, idCol string, hasExclude bool) (string, []any, error) {
	var conds []string
	for _, c := range extra {
		if err := ident(c.Column); err != nil {
			return "", nil, err
		}
		switch c.Op {
		case "IS NULL", "IS NOT NULL":
			conds = append(conds, c.Column+" "+c.Op)
		default:
			args = append(args, c.Value)
			conds = append(conds, c.Column+" "+c.Op+" "+s.ph(len(args)))
		}
	}
	if hasExclude {
		if err := ident(idCol); err != nil {
			return "", nil, err
		}
		args = append(args, exclude)
		conds = append(conds, idCol+" <> "+s.ph(len(args)))
	}
	if len(conds) == 0 {
		return "", args, nil
	}
	return " AND " + strings.Join(conds, " AND "), args, nil
}

// sqlValue binds what Laravel's DatabasePresenceVerifier::prepareValue (and PDO) would: strings, never numbers.
// MySQL compares a number against a text column numerically, so binding 0 or false would match any
// non-numeric string.
func sqlValue(v any) any {
	switch x := v.(type) {
	case []any, map[string]any, int64, float64:
		return phpString(x)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case int, int8, int16, int32, uint, uint8, uint16, uint32, uint64, float32:
		return fmt.Sprint(x)
	}
	return v
}

// Count implements PresenceVerifier.
func (s *SQLPresence) Count(table, column string, value any, excludeID any, idColumn string, extra []Cond) (int, error) {
	if err := ident(table, column); err != nil {
		return 0, err
	}
	args := []any{sqlValue(value)}
	tail, args, err := s.where(column, args, extra, sqlValue(excludeID), idColumn, excludeID != nil)
	if err != nil {
		return 0, err
	}
	q := "SELECT COUNT(*) FROM " + table + " WHERE " + column + " = " + s.ph(1) + tail
	var n int
	return n, s.DB.QueryRow(q, args...).Scan(&n)
}

// MultiCount implements PresenceVerifier.
func (s *SQLPresence) MultiCount(table, column string, values []any, extra []Cond) (int, error) {
	if err := ident(table, column); err != nil {
		return 0, err
	}
	if len(values) == 0 {
		return 0, nil
	}
	phs := make([]string, len(values))
	args := make([]any, len(values))
	for i, v := range values {
		phs[i] = s.ph(i + 1)
		args[i] = sqlValue(v)
	}
	tail, args, err := s.where(column, args, extra, nil, "", false)
	if err != nil {
		return 0, err
	}
	q := "SELECT COUNT(DISTINCT " + column + ") FROM " + table + " WHERE " + column + " IN (" + strings.Join(phs, ",") + ")" + tail
	var n int
	return n, s.DB.QueryRow(q, args...).Scan(&n)
}
