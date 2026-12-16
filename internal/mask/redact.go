package mask

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Column rules match on the result header only, so `SELECT email AS x` or
// `CONCAT(id, ':', email)` would otherwise slip through. Redact is the second
// layer: it looks at the values themselves.
//
// Phone matching is limited to shapes that carry a leading 0 or +, because a
// looser pattern would also hit numeric IDs, dates, and amounts.
var (
	embeddedEmailRe = regexp.MustCompile(`[\p{L}\p{N}._%+\-]+@[\p{L}\p{N}\-]+(?:\.[\p{L}\p{N}\-]+)+`)
	phoneRe         = regexp.MustCompile(`\+\d{1,3}(?:[ \-]?\(?\d{1,4}\)?){2,5}|\(?0\d{1,4}\)?[ \-]?\d{1,4}[ \-]\d{3,4}|0\d{9,10}`)
)

// Redact masks email addresses and phone numbers found anywhere in s and
// leaves the rest of the text as is.
func Redact(s string) string {
	s = embeddedEmailRe.ReplaceAllStringFunc(s, maskEmail)

	matches := phoneRe.FindAllStringIndex(s, -1)
	if matches == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		if !isPhone(s, m[0], m[1]) {
			continue
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(Value(s[m[0]:m[1]]))
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// isPhone rejects matches that are only a slice of a longer token (for example
// a UUID or a decimal) and matches whose digit count is not phone-like.
func isPhone(s string, start, end int) bool {
	if start > 0 && isTokenByte(s[start-1]) {
		return false
	}
	if end < len(s) && isTokenByte(s[end]) {
		// A sentence may end right after the number.
		if s[end] != '.' || (end+1 < len(s) && isTokenByte(s[end+1])) {
			return false
		}
	}
	digits := 0
	for i := start; i < end; i++ {
		if s[i] >= '0' && s[i] <= '9' {
			digits++
		}
	}
	if s[start] == '+' {
		return digits >= 8 && digits <= 15
	}
	return digits == 10 || digits == 11
}

func isTokenByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
		c == '-' || c == '_' || c == '.'
}

// ApplyToRows masks rows in place: columns matched by name are masked whole,
// and every remaining email address or phone number is redacted by value.
// It returns the headers masked by name and the headers redacted by value.
func ApplyToRows(headers []string, rows [][]string, columns, patterns []string) (byName, byValue []string) {
	maskedCols := FindMaskColumns(headers, columns, patterns)
	redacted := make(map[int]bool)
	for _, row := range rows {
		for i, v := range row {
			if maskedCols[i] {
				// Value keeps the domain of an email, so free text after it
				// still needs redacting.
				row[i] = Redact(Value(v))
				continue
			}
			if r := Redact(v); r != v {
				row[i] = r
				redacted[i] = true
			}
		}
	}
	for i, h := range headers {
		if maskedCols[i] {
			byName = append(byName, h)
		} else if redacted[i] {
			byValue = append(byValue, h)
		}
	}
	return byName, byValue
}

// redactOutput redacts raw mysql client output line by line, so it also covers
// layouts that cannot be parsed into columns, such as \G. Box-format rows keep
// their width so the table stays aligned.
func redactOutput(output string) string {
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "|") {
			lines[i] = Redact(line)
			continue
		}
		cells := strings.Split(line, "|")
		for j, cell := range cells {
			if r := Redact(cell); r != cell {
				cells[j] = fitWidth(r, utf8.RuneCountInString(cell))
			}
		}
		lines[i] = strings.Join(cells, "|")
	}
	return strings.Join(lines, "\n")
}

func fitWidth(s string, width int) string {
	runes := []rune(s)
	if len(runes) >= width {
		return string(runes[:width])
	}
	return s + strings.Repeat(" ", width-len(runes))
}
