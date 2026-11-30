package nfq

import (
	"path/filepath"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func keepProcessWideCaptureState(t *testing.T) {
	t.Helper()
	copyBefore, dropBefore := dnsCopyCurrent.Load(), flowDropCurrent.Load()
	t.Cleanup(func() {
		dnsCopyCurrent.Store(copyBefore)
		flowDropCurrent.Store(dropBefore)
	})
}

func poolConfig(t *testing.T, discovery bool) *config.Config {
	t.Helper()
	cfg := config.NewConfig()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "b4.json")
	cfg.Queue.IsDiscovery = discovery
	return &cfg
}

func TestADiscoveryPoolLeavesTheProcessWideDNSCopyAndQUICDropState(t *testing.T) {
	keepProcessWideCaptureState(t)
	for _, c := range []struct {
		name string
		copy *dnsCopyListener
		drop *flowDropPersistence
	}{
		{"none published", nil, nil},
		{"another pool's published", &dnsCopyListener{}, newFlowDropPersistence()},
	} {
		t.Run(c.name, func(t *testing.T) {
			dnsCopyCurrent.Store(c.copy)
			flowDropCurrent.Store(c.drop)

			pool := NewPool(poolConfig(t, true))
			pool.Stop()

			if dnsCopyCurrent.Load() != c.copy {
				t.Error("a discovery pool replaced the DNS query copy listener that the running service publishes")
			}
			if flowDropCurrent.Load() != c.drop {
				t.Error("a discovery pool replaced the QUIC drop state that the running service publishes")
			}
		})
	}
}

func TestARegularPoolPublishesItsOwnDNSCopyAndQUICDropState(t *testing.T) {
	keepProcessWideCaptureState(t)
	previousCopy, previousDrop := &dnsCopyListener{}, newFlowDropPersistence()
	dnsCopyCurrent.Store(previousCopy)
	flowDropCurrent.Store(previousDrop)

	pool := NewPool(poolConfig(t, false))
	t.Cleanup(pool.Stop)

	if got := dnsCopyCurrent.Load(); got == previousCopy || got != pool.dnsCopy {
		t.Error("a regular pool must publish its own DNS query copy listener")
	}
	if got := flowDropCurrent.Load(); got == previousDrop || got != pool.state.flowDrops {
		t.Error("a regular pool must publish its own QUIC drop state")
	}
}
