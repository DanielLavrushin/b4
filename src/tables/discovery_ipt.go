package tables

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

const (
	discoveryChainIPT      = "B4_DISCOVERY"
	discoveryStampChainIPT = "B4_DISCOVERY_DSCP"
)

type discoveryIptBackend struct {
	legacy bool
}

func (b *discoveryIptBackend) name() string { return b.ipt4() }

func (b *discoveryIptBackend) ipt4() string {
	if b.legacy {
		return backendIPTablesLegacy
	}
	return backendIPTables
}

func (b *discoveryIptBackend) ipt6() string {
	if b.legacy {
		return backendIP6TablesLegacy
	}
	return backendIP6Tables
}

func (b *discoveryIptBackend) available() bool {
	return hasBinary(b.ipt4()) || hasBinary(b.ipt6())
}

func (b *discoveryIptBackend) takesSetValues(cfg *config.Config, v6 bool) (bool, error) {
	bin := b.ipt4()
	if v6 {
		bin = b.ipt6()
	}
	if !hasBinary(bin) || !hasBinary("ipset") || !dscpIptStampWorks(bin) {
		return false, nil
	}
	dscpIptProbeMu.Lock()
	recorded, known := dscpIptProbes[bin]
	dscpIptProbeMu.Unlock()
	if known {
		return recorded.err == nil && recorded.strikes == 0, nil
	}
	err := dscpIptCapability(NewIPTablesManager(cfg, b.legacy), bin)
	if err != nil && dscpIptProbeBusy(err) {
		return false, ErrDiscoveryDSCPPending
	}
	return err == nil, nil
}

func discoveryQueueAction(queueStart int, threads int) []string {
	if threads > 1 {
		return []string{"--queue-balance", fmt.Sprintf("%d:%d", queueStart, queueStart+threads-1), "--queue-bypass"}
	}
	return []string{"--queue-num", strconv.Itoa(queueStart), "--queue-bypass"}
}

func (b *discoveryIptBackend) apply(flowMark uint, injectedMark uint, queueStart int, threads int, stamp *discoveryStamp) error {
	loadKernelModules()

	for _, bin := range []string{b.ipt4(), b.ipt6()} {
		if !hasBinary(bin) {
			continue
		}
		_, _ = run(bin, "-w", "-t", "mangle", "-N", discoveryChainIPT)
		_, _ = run(bin, "-w", "-t", "mangle", "-F", discoveryChainIPT)

		flow := fmt.Sprintf("0x%x/0xffffffff", flowMark)
		injected := fmt.Sprintf("0x%x/0xffffffff", injectedMark)
		queueSpec := append([]string{bin, "-w", "-t", "mangle", "-A", discoveryChainIPT, "-m", "mark", "--mark", flow, "-j", "NFQUEUE"}, discoveryQueueAction(queueStart, threads)...)

		if _, err := run(bin, "-w", "-t", "mangle", "-A", discoveryChainIPT, "-m", "mark", "--mark", injected, "-j", "ACCEPT"); err != nil {
			return err
		}
		if _, err := run(bin, "-w", "-t", "mangle", "-A", discoveryChainIPT, "-m", "connmark", "--mark", flow, "-j", "MARK", "--set-mark", strconv.FormatUint(uint64(flowMark), 10)); err != nil {
			return err
		}
		if _, err := run(bin, "-w", "-t", "mangle", "-A", discoveryChainIPT, "-m", "mark", "--mark", flow, "-j", "CONNMARK", "--save-mark"); err != nil {
			return err
		}
		if _, err := run(queueSpec...); err != nil {
			return err
		}

		discoveryDelRuleLoop(bin, "OUTPUT", "-j", discoveryChainIPT)
		discoveryDelRuleLoop(bin, "PREROUTING", "-j", discoveryChainIPT)
		discoveryDelRuleLoop(bin, "OUTPUT", "-m", "mark", "--mark", flow, "-j", "ACCEPT")
		discoveryDelRuleLoop(bin, "PREROUTING", "-m", "mark", "--mark", flow, "-j", "ACCEPT")
		discoveryDelRuleLoop(bin, "OUTPUT", "-m", "mark", "--mark", injected, "-j", "ACCEPT")
		discoveryDelRuleLoop(bin, "PREROUTING", "-m", "mark", "--mark", injected, "-j", "ACCEPT")

		if _, err := run(bin, "-w", "-t", "mangle", "-I", "OUTPUT", "1", "-j", discoveryChainIPT); err != nil {
			return err
		}
		if _, err := run(bin, "-w", "-t", "mangle", "-I", "OUTPUT", "2", "-m", "mark", "--mark", flow, "-j", "ACCEPT"); err != nil {
			return err
		}
		if _, err := run(bin, "-w", "-t", "mangle", "-I", "OUTPUT", "3", "-m", "mark", "--mark", injected, "-j", "ACCEPT"); err != nil {
			return err
		}
		if _, err := run(bin, "-w", "-t", "mangle", "-I", "PREROUTING", "1", "-j", discoveryChainIPT); err != nil {
			return err
		}
		if _, err := run(bin, "-w", "-t", "mangle", "-I", "PREROUTING", "2", "-m", "mark", "--mark", flow, "-j", "ACCEPT"); err != nil {
			return err
		}
		if _, err := run(bin, "-w", "-t", "mangle", "-I", "PREROUTING", "3", "-m", "mark", "--mark", injected, "-j", "ACCEPT"); err != nil {
			return err
		}

		discoveryKeepOutOfQueueChain(bin, flow, injected)
	}

	return b.applyStamp(stamp, flowMark, injectedMark)
}

