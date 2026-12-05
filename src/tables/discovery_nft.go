package tables

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

const (
	discoveryChainNFT      = "b4_discovery"
	discoveryStampChainNFT = "b4_discovery_dscp"
)

type discoveryNftBackend struct{}

func (b *discoveryNftBackend) name() string    { return backendNFTables }
func (b *discoveryNftBackend) available() bool { return hasBinary("nft") }

func (b *discoveryNftBackend) takesSetValues(_ *config.Config, _ bool) (bool, error) {
	usable, known := dscpNftSetsUsable()
	if !known {
		return false, ErrDiscoveryDSCPPending
	}
	return usable, nil
}

func (b *discoveryNftBackend) ensureBase() error {
	loadKernelModules()
	if err := runEnsure("nft", "add", "table", "inet", nftTableName); err != nil {
		return fmt.Errorf("failed to create table %s: %w", nftTableName, err)
	}
	for _, hook := range []string{"prerouting", "output"} {
		spec := fmt.Sprintf("{ type filter hook %s priority %d ; policy accept ; }", hook, nftBaseChainPriority)
		if err := runEnsure("nft", "add", "chain", "inet", nftTableName, hook, spec); err != nil {
			return fmt.Errorf("failed to create %s chain: %w", hook, err)
		}
	}
	return nil
}

func (b *discoveryNftBackend) apply(flowMark uint, injectedMark uint, queueStart int, threads int, stamp *discoveryStamp) error {
	if err := b.ensureBase(); err != nil {
		return err
	}
	if err := runEnsure("nft", "add", "chain", "inet", nftTableName, discoveryChainNFT); err != nil {
		return fmt.Errorf("failed to create discovery chain: %w", err)
	}
	if _, err := run("nft", "flush", "chain", "inet", nftTableName, discoveryChainNFT); err != nil {
		return fmt.Errorf("failed to flush discovery chain: %w", err)
	}

	queueExpr := fmt.Sprintf("queue num %d bypass", queueStart)
	if threads > 1 {
		queueExpr = fmt.Sprintf("queue num %d-%d bypass", queueStart, queueStart+threads-1)
	}

	flowHex := fmt.Sprintf("0x%x", flowMark)
	injectedHex := fmt.Sprintf("0x%x", injectedMark)
	queueTokens := strings.Fields(queueExpr)

	rules := [][]string{
		{"add", "rule", "inet", nftTableName, discoveryChainNFT, "meta", "mark", injectedHex, "accept"},
		{"add", "rule", "inet", nftTableName, discoveryChainNFT, "ct", "mark", flowHex, "meta", "mark", "set", "ct", "mark"},
		{"add", "rule", "inet", nftTableName, discoveryChainNFT, "meta", "mark", flowHex, "ct", "mark", "set", "mark"},
	}
	queueRule := append([]string{"add", "rule", "inet", nftTableName, discoveryChainNFT, "meta", "mark", flowHex}, queueTokens...)
	rules = append(rules, queueRule)

	for _, r := range rules {
		if _, err := run(append([]string{"nft"}, r...)...); err != nil {
			return err
		}
	}

	b.deleteDiscoveryRulesFromChain("output", flowMark, injectedMark)
	b.deleteDiscoveryRulesFromChain("prerouting", flowMark, injectedMark)

	if _, err := run("nft", "insert", "rule", "inet", nftTableName, "output", "meta", "mark", injectedHex, "accept"); err != nil {
		return err
	}
	if _, err := run("nft", "insert", "rule", "inet", nftTableName, "output", "meta", "mark", flowHex, "accept"); err != nil {
		return err
	}
	if _, err := run("nft", "insert", "rule", "inet", nftTableName, "output", "jump", discoveryChainNFT); err != nil {
		return err
	}
	if _, err := run("nft", "insert", "rule", "inet", nftTableName, "prerouting", "meta", "mark", injectedHex, "accept"); err != nil {
		return err
	}
	if _, err := run("nft", "insert", "rule", "inet", nftTableName, "prerouting", "meta", "mark", flowHex, "accept"); err != nil {
		return err
	}
	if _, err := run("nft", "insert", "rule", "inet", nftTableName, "prerouting", "jump", discoveryChainNFT); err != nil {
		return err
	}
	b.keepOutOfQueueChain(flowHex, injectedHex, flowMark, injectedMark)
	return b.applyStamp(stamp, flowMark, injectedMark)
}

func (b *discoveryNftBackend) applyStamp(stamp *discoveryStamp, marks ...uint) error {
	if err := b.dropStamp(); err != nil {
		return err
	}
	if stamp == nil {
		return nil
	}
	if out, err := runNftStdin(discoveryNftStampScript(stamp, marks...)); err != nil {
		_ = b.dropStamp()
		return fmt.Errorf("nftables rejected the chain that writes DSCP values into Discovery's probes: %s", iptErrText(out, err))
	}
	return nil
}

func (b *discoveryNftBackend) clearStamp() error {
	err := b.dropStamp()
	b.dropTableIfEmpty()
	return err
}

