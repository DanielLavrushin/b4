package tables

import (
	"fmt"

	"github.com/daniellavrushin/b4/config"
)

const (
	routeNftBlockFwd = "block_fwd"
	routeNftBlockOut = "block_out"
)

func routeEnsureBlockRule(be routeBackend, cfg *config.Config, set *config.SetConfig, st routeState, sources []string) error {
	for _, f := range routeEnabledSets(cfg, st) {
		if err := be.ensureIPSet(f.name, f.v6); err != nil {
			return err
		}
	}
	if err := routePrepareSourceIPs(be, cfg, set); err != nil {
		return err
	}

	gate := routeSetDeviceGate(cfg, set)
	routeWarnDeviceGate(set.Name, gate)
	sourceScoped := routeSetIsSourceScoped(set)
	switch be.name() {
	case backendNFTables:
		if err := ensureBlockBaseNft(); err != nil {
			return err
		}
		if err := be.ensureChain(st.chainPre, true); err != nil {
			return err
		}
		be.flushChain(st.chainPre, true)
		if err := routeSourceIPGuard(be, cfg, set, st.chainPre, "filter"); err != nil {
			return err
		}
		routeAddBlacklistGate(be, "filter", st.chainPre, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled, gate)
		if err := routeCollectedGuard(be, cfg, set, st, st.chainPre); err != nil {
			return err
		}
		for _, f := range routeEnabledSets(cfg, st) {
			addBlockRuleNft(st.chainPre, f.v6, f.name, st.blockAction, sources)
		}
		ensureBlockJumpNft(routeNftBlockFwd, st.chainPre, gate)
		if sourceScoped {
			deleteNftJumpRules(routeNftTable, routeNftBlockOut, st.chainPre)
		} else {
			ensureBlockJumpNft(routeNftBlockOut, st.chainPre, routeDeviceGate{})
		}
	default:
		legacy := isLegacyIptBackend(be)
		if err := ensureBlockChainIpt(st.chainPre, legacy); err != nil {
			return err
		}
		if err := routeSourceIPGuard(be, cfg, set, st.chainPre, "filter"); err != nil {
			return err
		}
		routeAddBlacklistGate(be, "filter", st.chainPre, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled, gate)
		if err := routeCollectedGuard(be, cfg, set, st, st.chainPre); err != nil {
			return err
		}
		for _, f := range routeEnabledSets(cfg, st) {
			addBlockRuleIpt(f.v6, st.chainPre, f.name, st.blockAction, sources, legacy)
		}
		ensureBlockJumpIpt("FORWARD", st.chainPre, legacy, false, gate)
		if sourceScoped {
			deleteBlockJumpIpt("OUTPUT", st.chainPre, legacy)
		} else {
			ensureBlockJumpIpt("OUTPUT", st.chainPre, legacy, false, routeDeviceGate{})
		}
	}
	return nil
}

func routeCleanupBlockRule(be routeBackend, st routeState, keepSets bool) {
	switch be.name() {
	case backendNFTables:
		deleteNftJumpRules(routeNftTable, routeNftBlockFwd, st.chainPre)
		deleteNftJumpRules(routeNftTable, routeNftBlockOut, st.chainPre)
		be.flushChain(st.chainPre, true)
		be.deleteChain(st.chainPre, true)
	default:
		legacy := isLegacyIptBackend(be)
		deleteBlockJumpIpt("FORWARD", st.chainPre, legacy)
		deleteBlockJumpIpt("OUTPUT", st.chainPre, legacy)
		flushDeleteBlockChainIpt(st.chainPre, legacy)
	}

	routeDropSets(be, st, keepSets)
}

func ensureBlockBaseNft() error {
	if err := runEnsure("nft", "add", "chain", "inet", routeNftTable, routeNftBlockFwd,
		"{", "type", "filter", "hook", "forward", "priority", "-150", ";", "policy", "accept", ";", "}"); err != nil {
		return fmt.Errorf("ensure block forward chain: %w", err)
	}
	if err := runEnsure("nft", "add", "chain", "inet", routeNftTable, routeNftBlockOut,
		"{", "type", "filter", "hook", "output", "priority", "-150", ";", "policy", "accept", ";", "}"); err != nil {
		return fmt.Errorf("ensure block output chain: %w", err)
	}
	return nil
}

