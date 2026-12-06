package tables

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

const dnsTCPChainName = "B4_DNSTCP"

const nftDstnatPriority = -100

const nftDNSTCPFailStreak = 3

var (
	dnsTCPListenerReadyV4 atomic.Bool
	dnsTCPListenerReadyV6 atomic.Bool
	nftDNSTCPFailsV4      atomic.Int32
	nftDNSTCPFailsV6      atomic.Int32
)

func nftDNSTCPFails(v6 bool) *atomic.Int32 {
	if v6 {
		return &nftDNSTCPFailsV6
	}
	return &nftDNSTCPFailsV4
}

func nftDNSTCPWanted(cfg *config.Config, v6 bool) bool {
	return dnsTCPEnabledFamily(cfg, v6) && cfg.QueuesIPFamily(v6)
}

func nftDNSTCPExpected(cfg *config.Config, v6 bool) bool {
	return nftDNSTCPWanted(cfg, v6) && nftDNSTCPFails(v6).Load() == 0
}

func SetDNSTCPListenerReady(v4, v6 bool) {
	dnsTCPListenerReadyV4.Store(v4)
	dnsTCPListenerReadyV6.Store(v6)
}

func dnsTCPWanted(cfg *config.Config) bool {
	return cfg.DNSTCPInterceptEnabled() && !cfg.Queue.IsDiscovery
}

func dnsTCPEnabledFamily(cfg *config.Config, v6 bool) bool {
	if !dnsTCPWanted(cfg) {
		return false
	}
	if v6 {
		return dnsTCPListenerReadyV6.Load()
	}
	return dnsTCPListenerReadyV4.Load()
}

var (
	natRedirectMu    sync.Mutex
	natRedirectCache = map[string]bool{}
)

func hasNATRedirectSupport(ipt string, port int) bool {
	natRedirectMu.Lock()
	if result, ok := natRedirectCache[ipt]; ok {
		natRedirectMu.Unlock()
		return result
	}
	natRedirectMu.Unlock()

	im := &IPTablesManager{}
	supported, err := im.probeModuleInTempChain(ipt, "nat",
		[]string{"-p", "tcp", "--dport", "53", "-j", "REDIRECT", "--to-ports", fmt.Sprintf("%d", port)})
	if err != nil && dscpTransient(err.Error(), err) {
		log.Debugf("IPTABLES[%s]: another program held the firewall while b4 probed nat REDIRECT (%v), b4 probes again on the next pass", ipt, err)
		return false
	}

	natRedirectMu.Lock()
	natRedirectCache[ipt] = supported
	natRedirectMu.Unlock()

	if supported {
		log.Tracef("IPTABLES[%s]: nat REDIRECT is available", ipt)
	} else {
		log.Warnf("IPTABLES[%s]: nat REDIRECT unavailable (%v), DNS over TCP stays with the upstream resolver for this family", ipt, err)
	}
	return supported
}

func dnsTCPMarkAccept(cfg *config.Config) string {
	mark := cfg.MainInjectedMark()
	return fmt.Sprintf("0x%x/0x%x", mark, mark)
}

func dnsTCPJumpSpec() []string {
	return []string{"-p", "tcp", "--dport", "53", "-j", dnsTCPChainName}
}

func dnsTCPRedirectSpec(port int) []string {
	return []string{"-p", "tcp", "--dport", "53", "-j", "REDIRECT", "--to-ports", fmt.Sprintf("%d", port)}
}

func dnsTCPRulesPresent(ipt string, cfg *config.Config) bool {
	im := &IPTablesManager{}
	return iptDNSTCPIngressPresent(ipt, cfg.DNSTrustedInterfaces()) &&
		im.existsRule(ipt, "nat", "OUTPUT", dnsTCPJumpSpec()) &&
		im.existsRule(ipt, "nat", dnsTCPChainName, iptMarkReturn(dnsTCPMarkAccept(cfg))) &&
		im.existsRule(ipt, "nat", dnsTCPChainName, dnsTCPRedirectSpec(cfg.DNSTCPListenPort()))
}

func iptDNSTCPIngressPresent(ipt string, interfaces []string) bool {
	return iptDNSTCPIngressInstalled(ipt, interfaces) &&
		(len(interfaces) == 0 || !(&IPTablesManager{}).existsRule(ipt, "nat", "PREROUTING", dnsTCPJumpSpec()))
}

