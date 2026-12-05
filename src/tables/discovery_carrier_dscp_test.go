package tables

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/engine"
)

func carrierStampMarks(cfg *config.Config) []uint {
	injected := cfg.DiscoveryInjectedMark()
	return []uint{cfg.DiscoveryFlowMark(), injected, injected | engine.ReinjectMarkBit}
}

func carrierAssertIptStamp(t *testing.T, h *dscpIptHost, cfg *config.Config, scope string, value int) {
	t.Helper()
	for _, bin := range []string{backendIPTables, backendIP6Tables} {
		chains := h.mangle.chains[bin]
		for _, mark := range carrierStampMarks(cfg) {
			want := fmt.Sprintf("%s-m mark --mark 0x%x/0xffffffff -j DSCP --set-dscp 0x%02x", scope, mark, value)
			if !slices.Contains(chains[discoveryStampChainIPT], want) {
				t.Errorf("%s: the carrier's packets with mark 0x%x must get DSCP %d, %s holds %q", bin, mark, value, discoveryStampChainIPT, chains[discoveryStampChainIPT])
			}
		}
		oif := strings.TrimSpace(strings.TrimPrefix(scope, "-o "))
		if oif == "" {
			oif = "eth0"
		}
		for _, mark := range carrierStampMarks(cfg) {
			for _, firstEnds := range []bool{false, true} {
				w := &carrierDSCPWalk{chains: chains, mark: uint64(mark), oif: oif, firstEnds: firstEnds}
				w.walk("POSTROUTING")
				if len(w.written) == 0 || w.written[len(w.written)-1] != uint64(value) {
					t.Errorf("%s: a packet with mark 0x%x to a set's address must leave with DSCP %d whether a DSCP rule ends the walk of mangle POSTROUTING, as on RouterOS (%t), or not; the rules it passes write %v, POSTROUTING holds %q", bin, mark, value, firstEnds, w.written, chains["POSTROUTING"])
				}
			}
		}
	}
}

type carrierDSCPWalk struct {
	chains    map[string][]string
	mark      uint64
	oif       string
	firstEnds bool
	written   []uint64
}

func (w *carrierDSCPWalk) matches(f []string) bool {
	for i := 0; i+1 < len(f); i++ {
		switch f[i] {
		case "-o":
			if f[i+1] != w.oif {
				return false
			}
		case "--mark":
			value, mask, masked := strings.Cut(f[i+1], "/")
			if !masked {
				mask = "0xffffffff"
			}
			v, _ := strconv.ParseUint(value, 0, 32)
			m, _ := strconv.ParseUint(mask, 0, 32)
			if w.mark&m != v {
				return false
			}
		case "--ctdir":
			if f[i+1] == "REPLY" {
				return false
			}
		case "!":
			if f[i+1] == "--match-set" {
				return false
			}
		}
	}
	return true
}

func (w *carrierDSCPWalk) walk(chain string) bool {
	for _, rule := range w.chains[chain] {
		f := strings.Fields(rule)
		if !w.matches(f) {
			continue
		}
		switch target := fakeMangleTarget(rule); target {
		case "RETURN":
			return false
		case "DSCP":
			v, _ := strconv.ParseUint(f[slices.Index(f, "--set-dscp")+1], 0, 8)
			w.written = append(w.written, v)
			if w.firstEnds {
				return true
			}
		default:
			if _, ok := w.chains[target]; ok && w.walk(target) {
				return true
			}
		}
	}
	return false
}

func carrierAssertIptStampGone(t *testing.T, h *dscpIptHost, why string) {
	t.Helper()
	for _, bin := range []string{backendIPTables, backendIP6Tables} {
		if _, ok := h.mangle.chains[bin][discoveryStampChainIPT]; ok {
			t.Errorf("%s: %s left the chain %s behind", bin, why, discoveryStampChainIPT)
		}
		if slices.Contains(h.mangle.chains[bin]["POSTROUTING"], "-j "+discoveryStampChainIPT) {
			t.Errorf("%s: %s left the jump to %s in POSTROUTING", bin, why, discoveryStampChainIPT)
		}
	}
}