func addBlockRuleNft(chain string, v6 bool, setName, action string, sources []string) {
	emit := func(sn, src string) {
		daddr := []string{"ip", "daddr", "@" + sn}
		if v6 {
			daddr = []string{"ip6", "daddr", "@" + sn}
		}

		base := []string{"nft", "add", "rule", "inet", routeNftTable, chain}
		if src != "" {
			base = append(base, "iifname", fmt.Sprintf("%q", src))
		}

		switch action {
		case config.BlockActionReject:
			rst := append(append([]string{}, base...), "meta", "l4proto", "tcp")
			rst = append(rst, daddr...)
			rst = append(rst, "reject", "with", "tcp", "reset")
			runLogged("routing: add block reset "+chain, rst...)
			rej := append(append([]string{}, base...), daddr...)
			rej = append(rej, "reject", "with", "icmpx", "type", "port-unreachable")
			runLogged("routing: add block reject "+chain, rej...)
		default:
			args := append(append([]string{}, base...), daddr...)
			args = append(args, "drop")
			runLogged("routing: add block drop "+chain, args...)
		}
	}

	for _, sn := range []string{setName, routeNftDynSet(setName)} {
		for _, src := range routeSourcesOrAny(sources) {
			emit(sn, src)
		}
	}
}

func ensureBlockJumpNft(base, target string, gate routeDeviceGate) {
	deleteNftJumpRules(routeNftTable, base, target)
	nftEmitGatedJump(base, target, false, gate)
}

func ensureBlockChainIpt(chain string, legacy bool) error {
	if err := iptCreateChain("filter", chain, legacy); err != nil {
		return err
	}
	flushBlockChainIpt(chain, legacy)
	return nil
}

func flushBlockChainIpt(chain string, legacy bool) {
	for _, v6 := range []bool{false, true} {
		cmd := iptCmdFor(v6, legacy)
		if !hasBinary(cmd) {
			continue
		}
		runLogged("routing: flush block chain "+chain, cmd, "-w", "-t", "filter", "-F", chain)
	}
}

func flushDeleteBlockChainIpt(chain string, legacy bool) {
	for _, v6 := range []bool{false, true} {
		cmd := iptCmdFor(v6, legacy)
		if !hasBinary(cmd) {
			continue
		}
		runLogged("routing: flush block chain "+chain, cmd, "-w", "-t", "filter", "-F", chain)
		runLogged("routing: delete block chain "+chain, cmd, "-w", "-t", "filter", "-X", chain)
	}
}

func addBlockRuleIpt(v6 bool, chain, setName, action string, sources []string, legacy bool) {
	cmd := iptCmdFor(v6, legacy)
	if !hasBinary(cmd) {
		return
	}

	emit := func(src string) {
		match := []string{cmd, "-w", "-t", "filter", "-A", chain}
		if src != "" {
			match = append(match, "-i", src)
		}
		match = append(match, "-m", "set", "--match-set", setName, "dst")

		switch action {
		case config.BlockActionReject:
			rst := []string{cmd, "-w", "-t", "filter", "-A", chain}
			if src != "" {
				rst = append(rst, "-i", src)
			}
			rst = append(rst, "-p", "tcp", "-m", "set", "--match-set", setName, "dst",
				"-j", "REJECT", "--reject-with", "tcp-reset")
			runLogged("routing: add block reset "+chain, rst...)
			icmpReject := "icmp-port-unreachable"
			if v6 {
				icmpReject = "icmp6-port-unreachable"
			}
			rej := append(append([]string{}, match...), "-j", "REJECT", "--reject-with", icmpReject)
			runLogged("routing: add block reject "+chain, rej...)
		default:
			args := append(append([]string{}, match...), "-j", "DROP")
			runLogged("routing: add block drop "+chain, args...)
		}
	}

	for _, src := range routeSourcesOrAny(sources) {
		emit(src)
	}
}

func ensureBlockJumpIpt(parent, chain string, legacy, insertTop bool, gate routeDeviceGate) {
	for _, v6 := range []bool{false, true} {
		cmd := iptCmdFor(v6, legacy)
		if !hasBinary(cmd) {
			continue
		}
		iptDeleteJumpsTo(cmd, "filter", parent, chain)
		iptEmitGatedJump(cmd, "filter", parent, chain, insertTop, gate)
	}
}

func deleteBlockJumpIpt(parent, chain string, legacy bool) {
	for _, v6 := range []bool{false, true} {
		cmd := iptCmdFor(v6, legacy)
		if !hasBinary(cmd) {
			continue
		}
		iptDeleteJumpsTo(cmd, "filter", parent, chain)
	}
}