func iptDNSTCPIngressInstalled(ipt string, interfaces []string) bool {
	im := &IPTablesManager{}
	for _, spec := range iptDNSTCPIngressSpecs(interfaces) {
		if !im.existsRule(ipt, "nat", "PREROUTING", spec) {
			return false
		}
	}
	return true
}

func iptDNSTCPIngressSpecs(interfaces []string) [][]string {
	if len(interfaces) == 0 {
		return [][]string{dnsTCPJumpSpec()}
	}
	specs := make([][]string, 0, len(interfaces))
	for _, iface := range interfaces {
		specs = append(specs, iptDNSTCPIngressSpec(iface))
	}
	return specs
}

func iptDNSTCPIngressIfaces(ipt string) ([]string, error) {
	out, err := run(ipt, "-w", "-t", "nat", "-L", "PREROUTING", "-v", "-n")
	if err != nil {
		return nil, err
	}
	var interfaces []string
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		n := len(fields)
		if n >= 10 && fields[2] == dnsTCPChainName && fields[n-2] == "tcp" && fields[n-1] == "dpt:53" {
			if iface := fields[n-6]; !slices.Contains(interfaces, iface) {
				interfaces = append(interfaces, iface)
			}
		}
	}
	return interfaces, nil
}

func (im *IPTablesManager) pruneDNSTCPIngress(ipt string, keep []string) {
	im.delAll(ipt, "nat", "PREROUTING", dnsTCPJumpSpec())
	existing, err := iptDNSTCPIngressIfaces(ipt)
	if err != nil {
		log.Warnf("IPTABLES[%s]: could not list nat PREROUTING to remove the DNS-over-TCP jumps of interfaces no longer trusted: %v", ipt, err)
		return
	}
	for _, iface := range existing {
		if iface != "*" && !slices.Contains(keep, iface) {
			im.delAll(ipt, "nat", "PREROUTING", iptDNSTCPIngressSpec(iface))
		}
	}
}

func iptDNSTCPIngressSpec(iface string) []string {
	return append([]string{"-i", iface}, dnsTCPJumpSpec()...)
}

func dnsTCPLinkLocalReturnSpec() []string {
	return []string{"-d", "fe80::/10", "-j", "RETURN"}
}

func (manager *IPTablesManager) buildDNSTCPManifest(ipt string) ([]Chain, []Rule) {
	chains := []Chain{{manager: manager, IPT: ipt, Table: "nat", Name: dnsTCPChainName}}
	rules := []Rule{
		{manager: manager, IPT: ipt, Table: "nat", Chain: dnsTCPChainName, Action: "I", Spec: iptMarkReturn(dnsTCPMarkAccept(manager.cfg))},
		{manager: manager, IPT: ipt, Table: "nat", Chain: dnsTCPChainName, Action: "A",
			Spec: dnsTCPRedirectSpec(manager.cfg.DNSTCPListenPort())},
	}
	for _, spec := range iptDNSTCPIngressSpecs(manager.cfg.DNSTrustedInterfaces()) {
		rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "nat", Chain: "PREROUTING", Action: "I", Spec: spec})
	}
	rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "nat", Chain: "OUTPUT", Action: "I", Spec: dnsTCPJumpSpec()})
	if strings.HasPrefix(ipt, "ip6") {
		rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "nat", Chain: dnsTCPChainName, Action: "I", Spec: dnsTCPLinkLocalReturnSpec()})
	}
	return chains, rules
}

func (im *IPTablesManager) teardownDNSTCPChain(ipt string) bool {
	im.delAll(ipt, "nat", "PREROUTING", dnsTCPJumpSpec())
	im.delAll(ipt, "nat", "OUTPUT", dnsTCPJumpSpec())
	if present, known := iptChainPresence(ipt, "nat", dnsTCPChainName); !present {
		return known
	}
	for _, iface := range im.cfg.DNSTrustedInterfaces() {
		im.delAll(ipt, "nat", "PREROUTING", iptDNSTCPIngressSpec(iface))
	}
	iptDeleteMatchingJumps(ipt, "nat", "PREROUTING", "DNS over TCP: delete jump PREROUTING->"+dnsTCPChainName,
		func(target string) bool { return target == dnsTCPChainName })
	_, _ = run(ipt, "-w", "-t", "nat", "-F", dnsTCPChainName)
	if _, err := run(ipt, "-w", "-t", "nat", "-X", dnsTCPChainName); err == nil {
		return true
	}
	present, known := iptChainPresence(ipt, "nat", dnsTCPChainName)
	return known && !present
}

