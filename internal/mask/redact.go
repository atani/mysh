package mask

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Column rules match on the result header only, so `SELECT email AS x` or
// `CONCAT(id, ':', email)` would otherwise slip through. Redact is the second
// layer: it looks at the values themselves.

// The last label must be letters so that versions (pkg@1.2.3) and hosts
// (root@10.0.0.1) are not taken for addresses.
var embeddedEmailRe = regexp.MustCompile(`[\p{L}\p{N}._%+\-]+@(?:[\p{L}\p{N}\-]+\.)+(?:xn--[A-Za-z0-9\-]+|\p{L}{2,})`)

// Redact masks email addresses and phone numbers found anywhere in s and
// leaves the rest of the text as is.
func Redact(s string) string {
	if !strings.Contains(s, "@") {
		return redactPhones(s)
	}
	// Text around an address is scanned separately, so a phone number glued to
	// the end of an address still starts at a boundary.
	var b strings.Builder
	last := 0
	for _, m := range embeddedEmailRe.FindAllStringIndex(s, -1) {
		b.WriteString(redactPhones(s[last:m[0]]))
		b.WriteString(maskEmail(s[m[0]:m[1]]))
		last = m[1]
	}
	b.WriteString(redactPhones(s[last:]))
	return b.String()
}

// redactPhones replaces each phone number with its first character and "***".
// It walks digit groups instead of using a regexp: a regexp that also consumes
// a neighboring number ("2026-01-02 090-1234-5678") would miss the phone.
func redactPhones(s string) string {
	if !strings.ContainsAny(s, "0+０＋") {
		return s
	}
	// Copy from s by byte offset so that bytes that are not valid UTF-8 survive.
	r := make([]rune, 0, len(s))
	offsets := make([]int, 0, len(s)+1)
	for pos, c := range s {
		r = append(r, c)
		offsets = append(offsets, pos)
	}
	offsets = append(offsets, len(s))

	var b strings.Builder
	last := 0
	for i := 0; i < len(r); i++ {
		var end int
		switch r[i] {
		case '+', '＋':
			end = internationalEnd(r, i)
		case '0', '０':
			end = domesticEnd(r, i, true)
		}
		if end == 0 {
			continue
		}
		b.WriteString(s[offsets[last]:offsets[i+1]])
		b.WriteString("***")
		last = end
		i = end - 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[offsets[last]:])
	return b.String()
}

// E.164 allows up to 15 digits. The lower bound keeps short signed numbers and
// UTC offsets out.
const (
	minInternationalDigits = 9
	maxInternationalDigits = 15
)

// internationalEnd returns the end of the +<country code> number at start, or 0.
func internationalEnd(r []rune, start int) int {
	if start > 0 && isASCIIAlnum(r[start-1]) && !isEscape(r, start-1) {
		return 0
	}
	if start+1 >= len(r) || !isDigit(r[start+1]) || r[start+1] == '0' || r[start+1] == '０' {
		return 0
	}
	end := 0
	walkGroups(r, start+1, maxInternationalDigits, true, func(g digitGroups) {
		if g.digits >= minInternationalDigits && !letterAt(r, g.end) {
			end = g.end
		}
	})
	return end
}

// domesticEnd returns the end of the 10 or 11 digit number with a leading 0 at
// start, or 0. See walkGroups for splitNumbers.
func domesticEnd(r []rune, start int, splitNumbers bool) int {
	// 00... is a zero-padded ID rather than an area code.
	if start+1 >= len(r) || !isDigit(r[start+1]) || r[start+1] == '0' || r[start+1] == '０' {
		return 0
	}

	// What precedes the number decides which forms are safe to accept;
	// otherwise hashes, UUIDs, dates and decimals would match.
	allowOne, allowTwo, allowMixedSep := true, true, true
	if start > 0 && !isEscape(r, start-1) {
		afterDigit := start > 1 && isDigit(r[start-2])
		switch p := r[start-1]; {
		case isDigit(p) || p == '+' || p == '＋':
			return 0
		case isASCIIAlnum(p): // TEL090-1234-5678
			allowOne, allowTwo = false, false
		case afterDigit && p == '.':
			allowOne, allowTwo, allowMixedSep = false, false, false
		case afterDigit && (p == '-' || p == '_'): // 42-090-1234-5678
			allowTwo, allowMixedSep = false, false
		case afterDigit && (p == '/' || p == ':'): // 2026/01/02 1234-5678
			allowMixedSep = false
		}
	}

	end := 0
	walkGroups(r, start, 11, splitNumbers, func(g digitGroups) {
		if g.digits < 10 || letterAt(r, g.end) || (g.mixedSep && !allowMixedSep) {
			return
		}
		ok := false
		switch g.count {
		case 1: // 09012345678, but not 0901234567.25
			ok = allowOne && (g.end+1 >= len(r) || r[g.end] != '.' || !isDigit(r[g.end+1]))
		case 2: // 090-12345678, but not seconds with a fraction or "02 12345678"
			ok = allowTwo && g.first >= 2 && g.first <= 5 && g.last >= 4 && g.sep != '.' && (g.sep != ' ' || g.first >= 3)
		case 3: // 090-1234-5678, 03(1234)5678, 0120-123-456, but not part of a UUID
			ok = g.first >= 2 && g.first <= 5 && (g.last == 3 || g.last == 4) &&
				(allowTwo || g.end >= len(r) || r[g.end] != '-')
		}
		if ok {
			end = g.end
		}
	})
	return end
}