func discoveryNftStampScript(stamp *discoveryStamp, marks ...uint) string {
	var b strings.Builder
	fmt.Fprintf(&b, "add table inet %s\n", nftTableName)
	fmt.Fprintf(&b, "add chain inet %s %s { type filter hook postrouting priority %d ; policy accept ; }\n", nftTableName, discoveryStampChainNFT, dscpNftPriority+1)
	scopes := []string{""}
	if len(stamp.ifaces) > 0 {
		scopes = scopes[:0]
		for _, iface := range stamp.ifaces {
			scopes = append(scopes, fmt.Sprintf("oifname %q ", iface))
		}
	}
	for _, scope := range scopes {
		for _, m := range marks {
			mark := fmt.Sprintf("0x%x", m)
			if value, ok := stamp.write(false); ok {
				fmt.Fprintf(&b, "add rule inet %s %s %smeta mark %s meta nfproto ipv4 ip dscp set %d\n", nftTableName, discoveryStampChainNFT, scope, mark, value)
			}
			if value, ok := stamp.write(true); ok {
				fmt.Fprintf(&b, "add rule inet %s %s %smeta mark %s meta nfproto ipv6 ip6 dscp set %d\n", nftTableName, discoveryStampChainNFT, scope, mark, value)
			}
		}
	}
	return b.String()
}

func (b *discoveryNftBackend) dropStamp() error {
	_, _ = run("nft", "flush", "chain", "inet", nftTableName, discoveryStampChainNFT)
	out, err := run("nft", "delete", "chain", "inet", nftTableName, discoveryStampChainNFT)
	if err == nil || strings.Contains(out, "No such file or directory") {
		return nil
	}
	return fmt.Errorf("nftables could not remove the chain %s, which may still write an earlier run's DSCP value into Discovery's probes: %s", discoveryStampChainNFT, iptErrText(out, err))
}

func (b *discoveryNftBackend) keepOutOfQueueChain(flowHex, injectedHex string, flowMark, injectedMark uint) {
	for _, chain := range []string{nftChainName, nftRawPreChain, nftRawOutChain} {
		b.deleteDiscoveryRulesFromChain(chain, flowMark, injectedMark)
		for _, mark := range []string{injectedHex, flowHex} {
			if _, err := run("nft", "insert", "rule", "inet", nftTableName, chain, "meta", "mark", mark, "return"); err != nil {
				log.Tracef("Discovery: no %s chain to keep mark %s out of the packet queue: %v", chain, mark, err)
			}
		}
	}
}

func (b *discoveryNftBackend) clear(flowMark uint, injectedMark uint) {
	b.deleteDiscoveryRulesFromChain(nftChainName, flowMark, injectedMark)
	b.deleteDiscoveryRulesFromChain(nftRawPreChain, flowMark, injectedMark)
	b.deleteDiscoveryRulesFromChain(nftRawOutChain, flowMark, injectedMark)
	b.deleteDiscoveryRulesFromChain("output", flowMark, injectedMark)
	b.deleteDiscoveryRulesFromChain("prerouting", flowMark, injectedMark)
	_, _ = run("nft", "flush", "chain", "inet", nftTableName, discoveryChainNFT)
	_, _ = run("nft", "delete", "chain", "inet", nftTableName, discoveryChainNFT)
	if err := b.dropStamp(); err != nil {
		log.Warnf("Discovery: %v, so the next run does not start until it is gone", err)
	}
	b.dropTableIfEmpty()
}

func (b *discoveryNftBackend) dropTableIfEmpty() {
	out, err := run("nft", "list", "table", "inet", nftTableName)
	if err != nil {
		return
	}
	if !nftTableIsEmpty(out) {
		return
	}
	_, _ = run("nft", "delete", "table", "inet", nftTableName)
}

func nftTableIsEmpty(listing string) bool {
	for _, line := range strings.Split(listing, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "", line == "}", line == "{":
			continue
		case strings.HasPrefix(line, "table "):
			continue
		case strings.HasPrefix(line, "chain "):
			if isDiscoveryBaseChain(line) {
				continue
			}
			return false
		case strings.HasPrefix(line, "type ") && strings.Contains(line, " hook "):
			continue
		}
		return false
	}
	return true
}

func isDiscoveryBaseChain(declaration string) bool {
	fields := strings.Fields(declaration)
	if len(fields) < 2 {
		return false
	}
	return fields[1] == "prerouting" || fields[1] == "output"
}

func (b *discoveryNftBackend) deleteDiscoveryRulesFromChain(chain string, flowMark uint, injectedMark uint) {
	out, err := run("nft", "-a", "list", "chain", "inet", nftTableName, chain)
	if err != nil {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		verdict := strings.Contains(line, "accept") || strings.Contains(line, "return")
		isDiscovery := strings.Contains(line, "jump "+discoveryChainNFT) ||
			(verdict && nftLineHasMark(line, flowMark)) ||
			(verdict && nftLineHasMark(line, injectedMark))
		if !isDiscovery {
			continue
		}
		idx := strings.Index(line, "# handle ")
		if idx < 0 {
			continue
		}
		handle := strings.TrimSpace(line[idx+len("# handle "):])
		if handle == "" {
			continue
		}
		_, _ = run("nft", "delete", "rule", "inet", nftTableName, chain, "handle", handle)
	}
}

func nftLineHasMark(line string, mark uint) bool {
	rest := line
	for {
		idx := strings.Index(rest, "mark ")
		if idx < 0 {
			return false
		}
		rest = rest[idx+len("mark "):]
		field := rest
		if cut := strings.IndexAny(field, " \t"); cut >= 0 {
			field = field[:cut]
		}
		if parseNftNumber(field) == uint64(mark) {
			return true
		}
	}
}

func parseNftNumber(field string) uint64 {
	base := 10
	if lower := strings.ToLower(field); strings.HasPrefix(lower, "0x") {
		field = field[2:]
		base = 16
	}
	v, err := strconv.ParseUint(field, base, 64)
	if err != nil {
		return ^uint64(0)
	}
	return v
}
