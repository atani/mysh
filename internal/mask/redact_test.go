package mask

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRedact(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"email", "alice@example.com", "a***@example.com"},
		{"email in text", "42:alice@example.com (primary)", "42:a***@example.com (primary)"},
		{"two emails", "alice@example.com,bob@example.org", "a***@example.com,b***@example.org"},
		{"email next to Japanese text", "連絡先 alice@example.co.jp まで", "連絡先 a***@example.co.jp まで"},
		{"punycode TLD", "alice@example.xn--p1ai", "a***@example.xn--p1ai"},

		{"mobile", "090-1234-5678", "0***"},
		{"landline", "03-1234-5678", "0***"},
		{"toll free", "0120-123-456", "0***"},
		{"two groups", "090-12345678", "0***"},
		{"two groups with space", "090 12345678", "0***"},
		{"parenthesized area code", "(03) 1234-5678", "(0***"},
		{"parenthesized exchange", "03(1234)5678", "0***"},
		{"dots", "090.1234.5678", "0***"},
		{"mobile digits only", "09012345678", "0***"},
		{"landline digits only", "0312345678", "0***"},
		{"full width", "０９０－１２３４－５６７８", "０***"},
		{"full width hyphen", "090ー1234ー5678", "0***"},
		{"international", "+81 90-1234-5678", "+***"},
		{"international with trunk 0", "+81 (0)90-1234-5678", "+***"},
		{"international digits only", "+12025550123", "+***"},

		{"parenthesized phone before trailing space", "Alice (090-1234-5678) ", "Alice (0***) "},
		{"parenthesized number before trailing space", "ext(05) ", "ext(05) "},
		{"international cut off after a parenthesis", "+81 (90) ", "+81 (90) "},
		{"phone in text", "tel:090-1234-5678.", "tel:0***."},
		{"phone after letters", "TEL090-1234-5678", "TEL0***"},
		{"phone after abbreviation", "TEL.03-1234-5678", "TEL.0***"},
		{"phone in Japanese text", "電話は09012345678です", "電話は0***です"},
		{"phone after escaped newline", `call\n09012345678`, `call\n0***`},
		{"phone after id and hyphen", "42-090-1234-5678", "42-0***"},
		{"phone after id and underscore", "user_09012345678", "user_0***"},
		{"phone after JSON unicode escape", `\u8a71090-1234-5678`, `\u8a710***`},
		{"digits after id and hyphen", "42-09012345678", "42-0***"},
		{"digits after id and colon", "42:09012345678", "42:0***"},
		{"two groups after id and colon", "42:090-12345678", "42:0***"},
		{"phone after id and dot", "42.090.1234.5678", "42.0***"},
		{"phone with suffix", "0901234567-1", "0***-1"},
		{"phone after date", "2026-01-02 090-1234-5678", "2026-01-02 0***"},
		{"phone after datetime", "2026-01-02 10:05:06 03-1234-5678", "2026-01-02 10:05:06 0***"},
		{"phone after postal code", "〒100-0001 03-1234-5678", "〒100-0001 0***"},
		{"phone after postal code with leading 0", "〒060-0001 090-1234-5678", "〒060-0001 0***"},
		{"phone after number with leading 0", "0930 090-1234-5678", "0930 0***"},
		{"phone after full width space", "060-0001　03-1234-5678", "060-0001　0***"},
		{"international before domestic", "+81 90-1234-5678 090-1234-5678", "+*** 0***"},
		{"spaces with a last group starting with 0", "090 1234 0678", "0***"},
		{"space then hyphen", "03 1234-5678", "0***"},
		{"international with a last group starting with 0", "+1 212-555-0123", "+***"},
		{"phone before date", "090-1234-5678 2026-01-02", "0*** 2026-01-02"},
		{"international before date", "+81 90-1234-5678 2026-01-02", "+*** 2026-01-02"},
		{"two phones", "090-1234-5678 03-1234-5678", "0*** 0***"},
		{"email and phone", "alice@example.com 090-1234-5678", "a***@example.com 0***"},
		{"phone glued to email", "alice@example.com09012345678", "a***@example.com0***"},
		{"phone joined to email", "alice@example.com-09012345678", "a***@example.com-0***"},

		{"empty", "", ""},
		{"NULL", "NULL", "NULL"},
		{"plain id", "1234567890", "1234567890"},
		{"zero-padded id", "0000012345", "0000012345"},
		{"long zero-prefixed id", "012345678901", "012345678901"},
		{"amount", "10800", "10800"},
		{"date", "2026-01-02", "2026-01-02"},
		{"day first date", "01-02-2026", "01-02-2026"},
		{"date and number", "01-02 123456", "01-02 123456"},
		{"month and number", "02 12345678", "02 12345678"},
		{"date and hyphenated number", "2026-01-02 1234-5678", "2026-01-02 1234-5678"},
		{"slash date and hyphenated number", "2026/01/02 1234-5678", "2026/01/02 1234-5678"},
		{"time and hyphenated number", "10:05:06 1234-5678", "10:05:06 1234-5678"},
		{"decimal with phone-like fraction", "12.0901234567", "12.0901234567"},
		{"datetime", "2026-01-02 03:04:05.123456", "2026-01-02 03:04:05.123456"},
		{"seconds with long fraction", "03:04:05.12345678", "03:04:05.12345678"},
		{"datetime with offset", "Wed Oct 10 20:19:24 +0000 2018", "Wed Oct 10 20:19:24 +0000 2018"},
		{"offset and number", "+0900 123456", "+0900 123456"},
		{"decimal", "0.1234567890", "0.1234567890"},
		{"decimal with phone-like integer", "0901234567.25", "0901234567.25"},
		{"short last group", "0123-4567-89", "0123-4567-89"},
		{"short signed number", "+12345678", "+12345678"},
		{"plus inside a token", "a+12025550123", "a+12025550123"},
		{"uuid", "01234567-0123-0123-0123-012345678901", "01234567-0123-0123-0123-012345678901"},
		{"uuid with letters", "abcdea01-2345-6789-abcd-0123456789ab", "abcdea01-2345-6789-abcd-0123456789ab"},
		{"hex", "a0901234567f", "a0901234567f"},
		{"letters before digits", "ABC0901234567", "ABC0901234567"},
		{"letters after digits", "0901234567X", "0901234567X"},
		{"domain", "www.example.com", "www.example.com"},
		{"ip", "192.0.2.10", "192.0.2.10"},
		{"host", "root@192.0.2.10", "root@192.0.2.10"},
		{"package version", "lodash@4.17.21", "lodash@4.17.21"},
		{"handle", "@alice", "@alice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Redact(tt.input)
			if got != tt.want {
				t.Errorf("Redact(%q) = %q, want %q", tt.input, got, tt.want)
			}
			if again := Redact(got); again != got {
				t.Errorf("Redact is not idempotent: %q -> %q", got, again)
			}
		})
	}
}

