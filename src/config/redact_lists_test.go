package config

import (
	"reflect"
	"slices"
	"testing"
)

func TestASafeCopyKeepsNilEmptyAndBlankEntriesOfEveryMaskedList(t *testing.T) {
	cfg := NewConfig()
	set := NewSetConfig()
	cfg.Sets = []*SetConfig{&set}

	entries := []string{"https://a.example", "", "https://b.example/key"}
	keepsHosts := []string{"https://a.example", "", "https://b.example/" + RedactedMarker}
	lists := []struct {
		name   string
		list   *[]string
		masked []string
	}{
		{"update mirrors", &cfg.System.Update.Mirrors, []string{RedactedMarker, "", RedactedMarker}},
		{"MCP origins", &cfg.System.WebServer.MCP.AllowedOrigins, []string{"https://" + RedactedMarker, "", "https://" + RedactedMarker}},
		{"hub URLs", &cfg.System.Hub.URLs, keepsHosts},
		{"watchdog domains", &cfg.System.Checker.Watchdog.Domains, keepsHosts},
		{"discovery URLs", &set.Discovery.URLs, keepsHosts},
	}

	for _, in := range [][]string{nil, {}, entries} {
		for _, l := range lists {
			*l.list = slices.Clone(in)
		}
		cfg.RedactForSharing()
		for _, l := range lists {
			want := in
			if len(in) > 0 {
				want = l.masked
			}
			if !reflect.DeepEqual(*l.list, want) {
				t.Errorf("%s: %#v became %#v, want %#v", l.name, in, *l.list, want)
			}
		}
	}
}
