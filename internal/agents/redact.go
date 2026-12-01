package agents

import (
	"encoding/json"
	"regexp"
	"strings"
)

const redacted = "[REDACTED]"
const credentialName = `(?:[a-z][a-z0-9_]*[_-])?(?:api[_-]?key|(?:access|refresh|auth)[_-]?token|client[_-]?secret|secret[_-]?(?:access[_-]?)?key|password|passwd|token|secret)`
const doubleQuoted = `"(?:[^"\\\r\n]|\\.)+"`
const singleQuoted = `'(?:[^'\\\r\n]|\\.)+'`

var secretPattern = regexp.MustCompile(
	`(?is:-----BEGIN [A-Z0-9][A-Z0-9 -]*-----.*?(?:-----END [A-Z0-9][A-Z0-9 -]*-----|$))` +
		`|(?i:\b(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|rediss?|mssql|sqlserver|cockroachdb|sqlite)(?:\+[a-z0-9_]+)?://[^\s"'<>{}]+)` +
		`|(?i:\b(?:Bearer|Basic)[ \t]+[A-Za-z0-9._~+/=-]+)` +
		`|\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b` +
		`|\b(?:sk-[A-Za-z0-9_-]{12,}|rk_live_[A-Za-z0-9]{12,}|gh[pousr]_[A-Za-z0-9_]{12,}|github_pat_[A-Za-z0-9_]{12,}|glpat-[A-Za-z0-9_-]{12,}|xox[baprs]-[A-Za-z0-9-]{12,}|(?:AKIA|ASIA)[A-Z0-9]{16}|AIza[A-Za-z0-9_-]{35})` +
		`|(?i:["']?\b` + credentialName + `\b["']?[ \t]*[:=][ \t]*(?:` + doubleQuoted + `|` + singleQuoted + `|[^\s"',;{}<>]{6,}))`,
)

var jsonEscape = regexp.MustCompile(`\\(?:["\\/bfnrt]|u[[:xdigit:]]{4}(?:\\u[[:xdigit:]]{4})?)`)
var rawJSONCredential = regexp.MustCompile(`(?i:"` + credentialName + `"[ \t]*:[ \t]*` + doubleQuoted + `)`)

// redactExcerpt masks full secret spans and keeps the excerpt anchor aligned.
func redactExcerpt(text string, anchor int) (string, int) {
	return replaceExcerptSpans(text, secretPattern.FindAllStringIndex(text, -1), anchor, func(string) string { return redacted })
}

func redactText(text string) string {
	masked, _ := redactExcerpt(text, 0)
	return masked
}

// redactRawFields masks JSON string values before decoding escapes obscures
// the difference between a quote inside a value and its closing delimiter.
func redactRawFields(text string, anchor int) (string, int) {
	return replaceExcerptSpans(text, rawJSONCredential.FindAllStringIndex(text, -1), anchor, func(string) string { return redacted })
}

// decodeExcerpt unescapes a serialized record before redaction, including
// forms such as Unicode-escaped key characters in a raw search hit.
func decodeExcerpt(text string, anchor int) (string, int) {
	return replaceExcerptSpans(text, jsonEscape.FindAllStringIndex(text, -1), anchor, func(escape string) string {
		var value string
		if json.Unmarshal([]byte(`"`+escape+`"`), &value) != nil {
			return escape
		}
		return value
	})
}

func replaceExcerptSpans(text string, spans [][]int, anchor int, replacement func(string) string) (string, int) {
	if len(spans) == 0 {
		return text, anchor
	}
	var out strings.Builder
	out.Grow(len(text))
	adjusted, last := anchor, 0
	for _, span := range spans {
		start, end := span[0], span[1]
		out.WriteString(text[last:start])
		insert := replacement(text[start:end])
		if anchor >= end {
			adjusted += len(insert) - (end - start)
		} else if anchor >= start {
			adjusted -= anchor - start
		}
		out.WriteString(insert)
		last = end
	}
	out.WriteString(text[last:])
	return out.String(), adjusted
}