func TestRedactKeepsInvalidUTF8(t *testing.T) {
	if got, want := Redact("\x93\x64 090-1234-5678 \x98"), "\x93\x64 0*** \x98"; got != want {
		t.Errorf("Redact = %q, want %q", got, want)
	}
}

// Every pair of neighbors must be masked as if each stood alone.
func TestRedactNeighbors(t *testing.T) {
	phones := []string{"090-1234-5678", "09012345678", "03-1234-5678", "0312345678", "0120-123-456", "+81 90-1234-5678", "+12025550123"}
	others := []string{"060-0001", "100-0001", "0930", "42", "2026-01-02", "2026/01/02", "10:05:06", "0000098765", "alice@example.com"}
	for _, phone := range phones {
		for _, other := range append(others, phones...) {
			for _, sep := range []string{" ", "\t", ",", ", ", "\n", "　", " / "} {
				for _, in := range []string{phone + sep + other, other + sep + phone} {
					left, right := phone, other
					if in != phone+sep+other {
						left, right = other, phone
					}
					// Digits after an international number may belong to it.
					if strings.HasPrefix(left, "+") && sep != "," {
						if got := Redact(in); strings.Contains(got, "5678") || strings.Contains(got, "0123") {
							t.Errorf("Redact(%q) = %q leaks", in, got)
						}
						continue
					}
					if got, want := Redact(in), Redact(left)+sep+Redact(right); got != want {
						t.Errorf("Redact(%q) = %q, want %q", in, got, want)
					}
				}
			}
		}
	}
}

// The lookahead in walkGroups must not nest, or this input takes exponential time.
func TestRedactManyShortGroups(t *testing.T) {
	in := strings.Repeat("0101 ", 1000)
	if got := Redact(in); len(got) > len(in) {
		t.Errorf("unexpected growth: %d -> %d", len(in), len(got))
	}
}