// digitGroups describes the digit groups read so far by walkGroups.
type digitGroups struct {
	count, digits int
	first, last   int // group lengths
	sep           rune
	mixedSep      bool
	end           int
}

// walkGroups reads digit groups joined by phone separators from start and calls
// visit after each group until more than maxDigits digits have been read.
//
// With splitNumbers it stops at a space when a complete domestic number follows,
// so that "060-0001 090-1234-5678" is not read as one number. That lookahead
// itself runs without splitNumbers, which keeps the scan linear.
func walkGroups(r []rune, start, maxDigits int, splitNumbers bool, visit func(digitGroups)) {
	var g digitGroups
	pos := start
	for {
		n := 0
		for pos+n < len(r) && isDigit(r[pos+n]) {
			n++
			if g.digits+n > maxDigits {
				return
			}
		}
		if n == 0 {
			return
		}
		pos += n
		g.count++
		g.digits += n
		g.last = n
		if g.count == 1 {
			g.first = n
		}
		g.end = pos
		visit(g)

		// One separator, or two when one of them is a parenthesis: ") ", " (".
		width := 0
		switch {
		case pos >= len(r) || !isPhoneSep(r[pos]) && !isParen(r[pos]):
			return
		case pos+1 < len(r) && isDigit(r[pos+1]):
			width = 1
		case pos+2 < len(r) && isDigit(r[pos+2]) && (isParen(r[pos]) && isPhoneSep(r[pos+1]) || isParen(r[pos+1])):
			width = 2
		default:
			return
		}
		next := pos + width
		if splitNumbers && isSpace(r[next-1]) && (r[next] == '0' || r[next] == '０') && domesticEnd(r, next, false) != 0 {
			return
		}
		if g.count > 1 && r[pos] != g.sep && !isParen(r[pos]) && !isParen(g.sep) {
			g.mixedSep = true
		}
		g.sep = r[pos]
		pos = next
	}
}

func isDigit(c rune) bool {
	return c >= '0' && c <= '9' || c >= '０' && c <= '９'
}

func isASCIIAlnum(c rune) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isPhoneSep(c rune) bool {
	return isSpace(c) || strings.ContainsRune("-.\u2010\u2011\u2012\u2013\u2014\u2212－．ー", c)
}

func isSpace(c rune) bool {
	return c == ' ' || c == '\u00a0' || c == '\u3000'
}

func isParen(c rune) bool {
	return strings.ContainsRune("()（）", c)
}

func letterAt(r []rune, i int) bool {
	return i < len(r) && (isASCIIAlnum(r[i]) || r[i] == '_')
}

// isEscape reports whether r[i] ends a \n, \r, \t or \uXXXX escape, as printed
// by the mysql client and in JSON. An escape is not part of the next word.
func isEscape(r []rune, i int) bool {
	if i > 0 && r[i-1] == '\\' && (r[i] == 'n' || r[i] == 'r' || r[i] == 't') {
		return true
	}
	if i < 5 || r[i-5] != '\\' || r[i-4] != 'u' {
		return false
	}
	for _, c := range r[i-3 : i+1] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

// ApplyToRows masks rows in place: columns matched by name are masked whole,
// and every remaining email address or phone number is redacted by value.
// It returns the headers masked by name and the headers redacted by value.
func ApplyToRows(headers []string, rows [][]string, columns, patterns []string) (byName, byValue []string) {
	maskedCols := FindMaskColumns(headers, columns, patterns)
	redacted := make(map[int]bool)
	for _, row := range rows {
		for i, v := range row {
			r := Redact(v)
			if maskedCols[i] {
				// Value keeps everything after the @ of an email, so the cell
				// has to be redacted first.
				row[i] = Value(r)
				continue
			}
			if r != v {
				row[i] = r
				redacted[i] = true
			}
		}
	}
	return splitHeaders(headers, maskedCols, redacted)
}

func splitHeaders(headers []string, maskedCols, redacted map[int]bool) (byName, byValue []string) {
	for i, h := range headers {
		if maskedCols[i] {
			byName = append(byName, h)
		} else if redacted[i] {
			byValue = append(byValue, h)
		}
	}
	return byName, byValue
}

// redactOutput redacts raw mysql client output cell by cell and returns the
// indices of the changed columns. Headers are kept, and box-format cells keep
// their width so the table stays aligned.
func redactOutput(output string) (string, map[int]bool) {
	redacted := make(map[int]bool)
	lines := strings.Split(output, "\n")
	isBox := strings.HasPrefix(output, "+")
	sep, headerLine, offset := "\t", 0, 0
	if isBox {
		sep, headerLine, offset = "|", 1, 1
	}
	for i, line := range lines {
		if i == headerLine {
			continue
		}
		cells := strings.Split(line, sep)
		for j, cell := range cells {
			r := Redact(cell)
			if r == cell {
				continue
			}
			if isBox {
				r = fitWidth(r, utf8.RuneCountInString(cell))
			}
			cells[j] = r
			redacted[j-offset] = true
		}
		lines[i] = strings.Join(cells, sep)
	}
	return strings.Join(lines, "\n"), redacted
}

func fitWidth(s string, width int) string {
	runes := []rune(s)
	if len(runes) >= width {
		return string(runes[:width])
	}
	return s + strings.Repeat(" ", width-len(runes))
}
