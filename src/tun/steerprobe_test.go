package tun

import (
	"maps"
	"slices"
	"testing"
)

func TestTheInterfaceOfAnAddressLineIsItsDevFieldOrItsSecondWord(t *testing.T) {
	const show = addrShowSample + `
16: guest    inet 192.168.40.1/24 dev br-guest
17: wan2    inet 203.0.113.9/24 dev eth1
18: lo    inet6 fd00::1/64 scope global lo`

	saved := run
	t.Cleanup(func() { run = saved })
	run = func(...string) (string, error) { return show, nil }
	r := &routeManager{tunName: "b4tun0", outIface: "eth1"}
	want := map[string]string{
		"br-docker": "172.17.0.2",
		"br-lan":    "192.168.31.2",
		"br-miot":   "192.168.32.2",
		"l2tp-vpn":  "62.78.37.161",
		"br-guest":  "192.168.40.2",
	}
	if got := r.lanProbeTargets(); !maps.Equal(got, want) {
		t.Errorf("probe sources\n got %v\nwant %v", got, want)
	}

	nets := parseLocalNets(show, "br-guest")
	if slices.Contains(nets, "192.168.40.0/24") || !slices.Contains(nets, "203.0.113.0/24") {
		t.Errorf("the skipped interface is the one in the dev field, got %v", nets)
	}
}
