package config

import "testing"

func TestAPinAnswersOnlyForWholeLabels(t *testing.T) {
	c := &DNSConfig{Pins: map[string][]string{
		"":                {"192.0.2.9"},
		"com":             {"192.0.2.1"},
		"b.example.com":   {"192.0.2.2"},
		"a.b.example.com": nil,
	}}
	for name, want := range map[string]string{
		"b.example.com":     "b.example.com",
		"x.b.example.com":   "b.example.com",
		"xb.example.com":    "com",
		"x.a.b.example.com": "a.b.example.com",
		"example.org":       "",
		"example.org...":    "",
		"...":               "",
		"":                  "",
	} {
		got, ips := c.PinnedEntry(name)
		if got != want {
			t.Errorf("PinnedEntry(%q) = %q, want %q", name, got, want)
		}
		if want == "" && ips != nil {
			t.Errorf("PinnedEntry(%q) answered %v without a pin", name, ips)
		}
	}
}
