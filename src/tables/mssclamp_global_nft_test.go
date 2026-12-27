package tables

import (
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestTheGlobalNftClampTakesRequestsByDestinationPortAndRepliesBySourcePort(t *testing.T) {
	cfg := mssCfgWithDevices()
	cfg.Queue.MSSClamp.Enabled, cfg.Queue.MSSClamp.Size = true, 1300

	got := nftSpecs(t, cfg)
	const clamp = " 443 tcp flags syn / syn,rst tcp option maxseg size set 1300"
	want := []string{
		"add rule inet b4_mangle output tcp dport" + clamp,
		"add rule inet b4_mangle forward tcp dport" + clamp,
		"add rule inet b4_mangle prerouting tcp sport" + clamp,
	}
	if !slices.Equal(got, want) {
		t.Errorf("rules:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAnNftReplyMatchLooksForTheDeviceAsTheDestination(t *testing.T) {
	const mac = "AA:BB:CC:DD:EE:FF"
	for _, tc := range []struct {
		match         config.DeviceMatch
		source, reply string
	}{
		{config.DeviceMatch{MAC: mac}, "ether saddr " + mac, "ether daddr " + mac},
		{config.DeviceMatch{IP: "10.77.1.44"}, "ip saddr 10.77.1.44", "ip daddr 10.77.1.44"},
		{config.DeviceMatch{IP: "2001:db8::5", V6: true, MAC: mac}, "ip6 saddr 2001:db8::5 ether saddr " + mac, "ip6 daddr 2001:db8::5 ether daddr " + mac},
	} {
		if got := strings.Join(nftSourceMatchArgs(tc.match), " "); got != tc.source {
			t.Errorf("source match %q, want %q", got, tc.source)
		}
		if got := strings.Join(nftReplyMatchArgs(tc.match), " "); got != tc.reply {
			t.Errorf("reply match %q, want %q", got, tc.reply)
		}
	}
}
