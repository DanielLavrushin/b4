package config

import (
	"errors"
	"testing"
)

func TestDDNSSettingsAreNormalised(t *testing.T) {
	for typed, want := range map[string]string{
		"home":                  "home",
		" Home.DuckDNS.org ":    "home",
		"my-router.duckdns.org": "my-router",
		"":                      "",
	} {
		cfg := NewConfig()
		cfg.System.DDNS = DDNSConfig{Enabled: true, Domain: typed, Token: " token\n"}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("%q: %v", typed, err)
		}
		if d := cfg.System.DDNS; d.Domain != want || d.Token != "token" || d.Provider != DDNSProviderDuckDNS {
			t.Errorf("%q became %+v, want the subdomain %q", typed, d, want)
		}
	}
}

func TestDDNSRefusesWhatDuckDNSCannotTake(t *testing.T) {
	for path, ddns := range map[string]DDNSConfig{
		"system.ddns.domain":   {Domain: "https://home.duckdns.org/"},
		"system.ddns.provider": {Provider: "example"},
	} {
		cfg := NewConfig()
		cfg.System.DDNS = ddns
		var ve *ValidationError
		if err := cfg.Validate(); !errors.As(err, &ve) || ve.Fields[0].Path != path {
			t.Errorf("%+v: got %v, want an error on %s", ddns, err, path)
		}
	}
}
