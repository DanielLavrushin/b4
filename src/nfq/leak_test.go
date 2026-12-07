package nfq

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/daniellavrushin/b4/leaktest"
	"github.com/daniellavrushin/b4/netif"
)

func TestMain(m *testing.M) {
	systemNameservers = func() []string { return []string{"127.0.0.1"} }
	netif.MainRoutes = func(bool) ([]netip.Prefix, error) { return nil, errors.New("the tests read no route table") }
	netif.LocalAddrs = func() map[netip.Addr]string { return map[netip.Addr]string{} }
	udpTwinKernelDrops = func() bool { return false }
	leaktest.VerifyTestMain(m)
}