func (b *discoveryIptBackend) applyStamp(stamp *discoveryStamp, marks ...uint) error {
	specs := make([]string, len(marks))
	for i, mark := range marks {
		specs[i] = fmt.Sprintf("0x%x/0xffffffff", mark)
	}
	for _, bin := range []string{b.ipt4(), b.ipt6()} {
		if !hasBinary(bin) {
			continue
		}
		if err := discoveryIptStamp(bin, stamp, specs...); err != nil {
			return err
		}
	}
	return nil
}

func (b *discoveryIptBackend) clearStamp() error {
	var errs []error
	for _, bin := range []string{b.ipt4(), b.ipt6()} {
		if !hasBinary(bin) {
			continue
		}
		if err := discoveryIptDropStamp(bin); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func discoveryIptStamp(bin string, stamp *discoveryStamp, marks ...string) error {
	if err := discoveryIptDropStamp(bin); err != nil {
		return err
	}
	value, ok := stamp.write(dscpIptBinV6(bin))
	if !ok {
		return nil
	}
	loadKernelModuleList("xt_DSCP")
	_, _ = run(bin, "-w", "-t", "mangle", "-N", discoveryStampChainIPT)
	_, _ = run(bin, "-w", "-t", "mangle", "-F", discoveryStampChainIPT)
	for _, scope := range dscpIptScopes(stamp.ifaces) {
		for _, mark := range marks {
			spec := slices.Concat([]string{bin, "-w", "-t", "mangle", "-A", discoveryStampChainIPT}, scope,
				[]string{"-m", "mark", "--mark", mark, "-j", "DSCP", "--set-dscp", strconv.Itoa(value)})
			if out, err := run(spec...); err != nil {
				kmodNoteRejected("xt_DSCP", bin, out)
				return fmt.Errorf("%s rejected the rule that writes DSCP %d into Discovery's probes (%s). %s", bin, value, iptErrText(out, err), kmodHintAfterRejection([]string{"xt_DSCP"}))
			}
		}
	}
	listing, err := run(bin, "-w", "-t", "mangle", "-L", "POSTROUTING", "-n", "--line-numbers")
	if err != nil {
		return fmt.Errorf("%s could not read mangle POSTROUTING to place Discovery's DSCP rules: %s", bin, iptErrText(listing, err))
	}
	jump, _, _ := dscpJumpPlacement(listing)
	slots := []int{1}
	if jump > 0 {
		slots = []int{jump, jump + 2}
	}
	for _, slot := range slots {
		if out, err := run(bin, "-w", "-t", "mangle", "-I", "POSTROUTING", strconv.Itoa(slot), "-j", discoveryStampChainIPT); err != nil {
			return fmt.Errorf("%s could not jump to %s from mangle POSTROUTING: %s", bin, discoveryStampChainIPT, iptErrText(out, err))
		}
	}
	return nil
}

func discoveryIptDropStamp(bin string) error {
	discoveryDelRuleLoop(bin, "POSTROUTING", "-j", discoveryStampChainIPT)
	_, _ = run(bin, "-w", "-t", "mangle", "-F", discoveryStampChainIPT)
	out, err := run(bin, "-w", "-t", "mangle", "-X", discoveryStampChainIPT)
	if err == nil || iptReportsAbsent(out, err) || strings.Contains(iptErrText(out, err), "failed (No such file or directory)") {
		return nil
	}
	if present, known := iptChainPresence(bin, "mangle", discoveryStampChainIPT); known && !present {
		return nil
	}
	return fmt.Errorf("%s could not remove %s, which may still write an earlier run's DSCP value into Discovery's probes: %s", bin, discoveryStampChainIPT, iptErrText(out, err))
}

func discoveryKeepOutOfQueueChain(bin, flow, injected string) {
	for _, chain := range []struct{ table, name string }{{"mangle", iptChainName}, {"raw", iptRawChainName}} {
		if chain.table == "raw" && !RawTablePresent(bin) {
			continue
		}
		discoveryDelTableRuleLoop(bin, chain.table, chain.name, "-m", "mark", "--mark", flow, "-j", "RETURN")
		discoveryDelTableRuleLoop(bin, chain.table, chain.name, "-m", "mark", "--mark", injected, "-j", "RETURN")
		for _, mark := range []string{injected, flow} {
			if _, err := run(bin, "-w", "-t", chain.table, "-I", chain.name, "1", "-m", "mark", "--mark", mark, "-j", "RETURN"); err != nil {
				log.Tracef("Discovery: %s has no %s chain to keep mark %s out of the packet queue: %v", bin, chain.name, mark, err)
			}
		}
	}
}

func (b *discoveryIptBackend) clear(flowMark uint, injectedMark uint) {
	for _, bin := range []string{b.ipt4(), b.ipt6()} {
		if !hasBinary(bin) {
			continue
		}
		flow := fmt.Sprintf("0x%x/0xffffffff", flowMark)
		injected := fmt.Sprintf("0x%x/0xffffffff", injectedMark)

		discoveryDelRuleLoop(bin, "OUTPUT", "-m", "mark", "--mark", flow, "-j", "ACCEPT")
		discoveryDelRuleLoop(bin, "PREROUTING", "-m", "mark", "--mark", flow, "-j", "ACCEPT")
		discoveryDelRuleLoop(bin, "OUTPUT", "-m", "mark", "--mark", injected, "-j", "ACCEPT")
		discoveryDelRuleLoop(bin, "PREROUTING", "-m", "mark", "--mark", injected, "-j", "ACCEPT")
		discoveryDelRuleLoop(bin, "OUTPUT", "-j", discoveryChainIPT)
		discoveryDelRuleLoop(bin, "PREROUTING", "-j", discoveryChainIPT)
		discoveryDelRuleLoop(bin, iptChainName, "-m", "mark", "--mark", flow, "-j", "RETURN")
		discoveryDelRuleLoop(bin, iptChainName, "-m", "mark", "--mark", injected, "-j", "RETURN")
		if RawTablePresent(bin) {
			discoveryDelTableRuleLoop(bin, "raw", iptRawChainName, "-m", "mark", "--mark", flow, "-j", "RETURN")
			discoveryDelTableRuleLoop(bin, "raw", iptRawChainName, "-m", "mark", "--mark", injected, "-j", "RETURN")
		}
		_, _ = run(bin, "-w", "-t", "mangle", "-F", discoveryChainIPT)
		_, _ = run(bin, "-w", "-t", "mangle", "-X", discoveryChainIPT)
		if err := discoveryIptDropStamp(bin); err != nil {
			log.Warnf("Discovery: %v, so the next run does not start until it is gone", err)
		}
	}
}

func discoveryDelRuleLoop(bin string, chain string, ruleArgs ...string) {
	discoveryDelTableRuleLoop(bin, "mangle", chain, ruleArgs...)
}

func discoveryDelTableRuleLoop(bin, table, chain string, ruleArgs ...string) {
	args := append([]string{bin, "-w", "-t", table, "-D", chain}, ruleArgs...)
	for range 100 {
		if _, err := run(args...); err != nil {
			return
		}
	}
}