func TestACarrierRunStampsItsThreeMarksAndStopsWhenTheDSCPRulesAreRewritten(t *testing.T) {
	appliedResetGlobals(t)
	resetDSCPState(t)
	h := dscpIptNewHost(t, backendIPTables, backendIP6Tables)
	cfg := dscpIptTestConfig(7, true, []string{"wan0"}, dscpPlanTestSet("a", 25, "10.1.2.0/24"))
	cfg.System.Tables.Engine = backendIPTables
	if err := applyDSCPFor(cfg, backendIPTables); err != nil {
		t.Fatalf("applyDSCPFor: %v", err)
	}

	lost := make(chan error, 4)
	path, release, err := WatchCarrierDiscoveryDSCP(cfg, func(err error) { lost <- err })
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	if got := dscpPathText(path); got != "IPv4 7, IPv6 7, on [wan0]" {
		t.Errorf("a carrier run's probes carry the global value, also to set a's addresses, so its path is the global one, got %s", got)
	}
	carrierAssertIptStamp(t, h, cfg, "-o wan0 ", 7)
	if activeSteering != nil {
		t.Errorf("a carrier run installs no queue steering, got %v", activeSteering)
	}
	path.Interfaces[0] = "changed"
	if s := discoveryRun.Load(); s == nil || dscpPathText(s.path) != "IPv4 7, IPv6 7, on [wan0]" {
		t.Error("the run must be registered, and the path it returns must be a copy of the registered one")
	}

	if err := applyDSCPFor(dscpIptTestConfig(9, true, []string{"wan0"}, dscpPlanTestSet("a", 25, "10.1.2.0/24")), backendIPTables); err != nil {
		t.Fatalf("applyDSCPFor: %v", err)
	}
	select {
	case err := <-lost:
		if !errors.Is(err, errDiscoveryDSCPRewritten) {
			t.Errorf("got %v, want errDiscoveryDSCPRewritten", err)
		}
	case <-time.After(time.Second):
		t.Error("a rewrite of the DSCP rules the probes pass must stop a carrier run")
	}
	if !DiscoveryRunInvalidated() {
		t.Error("a carrier run whose DSCP rules were rewritten must count as invalid")
	}

	release()
	if DiscoveryRunInvalidated() || discoveryRun.Load() != nil {
		t.Error("the release frees the slot")
	}
	carrierAssertIptStampGone(t, h, "the end of the run")
}

func TestACarrierRunWithoutASetValueOverridesADestinationsValue(t *testing.T) {
	t.Run(backendIPTables, func(t *testing.T) {
		appliedResetGlobals(t)
		resetDSCPState(t)
		h := dscpIptNewHost(t, backendIPTables, backendIP6Tables)
		cfg := dscpIptTestConfig(0, false, nil, dscpPlanTestSet("a", 31, "10.1.2.0/24"))
		cfg.System.Tables.Engine = backendIPTables
		if err := applyDSCPFor(cfg, backendIPTables); err != nil {
			t.Fatalf("applyDSCPFor: %v", err)
		}
		_, queuePath, err := DiscoveryDSCPStamp(cfg, nil)
		if err != nil {
			t.Fatalf("DiscoveryDSCPStamp: %v", err)
		}

		path, first, err := WatchCarrierDiscoveryDSCP(cfg, nil)
		if err != nil {
			t.Fatalf("watch: %v", err)
		}
		if dscpPathText(path) != dscpPathText(queuePath) || dscpPathText(path) != "IPv4 -, IPv6 -, on []" {
			t.Errorf("a carrier run records the path a queue run records, got %s, queue run %s", dscpPathText(path), dscpPathText(queuePath))
		}
		carrierAssertIptStamp(t, h, cfg, "", 0)

		first()
		carrierAssertIptStampGone(t, h, "the end of the first run")
		_, second, err := WatchCarrierDiscoveryDSCP(cfg, nil)
		if err != nil {
			t.Fatalf("watch: %v", err)
		}
		first()
		carrierAssertIptStamp(t, h, cfg, "", 0)
		if discoveryRun.Load() == nil {
			t.Error("the release of an earlier run must not free the slot of the next one")
		}
		second()
		carrierAssertIptStampGone(t, h, "the end of the second run")
	})

	t.Run(backendNFTables, func(t *testing.T) {
		appliedResetGlobals(t)
		resetDSCPState(t)
		stubBinaryPresence(t, map[string]bool{"nft": true})
		calls := discoveryRecordRun(t, map[string]string{"nft list table inet " + nftTableName: "table inet " + nftTableName + " {\n}\n"})
		scripts := discoveryRecordNftScripts(t, nil)
		cfg := dscpIptTestConfig(0, false, nil, dscpPlanTestSet("a", 31, "10.1.2.0/24"))
		cfg.System.Tables.Engine = backendNFTables
		dscpApplied.Store(&dscpState{cfg: cfg, backend: backendNFTables, plan: dscpPlanFor(cfg)})

		path, release, err := WatchCarrierDiscoveryDSCP(cfg, nil)
		if err != nil {
			t.Fatalf("watch: %v", err)
		}
		if dscpPathText(path) != "IPv4 -, IPv6 -, on []" {
			t.Errorf("a carrier run without a set value records no value, got %s", dscpPathText(path))
		}
		if len(*scripts) != 1 || !strings.HasPrefix((*scripts)[0], "add table inet "+nftTableName+"\n") {
			t.Fatalf("under TUN the table %s may be absent, so the stamp script must create it first, got %q", nftTableName, *scripts)
		}
		for _, mark := range carrierStampMarks(cfg) {
			for _, want := range []string{
				fmt.Sprintf("meta mark 0x%x meta nfproto ipv4 ip dscp set 0\n", mark),
				fmt.Sprintf("meta mark 0x%x meta nfproto ipv6 ip6 dscp set 0\n", mark),
			} {
				if !strings.Contains((*scripts)[0], want) {
					t.Errorf("set a's rules would write 31 into the carrier's packets with mark 0x%x, so they must get 0: missing %q in %s", mark, want, (*scripts)[0])
				}
			}
		}

		*calls = (*calls)[:0]
		release()
		for _, want := range []string{
			"nft delete chain inet " + nftTableName + " " + discoveryStampChainNFT,
			"nft delete table inet " + nftTableName,
		} {
			if discoveryCallIndex(*calls, want) < 0 {
				t.Errorf("the end of the run must remove the stamp and the table it left empty: missing %q in %v", want, *calls)
			}
		}
	})
}

