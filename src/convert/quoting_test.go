package convert

import (
	"slices"
	"testing"
)

func TestQuotedTextIsReadTheSameWayByBothShellReaders(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		split    []string
		unquoted string
	}{
		{"single quotes keep a backslash", `'a\"$b'`, []string{`a\"$b`}, `a\"$b`},
		{"double quotes resolve four escapes", `"\"\\\$\` + "`" + `"`, []string{`"\$` + "`"}, `"\$` + "`"},
		{"double quotes keep other backslashes", `"\n\'"`, []string{`\n\'`}, `\n\'`},
		{"the other quote is plain text", `"it's" 'a"b'`, []string{"it's", `a"b`}, `it's a"b`},
		{"quotes join into one word", `a"b c"'d e'f`, []string{"ab cd ef"}, "ab cd ef"},
		{"an empty pair is a word", `'' ""`, []string{"", ""}, " "},
		{"a missing single quote ends with the text", `a 'b c`, []string{"a", "b c"}, "a b c"},
		{"a missing double quote ends with the text", `a "b c`, []string{"a", "b c"}, "a b c"},
		{"a backslash as the last byte stays", `"a\`, []string{`a\`}, `a\`},
		{"a quote as the last byte opens an empty word", `a "`, []string{"a", ""}, "a "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shellSplit(tc.in); !slices.Equal(got, tc.split) {
				t.Errorf("shellSplit(%q) = %q, want %q", tc.in, got, tc.split)
			}
			if got := shellUnquote(tc.in); got != tc.unquoted {
				t.Errorf("shellUnquote(%q) = %q, want %q", tc.in, got, tc.unquoted)
			}
		})
	}
}