const (
	nftDNSTCPTableName  = "b4_dnsnat"
	nftDNSTCPTableName6 = "b4_dnsnat6"
	nftDNSTCPPreChain   = "dnstcp_pre"
	nftDNSTCPOutChain   = "dnstcp_out"
)

func nftDNSTCPTable(v6 bool) (family, table string) {
	if v6 {
		return "ip6", nftDNSTCPTableName6
	}
	return "ip", nftDNSTCPTableName
}

func (n *NFTablesManager) dnsTCPTableExists() bool {
	out, err := n.runNft("list", "tables")
	if err != nil {
		return false
	}
	return strings.Contains(out, nftDNSTCPTableName) || strings.Contains(out, nftDNSTCPTableName6)
}

func (n *NFTablesManager) dnsTCPFamilyExists(v6 bool) bool {
	present, _ := n.dnsTCPFamilyPresence(v6)
	return present
}

func (n *NFTablesManager) dnsTCPFamilyPresence(v6 bool) (present, known bool) {
	out, err := n.runNft("list", "tables")
	if err != nil {
		return false, false
	}
	family, table := nftDNSTCPTable(v6)
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "table" && f[1] == family && f[2] == table {
			return true, true
		}
	}
	return false, true
}

func (n *NFTablesManager) dnsTCPFamilyIntact(v6 bool, mark uint, port int) bool {
	if !n.dnsTCPFamilyExists(v6) {
		return false
	}
	family, table := nftDNSTCPTable(v6)
	for _, chain := range []string{nftDNSTCPPreChain, nftDNSTCPOutChain} {
		out, err := n.runNft("list", "chain", family, table, chain)
		if err != nil || !nftDNSTCPChainIntact(out, mark, n.nftDNSTCPRedirects(chain, port)) {
			return false
		}
	}
	return true
}

func nftMarkReturns(fields []string, mark uint) bool {
	if len(fields) != 7 || fields[0] != "meta" || fields[1] != "mark" || fields[2] != "&" || fields[4] != "==" || fields[6] != "return" {
		return false
	}
	mask, err1 := strconv.ParseUint(fields[3], 0, 32)
	value, err2 := strconv.ParseUint(fields[5], 0, 32)
	return err1 == nil && err2 == nil && mask == uint64(mark) && value == uint64(mark)
}

func nftDNSTCPRedirectRule(port int) []string {
	return []string{"tcp", "dport", "53", "redirect", "to", fmt.Sprintf(":%d", port)}
}

func (n *NFTablesManager) nftDNSTCPRedirects(chain string, port int) [][]string {
	if n.dnsTCPOutputOnly && chain == nftDNSTCPPreChain {
		return nil
	}
	interfaces := n.cfg.DNSTrustedInterfaces()
	if chain == nftDNSTCPOutChain || len(interfaces) == 0 {
		return [][]string{nftDNSTCPRedirectRule(port)}
	}
	var redirects [][]string
	for _, iface := range interfaces {
		redirects = append(redirects, append([]string{"iifname", strconv.Quote(iface)}, nftDNSTCPRedirectRule(port)...))
	}
	return redirects
}

func nftDNSTCPChainIntact(listing string, mark uint, redirects [][]string) bool {
	seenReturn := false
	for _, line := range strings.Split(listing, "\n") {
		fields := strings.Fields(line)
		if nftMarkReturns(fields, mark) {
			seenReturn = true
		}
		if slices.Contains(fields, "redirect") {
			if !seenReturn || len(redirects) == 0 || !slices.Equal(fields, redirects[0]) {
				return false
			}
			redirects = redirects[1:]
		}
	}
	return seenReturn && len(redirects) == 0
}