func TestACarrierRunWithOnlyTheGlobalDSCPValueRemovesAStampAnEarlierRunLeftBehind(t *testing.T) {
	appliedResetGlobals(t)
	resetDSCPState(t)
	h := dscpIptNewHost(t, backendIPTables, backendIP6Tables)
	cfg := dscpIptTestConfig(7, true, nil)
	cfg.System.Tables.Engine = backendIPTables
	if err := applyDSCPFor(cfg, backendIPTables); err != nil {
		t.Fatalf("applyDSCPFor: %v", err)
	}
	for _, bin := range []string{backendIPTables, backendIP6Tables} {
		h.mangle.chains[bin][discoveryStampChainIPT] = []string{"-m mark --mark 0x8001/0xffffffff -j DSCP --set-dscp 0x1f"}
		h.mangle.chains[bin]["POSTROUTING"] = append(h.mangle.chains[bin]["POSTROUTING"], "-j "+discoveryStampChainIPT)
	}

	path, release, err := WatchCarrierDiscoveryDSCP(cfg, nil)
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	defer release()
	if got := dscpPathText(path); got != "IPv4 7, IPv6 7, on []" {
		t.Errorf("without a set value the run's probes carry the global value, got %s", got)
	}
	carrierAssertIptStampGone(t, h, "a carrier run that records the global value, while an earlier run's stamp would write 31 into its probes,")
}

func TestACarrierRunWaitsForPendingDSCPRulesAndRegistersNothing(t *testing.T) {
	appliedResetGlobals(t)
	resetDSCPState(t)
	cfg := dscpIptTestConfig(7, true, nil)
	dscpApplied.Store(&dscpState{cfg: cfg, backend: backendIPTables, pending: true})

	if _, _, err := WatchCarrierDiscoveryDSCP(cfg, nil); !errors.Is(err, ErrDiscoveryDSCPPending) {
		t.Errorf("while b4 is still applying its DSCP rules the probes' path is unknown, so a carrier run must wait, got %v", err)
	}
	if discoveryRun.Load() != nil {
		t.Error("a refused carrier run must leave nothing registered")
	}
}

func TestACarrierRunWithoutDSCPRecordsAnEmptyPathRunsNoCommandAndAStaleReleaseKeepsTheNextRun(t *testing.T) {
	appliedResetGlobals(t)
	resetDSCPState(t)
	stubBinaryPresence(t, map[string]bool{backendIPTables: true, backendIP6Tables: true, "nft": true})
	calls := discoveryRecordRun(t, nil)
	rulesMu.Lock()
	rulesAppliedBackend = ""
	rulesMu.Unlock()
	plain := config.NewConfig()
	plain.System.Tables.Engine = backendIPTables

	path, first, err := WatchCarrierDiscoveryDSCP(&plain, nil)
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	if path == nil || dscpPathText(path) != "IPv4 -, IPv6 -, on []" {
		t.Errorf("with no DSCP rules the run records a path without values, so turning DSCP on later is caught, got %s", dscpPathText(path))
	}
	discoveryDSCPRewritten(&plain)
	if DiscoveryRunInvalidated() {
		t.Error("with no DSCP rules before or after, nothing changes the probes' path")
	}

	first()
	_, second, err := WatchCarrierDiscoveryDSCP(&plain, nil)
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	first()
	if discoveryRun.Load() == nil {
		t.Error("the release of an earlier run must not free the slot of the next one")
	}
	second()
	if len(*calls) != 0 {
		t.Errorf("with no DSCP rules a carrier run has nothing to write or remove, so it runs no firewall command, got %q", *calls)
	}
}
