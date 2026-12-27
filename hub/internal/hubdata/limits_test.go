package hubdata

import "testing"

func TestCleanTextTrimsAndCutsByRunes(t *testing.T) {
	for _, c := range []struct {
		raw  string
		most int
		want string
	}{
		{"", 5, ""},
		{" \t\u00a0\u3000\n", 5, ""},
		{"  plain  ", 5, "plain"},
		{"привет", 9, "привет"},
		{"привет", 6, "привет"},
		{"привет", 5, "приве"},
		{"  ab cd", 3, "ab"},
		{"ab\u200b", 3, "ab\u200b"},
		{"a\xffb", 3, "a\xffb"},
		{"a\xffb", 2, "a\ufffd"},
		{"abc", 0, ""},
	} {
		if got := CleanText(c.raw, c.most); got != c.want {
			t.Errorf("CleanText(%q, %d) = %q, want %q", c.raw, c.most, got, c.want)
		}
	}
}
