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
		{"mobile", "090-1234-5678", "0***"},
		{"landline", "03-1234-5678", "0***"},
		{"parenthesized area code", "(03) 1234-5678", "(***"},
		{"digits only", "09012345678", "0***"},
		{"international", "+81 90-1234-5678", "+***"},
		{"phone in text", "tel:090-1234-5678.", "tel:0***."},
		{"email and phone", "alice@example.com 090-1234-5678", "a***@example.com 0***"},

		{"empty", "", ""},
		{"NULL", "NULL", "NULL"},
		{"plain id", "1234567890", "1234567890"},
		{"amount", "10800", "10800"},
		{"date", "2026-01-02", "2026-01-02"},
		{"datetime", "2026-01-02 03:04:05", "2026-01-02 03:04:05"},
		{"decimal", "0.1234567890", "0.1234567890"},
		{"uuid", "01234567-0123-0123-0123-012345678901", "01234567-0123-0123-0123-012345678901"},
		{"hex", "a0901234567f", "a0901234567f"},
		{"domain", "www.example.com", "www.example.com"},
		{"ip", "192.0.2.10", "192.0.2.10"},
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

func TestApplyToRows(t *testing.T) {
	headers := []string{"id", "name", "x", "memo"}
	rows := [][]string{
		{"1", "Alice", "alice@example.com", "bob@example.com 090-1234-5678"},
		{"2", "Bob", "NULL", "none"},
	}

	byName, byValue := ApplyToRows(headers, rows, []string{"name", "memo"}, nil)

	want := [][]string{
		{"1", "A***", "a***@example.com", "b***@example.com 0***"},
		{"2", "***", "NULL", "n***"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %q, want %q", rows, want)
	}
	if !reflect.DeepEqual(byName, []string{"name", "memo"}) {
		t.Errorf("byName = %v", byName)
	}
	if !reflect.DeepEqual(byValue, []string{"x"}) {
		t.Errorf("byValue = %v", byValue)
	}
}

func TestApplyToOutputRedactsAliasedColumns(t *testing.T) {
	box := strings.Join([]string{
		"+----+-------------------+---------------+",
		"| id | x                 | y             |",
		"+----+-------------------+---------------+",
		"|  1 | alice@example.com | 090-1234-5678 |",
		"|  2 | a@b.co            | NULL          |",
		"+----+-------------------+---------------+",
	}, "\n")
	inputs := map[string]string{
		"box":      box,
		"tsv":      "id\tx\ty\n1\talice@example.com\t090-1234-5678\n2\ta@b.co\tNULL\n",
		"vertical": "*** 1. row ***\nid: 1\n x: alice@example.com\n y: 090-1234-5678\n",
	}
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			got, names := ApplyToOutput(input, []string{"email"}, nil)
			if names != nil {
				t.Errorf("names = %v, want nil", names)
			}
			for _, raw := range []string{"alice@example.com", "a@b.co", "090-1234-5678"} {
				if strings.Contains(got, raw) {
					t.Errorf("%q leaked in:\n%s", raw, got)
				}
			}
		})
	}

	got, _ := ApplyToOutput(box, []string{"email"}, nil)
	for i, line := range strings.Split(got, "\n") {
		if w := utf8.RuneCountInString(line); w != 42 {
			t.Errorf("line %d width = %d, want 42: %q", i, w, line)
		}
	}
}
