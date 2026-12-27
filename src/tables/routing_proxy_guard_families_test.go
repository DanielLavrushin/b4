package tables

import (
	"slices"
	"testing"
)

func TestARefusedIPv4RateGuardDoesNotCostIPv6ItsOwn(t *testing.T) {
	accepted := false
	be := &mockRouteBackend{guardOK: &accepted}
	st := proxyGuardState(0x239c9)
	routeAddProxyRouterTrafficGuard(be, familyTestConfig(true, true), st)
	want := []mockRouterGuard{
		{chain: st.chainOut, setName: st.setV4, mark: st.mark},
		{chain: st.chainOut, setName: st.setV6, v6: true, mark: st.mark},
	}
	if !slices.Equal(be.guards, want) {
		t.Errorf("rate guards tried: %+v, want %+v; a family left out has no limit on the router's own connections", be.guards, want)
	}
}
