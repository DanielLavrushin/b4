package handler

import "testing"

func TestTheDetectorLookupCarriesTheDNSOfTheEnabledSet(t *testing.T) {
	off := namedSet("off", "Off", false, "youtube.com")
	off.DNS.TargetDNS = "192.0.2.1"
	on := namedSet("on", "On", true, "youtube.com")
	on.DNS.Enabled, on.DNS.TargetDNS = true, "192.0.2.2"
	api, _ := watchdogAPI(t, off, on, namedSet("other", "Other", true, "example.org"))
	lookup := api.detectorSetLookup()

	match := lookup("www.youtube.com")
	if match == nil || match.Id != "on" || match.Name != "On" || !match.Enabled || !match.DNS.Enabled || match.DNS.TargetDNS != "192.0.2.2" {
		t.Errorf("got %+v, want the enabled set with its own DNS settings", match)
	}
	if match := lookup("unlisted.example"); match != nil {
		t.Errorf("an unlisted site has no set, got %+v", match)
	}
}
