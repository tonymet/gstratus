package output

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Predicate evaluates a filter expression against a normalized JSON-like map.
type Predicate func(item map[string]any) bool

// ParseFilter parses a clean-room filter expression supporting AND, OR, NOT,
// parentheses, dot-paths, wildcards (*), and =, !=, :, <, <=, >, >=.
func ParseFilter(expr string) (Predicate, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return func(map[string]any) bool { return true }, nil
	}
	tokens, err := tokenizeFilter(expr)
	if err != nil {
		return nil, err
	}
	p := &filterParser{tokens: tokens}
	pred, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.tokens) {
		return nil, fmt.Errorf("unexpected token %q in filter", p.tokens[p.pos])
	}
	return pred, nil
}

// LookupPath resolves a dot-separated path (e.g. "labels.env") inside a map.
func LookupPath(item map[string]any, path string) (any, bool) {
	parts := strings.Split(path, ".")
	var cur any = item
	for _, part := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		val, exists := m[part]
		if !exists {
			return nil, false
		}
		cur = val
	}
	return cur, true
}

type filterParser struct {
	tokens []string
	pos    int
}

func (p *filterParser) peek() string {
	if p.pos >= len(p.tokens) {
		return ""
	}
	return p.tokens[p.pos]
}

func (p *filterParser) next() string {
	tok := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return tok
}

func (p *filterParser) parseOr() (Predicate, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for strings.EqualFold(p.peek(), "OR") {
		p.next()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(item map[string]any) bool { return l(item) || r(item) }
	}
	return left, nil
}

func (p *filterParser) parseAnd() (Predicate, error) {
	left, err := p.parseNot()
	if err != nil {
		return nil, err
	}
	for strings.EqualFold(p.peek(), "AND") {
		p.next()
		right, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(item map[string]any) bool { return l(item) && r(item) }
	}
	return left, nil
}

func (p *filterParser) parseNot() (Predicate, error) {
	if strings.EqualFold(p.peek(), "NOT") {
		p.next()
		sub, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		return func(item map[string]any) bool { return !sub(item) }, nil
	}
	return p.parsePrimary()
}

func (p *filterParser) parsePrimary() (Predicate, error) {
	if p.peek() == "(" {
		p.next()
		sub, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.next() != ")" {
			return nil, fmt.Errorf("missing closing ')' in filter")
		}
		return sub, nil
	}

	tok := p.next()
	if tok == "" {
		return nil, fmt.Errorf("unexpected end of filter expression")
	}

	// Support either single token "field=val" or 3 tokens "field", "=", "val".
	for _, op := range []string{"!=", "<=", ">=", "=", ":", "<", ">"} {
		if idx := strings.Index(tok, op); idx > 0 {
			field := tok[:idx]
			val := unquote(tok[idx+len(op):])
			if val == "" && p.peek() != "" {
				val = unquote(p.next())
			}
			return makeComparison(field, op, val), nil
		}
	}

	op := p.peek()
	switch op {
	case "=", "!=", ":", "<", "<=", ">", ">=":
		p.next()
		val := unquote(p.next())
		return makeComparison(tok, op, val), nil
	default:
		// Bare truthy field check.
		return func(item map[string]any) bool {
			v, ok := LookupPath(item, tok)
			return ok && v != nil && fmt.Sprint(v) != "" && v != false
		}, nil
	}
}

func makeComparison(field, op, want string) Predicate {
	return func(item map[string]any) bool {
		raw, ok := LookupPath(item, field)
		if !ok || raw == nil {
			return op == "!="
		}
		got := fmt.Sprint(raw)
		switch op {
		case "=":
			return matchWildcard(got, want)
		case "!=":
			return !matchWildcard(got, want)
		case ":":
			return strings.Contains(strings.ToLower(got), strings.ToLower(want))
		case "<", "<=", ">", ">=":
			return compareValues(got, want, op)
		default:
			return false
		}
	}
}

func matchWildcard(s, pattern string) bool {
	if !strings.Contains(pattern, "*") {
		return s == pattern
	}
	parts := strings.Split(pattern, "*")
	if len(parts) == 2 {
		return strings.HasPrefix(s, parts[0]) && strings.HasSuffix(s, parts[1]) && len(s) >= len(parts[0])+len(parts[1])
	}
	// General multi-wildcard match.
	pos := 0
	for i, part := range parts {
		if part == "" {
			continue
		}
		idx := strings.Index(s[pos:], part)
		if idx < 0 || (i == 0 && idx != 0) {
			return false
		}
		pos += idx + len(part)
	}
	if parts[len(parts)-1] != "" && !strings.HasSuffix(s, parts[len(parts)-1]) {
		return false
	}
	return true
}

func compareValues(got, want, op string) bool {
	gf, err1 := strconv.ParseFloat(got, 64)
	wf, err2 := strconv.ParseFloat(want, 64)
	if err1 == nil && err2 == nil {
		switch op {
		case "<":
			return gf < wf
		case "<=":
			return gf <= wf
		case ">":
			return gf > wf
		case ">=":
			return gf >= wf
		}
	}
	switch op {
	case "<":
		return got < want
	case "<=":
		return got <= want
	case ">":
		return got > want
	case ">=":
		return got >= want
	}
	return false
}

func tokenizeFilter(expr string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	inQuote := byte(0)

	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}

	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if inQuote != 0 {
			cur.WriteByte(c)
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuote = c
			cur.WriteByte(c)
			continue
		}
		if unicode.IsSpace(rune(c)) {
			flush()
			continue
		}
		if c == '(' || c == ')' {
			flush()
			tokens = append(tokens, string(c))
			continue
		}
		cur.WriteByte(c)
	}
	if inQuote != 0 {
		return nil, fmt.Errorf("unterminated quote in filter")
	}
	flush()
	return tokens, nil
}

func unquote(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}
