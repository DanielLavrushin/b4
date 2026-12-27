package tun

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestAMultiportRuleListsAtMostFifteenPorts(t *testing.T) {
	var ports []string
	for port := 1; port <= 31; port++ {
		ports = append(ports, strconv.Itoa(port))
	}
	want := []string{strings.Join(ports[:15], ","), strings.Join(ports[15:30], ","), "31"}
	r := &routeManager{multiport: true, replyCapture: true, tcpPorts: ports, udpPorts: ports, dupIPs: []string{"198.51.100.7"}}

	listed := func(specs [][]string, flag, prefix string) []string {
		var out []string
		for _, spec := range specs {
			if strings.HasPrefix(strings.Join(spec, " "), prefix) {
				out = append(out, extractField(strings.Join(spec, " "), flag))
			}
		}
		return out
	}
	for name, got := range map[string][]string{
		"tcp":         listed(r.steerSpecs(), "--dports", "-p tcp -m multiport "),
		"udp":         listed(r.steerSpecs(), "--dports", "-p udp -m multiport "),
		"duplication": listed(r.steerSpecs(), "--dports", "-p tcp -d 198.51.100.7 -m multiport "),
		"replies":     listed(r.replyMatches(), "--sports", "-p tcp -m multiport "),
	} {
		if !slices.Equal(got, want) {
			t.Errorf("%s rules list %q, want %q", name, got, want)
		}
	}
}