func (n *NFTablesManager) applyDNSTCPFamily(v6 bool) error {
	family, table := nftDNSTCPTable(v6)
	mark := fmt.Sprintf("0x%x", n.cfg.MainInjectedMark())

	if _, err := n.runNft("add", "table", family, table); err != nil {
		return fmt.Errorf("failed to create nftables dns nat table (%s): %w", family, err)
	}

	for _, c := range []struct{ chain, hook string }{
		{nftDNSTCPPreChain, "prerouting"},
		{nftDNSTCPOutChain, "output"},
	} {
		chain, hook := c.chain, c.hook
		if _, err := n.runNft("add", "chain", family, table, chain,
			fmt.Sprintf("{ type nat hook %s priority %d ; policy accept ; }", hook, nftDstnatPriority)); err != nil {
			return fmt.Errorf("failed to create nat %s chain (%s): %w", hook, family, err)
		}
		if _, err := n.runNft("flush", "chain", family, table, chain); err != nil {
			return fmt.Errorf("failed to flush nat %s chain (%s): %w", hook, family, err)
		}
		if _, err := n.runNft("add", "rule", family, table, chain,
			"meta", "mark", "&", mark, "==", mark, "return"); err != nil {
			return fmt.Errorf("failed to add dns tcp mark-bypass rule (%s): %w", family, err)
		}
		if v6 {
			if _, err := n.runNft("add", "rule", family, table, chain, "ip6", "daddr", "fe80::/10", "return"); err != nil {
				return fmt.Errorf("failed to add dns tcp link-local bypass rule (%s): %w", family, err)
			}
		}
		for _, redirect := range n.nftDNSTCPRedirects(chain, n.cfg.DNSTCPListenPort()) {
			if _, err := n.runNft(append([]string{"add", "rule", family, table, chain}, redirect...)...); err != nil {
				return fmt.Errorf("failed to add dns tcp redirect rule (%s): %w", family, err)
			}
		}
	}
	return nil
}

func (n *NFTablesManager) ApplyDNSTCP() error {
	if !dnsTCPWanted(n.cfg) {
		return nil
	}

	log.Tracef("NFTABLES: adding DNS-over-TCP redirect rules")

	applied := make([]string, 0, 2)
	for _, v6 := range []bool{false, true} {
		if !nftDNSTCPWanted(n.cfg, v6) {
			nftDNSTCPFails(v6).Store(0)
			continue
		}
		if err := n.buildDNSTCPFamily(v6); err != nil {
			nftDNSTCPFails(v6).Store(1)
			log.Warnf("NFTABLES: %v, DNS over TCP stays with the upstream resolver for this family", err)
			continue
		}
		nftDNSTCPFails(v6).Store(0)
		family, _ := nftDNSTCPTable(v6)
		applied = append(applied, family)
	}

	if len(applied) > 0 {
		log.Infof("NFTABLES: DNS over TCP redirected to b4 on port %d (%s)", n.cfg.DNSTCPListenPort(), strings.Join(applied, ", "))
	}
	return nil
}

func (n *NFTablesManager) buildDNSTCPFamily(v6 bool) error {
	if err := n.applyDNSTCPFamily(v6); err != nil {
		n.clearDNSTCPFamily(v6)
		return err
	}
	return nil
}

func (n *NFTablesManager) retryFailedDNSTCP() {
	for _, v6 := range []bool{false, true} {
		fails := nftDNSTCPFails(v6)
		if failed := fails.Load(); failed == 0 || failed >= nftDNSTCPFailStreak || !nftDNSTCPWanted(n.cfg, v6) {
			continue
		}
		if err := n.buildDNSTCPFamily(v6); err != nil {
			if fails.Add(1) < nftDNSTCPFailStreak {
				log.Tracef("NFTABLES: %v, the tables monitor tries again", err)
			} else {
				log.Warnf("NFTABLES: %v, DNS over TCP stays with the upstream resolver for this family until b4 rebuilds its rules", err)
			}
			continue
		}
		fails.Store(0)
		family, _ := nftDNSTCPTable(v6)
		log.Infof("NFTABLES: DNS over TCP redirected to b4 on port %d (%s)", n.cfg.DNSTCPListenPort(), family)
	}
}

func (n *NFTablesManager) clearDNSTCPFamily(v6 bool) bool {
	if present, known := n.dnsTCPFamilyPresence(v6); !present {
		return known
	}
	family, table := nftDNSTCPTable(v6)
	if _, err := n.runNft("flush", "table", family, table); err != nil {
		log.Errorf("Failed to flush nftables dns nat table (%s): %v", family, err)
	}
	time.Sleep(30 * time.Millisecond)
	if _, err := n.runNft("delete", "table", family, table); err != nil {
		log.Errorf("Failed to delete nftables dns nat table (%s): %v", family, err)
		return false
	}
	return true
}

func (n *NFTablesManager) ClearDNSTCP() {
	if !n.dnsTCPTableExists() {
		return
	}
	log.Tracef("NFTABLES: clearing DNS-over-TCP redirect rules")
	n.clearDNSTCPFamily(false)
	n.clearDNSTCPFamily(true)
}
