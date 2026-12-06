package tables

import (
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	b4engine "github.com/daniellavrushin/b4/engine"
)

func carrierNeedsLegacyTables(t *testing.T, engine string) {
	t.Helper()
	if engine != backendIPTablesLegacy {
		return
	}
	for _, bin := range setDSCPBinaries(engine) {
		if out, err := run(bin, "-w", "-t", "mangle", "-L", "POSTROUTING", "-n"); err != nil && strings.Contains(out, "Table does not exist") {
			t.Skipf("%s has no mangle table here, as in a user namespace that cannot load ip_tables; run it as root on a host with both nft and ip_tables, since the observer is an nft table: %s", bin, strings.TrimSpace(out))
		}
	}
}

func carrierAssertNoMangleTable(t *testing.T, when string) {
	t.Helper()
	if out, err := run("nft", "list", "table", "inet", nftTableName); err == nil {
		t.Errorf("%s the table %s is there, while only the TUN engine's DSCP rules are in place:\n%s", when, nftTableName, out)
	}
}

func carrierCheckRun(t *testing.T, engine string, cfg *config.Config, rest int) {
	t.Helper()
	setDSCPAssertPerSet(t, engine)
	flow, injected := uint32(cfg.DiscoveryFlowMark()), uint32(cfg.DiscoveryInjectedMark())
	send := func(sport uint16, addrs ...string) func() {
		return func() {
			for i, mark := range []uint32{flow, injected, injected | b4engine.ReinjectMarkBit} {
				setDSCPSendMarked(t, mark, sport+uint16(i), addrs...)
			}
		}
	}
	_, queuePath, err := DiscoveryDSCPStamp(cfg, nil)
	if err != nil {
		t.Fatalf("DiscoveryDSCPStamp: %v", err)
	}

	path, release, err := WatchCarrierDiscoveryDSCP(cfg, nil)
	if err != nil {
		t.Fatalf("WatchCarrierDiscoveryDSCP: %v", err)
	}
	t.Cleanup(release)
	if dscpPathText(path) != dscpPathText(queuePath) {
		t.Errorf("a carrier run records the path a queue run records, got %s, queue run %s", dscpPathText(path), dscpPathText(queuePath))
	}
	setDSCPCheck(t, "the carrier's probes and re-sends during the run", map[string]int{setDSCPAddrA: rest, setDSCPAddrOther: rest}, send(42401, setDSCPAddrA, setDSCPAddrOther))
	setDSCPLearn(t, cfg, "dscp-a", setDSCPAddrLearn)
	setDSCPCheck(t, "the carrier's packets to an address the set learned during the run", map[string]int{setDSCPAddrLearn: rest}, send(42411, setDSCPAddrLearn))

	release()
	setDSCPCheck(t, "packets with the carrier's marks after the run", map[string]int{setDSCPAddrA: 31, setDSCPAddrLearn: 31, setDSCPAddrOther: rest}, send(42421, setDSCPAddrA, setDSCPAddrLearn, setDSCPAddrOther))
	discoveryDSCPAssertGone(t, engine)
}

func TestNetnsACarrierRunsProbesAndResendsCarryTheRunsValue(t *testing.T) {
	setDSCPEngines(t, setDSCPAllEngines, func(t *testing.T, engine string) {
		carrierNeedsLegacyTables(t, engine)
		setDSCPObserve(t)
		cfg := setDSCPConfig(engine, false, dscpPlanTestSet("dscp-a", 31, setDSCPAddrA))
		setDSCPStart(t, cfg)
		carrierCheckRun(t, engine, cfg, 0)
	})
}

func TestNetnsACarrierRunWithOnlyTheTUNEnginesDSCPRulesLeavesNoTableBehind(t *testing.T) {
	setDSCPEngines(t, setDSCPAllEngines, func(t *testing.T, engine string) {
		carrierNeedsLegacyTables(t, engine)
		setDSCPObserve(t)
		cfg := setDSCPConfig(engine, true, dscpPlanTestSet("dscp-a", 31, setDSCPAddrA))
		if err := ApplyDSCPOnly(cfg); err != nil {
			t.Fatalf("ApplyDSCPOnly: %v", err)
		}
		t.Cleanup(func() { ClearDSCPOnly(cfg) })
		StartDSCPSync()
		t.Cleanup(StopDSCPSync)
		carrierAssertNoMangleTable(t, "before the run")
		carrierCheckRun(t, engine, cfg, dscpTestValue)
		carrierAssertNoMangleTable(t, "after the run")
	})
}