func FuzzRedact(f *testing.F) {
	for _, s := range []string{"ext(05) ", "+81 (0)90-1234-5678 2026-01-02", "060-0001 090-1234-5678", "\x93 alice@example.com09012345678", `\u8a71090-1234-5678`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		// Only the masked parts may change: what is left must appear in s in order.
		rest := s
		for _, part := range strings.Split(Redact(s), "***") {
			i := strings.Index(rest, part)
			if i < 0 {
				t.Fatalf("Redact(%q) = %q changed text outside the masked parts", s, Redact(s))
			}
			rest = rest[i+len(part):]
		}
	})
}

func TestApplyToRows(t *testing.T) {
	headers := []string{"id", "name", "x", "memo", "api_token"}
	rows := [][]string{
		{"1", "Alice", "alice@example.com", "bob@example.com 090-1234-5678", "opaque"},
		{"2", "Bob", "NULL", "bob@example.com09012345678", "opaque"},
	}

	byName, byValue := ApplyToRows(headers, rows, []string{"name", "memo"}, []string{"*token*"})

	want := [][]string{
		{"1", "A***", "a***@example.com", "b***@example.com 0***", "o***"},
		{"2", "***", "NULL", "b***@example.com0***", "o***"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %q, want %q", rows, want)
	}
	if !reflect.DeepEqual(byName, []string{"name", "memo", "api_token"}) {
		t.Errorf("byName = %v", byName)
	}
	if !reflect.DeepEqual(byValue, []string{"x"}) {
		t.Errorf("byValue = %v", byValue)
	}
}

func TestApplyToOutputRedactsByValue(t *testing.T) {
	tests := []struct {
		name  string
		lines []string
		want  []string
	}{
		{
			"box",
			[]string{
				"+-------+-------------------+---------------+",
				"| name  | x                 | y             |",
				"+-------+-------------------+---------------+",
				"| Alice | alice@example.com | 090-1234-5678 |",
				"| Bobby | a@b.co            | ext(05)       |",
				"+-------+-------------------+---------------+",
			},
			[]string{
				"+-------+-------------------+---------------+",
				"| name  | x                 | y             |",
				"+-------+-------------------+---------------+",
				"| A***  | a***@example.com  | 0***          |",
				"| B***  | a***@b.co         | ext(05)       |",
				"+-------+-------------------+---------------+",
			},
		},
		{
			"tsv",
			[]string{"name\tx\ty", "Alice\talice@example.com\tcall\\n090-1234-5678", "|b\ta@b.co\tkeep"},
			[]string{"name\tx\ty", "A***\ta***@example.com\tcall\\n0***", "***\ta***@b.co\tkeep"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, byName, byValue := ApplyToOutput(strings.Join(tt.lines, "\n"), []string{"name"}, nil)
			if want := strings.Join(tt.want, "\n"); got != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
			if !reflect.DeepEqual(byName, []string{"name"}) || !reflect.DeepEqual(byValue, []string{"x", "y"}) {
				t.Errorf("byName = %v, byValue = %v", byName, byValue)
			}
		})
	}
}

func TestApplyToOutputUnparsedLayouts(t *testing.T) {
	for name, input := range map[string]string{
		"vertical":    "*** 1. row ***\nid: 1\n x: alice@example.com\n y: 090-1234-5678\n",
		"single line": "alice@example.com 090-1234-5678",
	} {
		t.Run(name, func(t *testing.T) {
			got, _, _ := ApplyToOutput(input, []string{"email"}, nil)
			if strings.Contains(got, "alice") || strings.Contains(got, "1234") {
				t.Errorf("value leaked:\n%s", got)
			}
		})
	}
}

func TestFitWidth(t *testing.T) {
	for _, in := range []string{"a***@b.co", "a", "連絡先"} {
		if got := fitWidth(in, 5); utf8.RuneCountInString(got) != 5 {
			t.Errorf("fitWidth(%q, 5) = %q", in, got)
		}
	}
}

func BenchmarkRedact(b *testing.B) {
	for name, s := range map[string]string{
		"text":     "The quick brown fox jumps over the lazy dog again",
		"datetime": "2026-01-02 03:04:05",
		"contact":  "alice@example.com 090-1234-5678",
		"zeros":    strings.Repeat("0", 1<<20),
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				Redact(s)
			}
		})
	}
}
