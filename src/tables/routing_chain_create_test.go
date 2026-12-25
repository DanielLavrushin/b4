package tables

import (
	"errors"
	"slices"
	"testing"
)

func TestAChainMayFailToAppearInIPv6ButNotInIPv4(t *testing.T) {
	stubBinaries(t, backendIPTables, backendIP6Tables)
	for _, tc := range []struct {
		table  string
		create func() error
	}{
		{"mangle", func() error { return (&routeIptBackend{}).ensureChain("b4r_x", true) }},
		{"nat", func() error { return (&routeIptBackend{}).ensureChain("b4r_x", false) }},
		{"filter", func() error { return ensureBlockChainIpt("b4r_x", false) }},
	} {
		for _, refused := range []string{backendIPTables, backendIP6Tables} {
			t.Run(tc.table+" refused by "+refused, func(t *testing.T) {
				origRun := run
				t.Cleanup(func() { run = origRun })
				var created []string
				run = func(args ...string) (string, error) {
					if !slices.Contains(args, "-N") {
						return "", nil
					}
					created = append(created, args[0])
					if args[0] == refused {
						return "no such table", errors.New("exit status 3")
					}
					return "iptables: Chain already exists.", errors.New("exit status 1")
				}
				err := tc.create()
				want := []string{backendIPTables, backendIP6Tables}
				if refused == backendIPTables {
					want = want[:1]
					if text := "iptables -N b4r_x in " + tc.table + ": exit status 3: no such table"; err == nil || err.Error() != text {
						t.Errorf("error %v, want %q", err, text)
					}
				} else if err != nil {
					t.Errorf("IPv6 must not stop the install: %v", err)
				}
				if !slices.Equal(created, want) {
					t.Errorf("chains created by %v, want %v", created, want)
				}
			})
		}
	}
}
