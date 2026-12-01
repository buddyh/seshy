package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type searchQuery struct {
	terms    []searchTerm
	rawTerms []searchTerm // JSON-escaped alternatives for the cheap transcript prefilter
	regex    *regexp.Regexp
	literal  bool
}

type searchTerm struct {
	text          []byte
	fold          bool
	unicode       *regexp.Regexp
	unicodeNeedle bool
}

func compileSearch(o SearchOpts) (searchQuery, error) {
	q := searchQuery{literal: o.Literal}
	if o.Pattern == "" {
		return q, fmt.Errorf("search pattern must contain text")
	}
	if o.Regex && o.Literal {
		return q, fmt.Errorf("--regex and --literal cannot be combined")
	}
	if o.Regex {
		expr := o.Pattern
		if o.IgnoreCase {
			expr = "(?i)" + expr
		}
		var err error
		q.regex, err = regexp.Compile(expr)
		return q, err
	}
	if o.Literal {
		q.terms = []searchTerm{newSearchTerm(o.Pattern, o.IgnoreCase)}
		return q, nil
	}
	terms, err := splitSearchTerms(o.Pattern)
	if err != nil {
		return q, err
	}
	for _, term := range terms {
		q.terms = append(q.terms, newSearchTerm(term, true))
		var alternate searchTerm
		raw, _ := json.Marshal(term)
		if escaped := string(raw[1 : len(raw)-1]); escaped != term {
			alternate = newSearchTerm(escaped, true)
		}
		q.rawTerms = append(q.rawTerms, alternate)
	}
	return q, nil
}

func splitSearchTerms(query string) ([]string, error) {
	var terms []string
	var term strings.Builder
	var quoted, escaped bool
	flush := func() {
		if term.Len() > 0 {
			terms = append(terms, term.String())
			term.Reset()
		}
	}
	for _, r := range query {
		switch {
		case escaped:
			if r != '"' && r != '\\' {
				term.WriteByte('\\')
			}
			term.WriteRune(r)
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case !quoted && unicode.IsSpace(r):
			flush()
		default:
			term.WriteRune(r)
		}
	}
	if quoted {
		return nil, fmt.Errorf("unclosed quoted phrase in search pattern")
	}
	flush()
	if len(terms) == 0 {
		return nil, fmt.Errorf("search pattern must contain text")
	}
	return terms, nil
}

func newSearchTerm(term string, fold bool) searchTerm {
	t := searchTerm{text: []byte(term), fold: fold}
	if fold {
		// Unicode case folds can change byte widths, such as K and K.
		t.unicodeNeedle = len(term) != utf8.RuneCountInString(term)
		if t.unicodeNeedle || strings.ContainsAny(term, "kKsS") {
			t.unicode = regexp.MustCompile("(?i)" + regexp.QuoteMeta(term))
		}
		t.text = []byte(strings.ToLower(term))
	}
	return t
}

func (t searchTerm) index(data []byte) int {
	if !t.fold {
		return bytes.Index(data, t.text)
	}
	if t.unicode != nil && (t.unicodeNeedle ||
		bytes.Contains(data, []byte("K")) || bytes.Contains(data, []byte("ſ"))) {
		if loc := t.unicode.FindIndex(data); loc != nil {
			return loc[0]
		}
		return -1
	}
	return foldedASCIIIndex(data, t.text)
}

// foldedASCIIIndex scans the two ASCII spellings of the first byte with
// IndexByte, then verifies each candidate without allocating a folded line.
func foldedASCIIIndex(data, lower []byte) int {
	end := len(data) - len(lower) + 1
	if end <= 0 {
		return -1
	}
	first := lower[0]
	upperAt := end
	if first >= 'a' && first <= 'z' {
		upperAt = nextByte(data[:end], 0, first-'a'+'A')
	}
	lowerAt := nextByte(data[:end], 0, first)
	for at := min(lowerAt, upperAt); at < end; at = min(lowerAt, upperAt) {
		if bytes.EqualFold(data[at:at+len(lower)], lower) {
			return at
		}
		if at == lowerAt {
			lowerAt = nextByte(data[:end], at+1, first)
		} else {
			upperAt = nextByte(data[:end], at+1, first-'a'+'A')
		}
	}
	return -1
}

func nextByte(data []byte, start int, target byte) int {
	if at := bytes.IndexByte(data[start:], target); at >= 0 {
		return start + at
	}
	return len(data)
}

func (q searchQuery) index(data []byte) int {
	if q.regex != nil {
		if loc := q.regex.FindIndex(data); loc != nil {
			return loc[0]
		}
		return -1
	}
	first := len(data)
	for _, term := range q.terms {
		pos := term.index(data)
		if pos < 0 {
			return -1
		}
		first = min(first, pos)
	}
	return first
}

func (q searchQuery) couldMatchRecord(data []byte) bool {
	for i, term := range q.terms {
		alt := q.rawTerms[i]
		if term.index(data) < 0 && (alt.text == nil || alt.index(data) < 0) {
			return false
		}
	}
	return true
}
