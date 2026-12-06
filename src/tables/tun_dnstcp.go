package tables

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

type tunDNSTCP struct {
	cfg       *config.Config
	backend   string
	port      int
	mark      uint
	trusted   string
	localOnly bool
	v4, v6    bool
}

var (
	tunDNSTCPApplied atomic.Pointer[tunDNSTCP]
	tunDNSTCPStale   = map[bool][]*tunDNSTCP{}
	tunLocalOnly     atomic.Bool
)

func SetTUNLocalOnly(localOnly bool) {
	tunLocalOnly.Store(localOnly)
}

func ApplyDNSTCPOnly(cfg *config.Config) error {
	if cfg.System.Tables.SkipSetup {
		return nil
	}
	rulesMu.Lock()
	defer rulesMu.Unlock()
	if tunFirewallClosed.Load() {
		return nil
	}
	_, err := syncTUNDNSTCP(cfg, "")
	return err
}

func tunDNSTCPWanted(cfg *config.Config) bool {
	return nftDNSTCPWanted(cfg, false) || nftDNSTCPWanted(cfg, true)
}

func tunDNSTCPWant(cfg *config.Config, backend string) *tunDNSTCP {
	loadKernelModules()
	st := &tunDNSTCP{
		cfg:       cfg,
		backend:   backend,
		port:      cfg.DNSTCPListenPort(),
		mark:      cfg.MainInjectedMark(),
		trusted:   strings.Join(cfg.DNSTrustedInterfaces(), ","),
		localOnly: tunLocalOnly.Load(),
	}
	for _, v6 := range []bool{false, true} {
		on := nftDNSTCPWanted(cfg, v6)
		if on && backend != backendNFTables {
			_, bin := st.ipt(v6)
			on = hasBinary(bin) && hasNATRedirectSupport(bin, st.port)
		}
		if v6 {
			st.v6 = on
		} else {
			st.v4 = on
		}
	}
	if !st.v4 && !st.v6 {
		return nil
	}
	return st
}

func (st *tunDNSTCP) same(other *tunDNSTCP) bool {
	if st == nil || other == nil {
		return st == other
	}
	a, b := *st, *other
	a.cfg, b.cfg = nil, nil
	return a == b
}

func (st *tunDNSTCP) has(v6 bool) bool {
	if st == nil {
		return false
	}
	if v6 {
		return st.v6
	}
	return st.v4
}

func (st *tunDNSTCP) nft() *NFTablesManager {
	return &NFTablesManager{cfg: st.cfg, dnsTCPOutputOnly: st.localOnly}
}

func (st *tunDNSTCP) ipt(v6 bool) (*IPTablesManager, string) {
	im := NewIPTablesManager(st.cfg, st.backend == backendIPTablesLegacy)
	if v6 {
		return im, im.ip6tablesBin()
	}
	return im, im.iptablesBin()
}

func (st *tunDNSTCP) manifest(v6 bool) (*IPTablesManager, string, []Chain, []Rule) {
	im, bin := st.ipt(v6)
	chains, rules := im.buildDNSTCPManifest(bin)
	if st.localOnly {
		rules = slices.DeleteFunc(rules, func(r Rule) bool { return r.Chain == "PREROUTING" })
	}
	return im, bin, chains, rules
}

func (st *tunDNSTCP) build(v6 bool) error {
	if st.backend == backendNFTables {
		return st.nft().buildDNSTCPFamily(v6)
	}
	im, bin, chains, rules := st.manifest(v6)
	if err := (Manifest{Chains: chains, Rules: rules}).Apply(); err != nil {
		im.teardownDNSTCPChain(bin)
		return err
	}
	return nil
}

func (st *tunDNSTCP) dropLeftover(v6 bool) {
	if st.backend == backendNFTables {
		st.nft().clearDNSTCPFamily(v6)
		return
	}
	im, bin := st.ipt(v6)
	if im.existsChain(bin, "nat", dnsTCPChainName) {
		im.teardownDNSTCPChain(bin)
	}
}

func (st *tunDNSTCP) present(v6 bool) bool {
	if st.backend == backendNFTables {
		return st.nft().dnsTCPFamilyIntact(v6, st.mark, st.port)
	}
	im, _, _, rules := st.manifest(v6)
	for _, r := range rules {
		if !im.existsRule(r.IPT, r.Table, r.Chain, r.Spec) {
			return false
		}
	}
	return true
}

func (st *tunDNSTCP) lost(v6 bool) bool {
	return st.has(v6) && nftDNSTCPFails(v6).Load() == 0 && !st.present(v6)
}

func (st *tunDNSTCP) leftover(v6 bool) (present, known bool) {
	if st.backend == backendNFTables {
		return st.nft().dnsTCPFamilyPresence(v6)
	}
	_, bin := st.ipt(v6)
	return iptChainPresence(bin, "nat", dnsTCPChainName)
}

func (st *tunDNSTCP) removeStale(want *tunDNSTCP, v6 bool) bool {
	if st.backend == backendNFTables {
		return want.has(v6) || st.nft().clearDNSTCPFamily(v6)
	}
	im, bin, _, old := st.manifest(v6)
	if !want.has(v6) {
		return im.teardownDNSTCPChain(bin)
	}
	_, _, _, keep := want.manifest(v6)
	gone := true
	for _, r := range old {
		if !slices.ContainsFunc(keep, func(k Rule) bool {
			return k.Table == r.Table && k.Chain == r.Chain && slices.Equal(k.Spec, r.Spec)
		}) && !im.delAll(r.IPT, r.Table, r.Chain, r.Spec) {
			gone = false
		}
	}
	return gone
}

func retryTUNDNSTCPStale() {
	applied := tunDNSTCPApplied.Load()
	for _, v6 := range []bool{false, true} {
		busy := map[string]bool{}
		tunDNSTCPStale[v6] = slices.DeleteFunc(tunDNSTCPStale[v6], func(st *tunDNSTCP) bool {
			if busy[st.backend] {
				return false
			}
			want := applied
			if want != nil && want.backend != st.backend {
				want = nil
			}
			present, known := st.leftover(v6)
			busy[st.backend] = !known
			return known && (!present || st.removeStale(want, v6))
		})
	}
}

func (st *tunDNSTCP) working() string {
	var names []string
	for _, v6 := range []bool{false, true} {
		if st.has(v6) && nftDNSTCPFails(v6).Load() == 0 {
			names = append(names, familyLabel(v6))
		}
	}
	return strings.Join(names, ", ")
}

func applyTUNDNSTCP(want, have *tunDNSTCP) error {
	tunDNSTCPApplied.Store(want)
	var errs []error
	for _, v6 := range []bool{false, true} {
		fails := nftDNSTCPFails(v6)
		fails.Store(0)
		if !want.has(v6) {
			continue
		}
		if err := want.build(v6); err != nil {
			fails.Store(1)
			errs = append(errs, fmt.Errorf("%s: %w", familyLabel(v6), err))
		}
	}
	for _, v6 := range []bool{false, true} {
		if have.has(v6) && !have.removeStale(want, v6) && !slices.ContainsFunc(tunDNSTCPStale[v6], have.same) {
			tunDNSTCPStale[v6] = append(tunDNSTCPStale[v6], have)
			log.Warnf("TUN: the DNS over TCP redirect b4 no longer wants (%s) could not be removed yet, b4 tries again", familyLabel(v6))
		}
	}
	if names := want.working(); names != "" {
		log.Infof("TUN: DNS over TCP redirected to b4 on port %d (%s)", want.port, names)
	}
	return errors.Join(errs...)
}

func syncTUNDNSTCP(cfg *config.Config, backend string) (bool, error) {
	have := tunDNSTCPApplied.Load()
	if have == nil && !tunDNSTCPWanted(cfg) {
		return false, nil
	}
	switch {
	case have != nil:
		backend = have.backend
	case backend == "":
		backend = detectFirewallBackend(cfg)
	}
	want := tunDNSTCPWant(cfg, backend)
	if have.same(want) {
		return false, nil
	}
	log.Infof("Applying DNS over TCP redirect settings in TUN mode")
	return true, applyTUNDNSTCP(want, have)
}

func reconcileTUNDNSTCP(cfg *config.Config, backend string) {
	if cfg.System.Tables.SkipSetup || tunFirewallClosed.Load() {
		return
	}
	retryTUNDNSTCPStale()
	if applied, err := syncTUNDNSTCP(cfg, backend); applied {
		if err != nil {
			log.Warnf("TUN: DNS over TCP redirect: %v, the tables monitor tries again", err)
		}
		return
	}
	have := tunDNSTCPApplied.Load()
	for _, v6 := range []bool{false, true} {
		fails := nftDNSTCPFails(v6)
		n := fails.Load()
		if !have.has(v6) || n == 0 {
			continue
		}
		if n >= nftDNSTCPFailStreak {
			have.dropLeftover(v6)
			continue
		}
		if err := have.build(v6); err != nil {
			if dscpTransient(err.Error(), err) || fails.Add(1) < nftDNSTCPFailStreak {
				log.Tracef("TUN: DNS over TCP redirect (%s): %v, the tables monitor tries again", familyLabel(v6), err)
			} else {
				log.Warnf("TUN: DNS over TCP redirect (%s): %v, DNS over TCP stays with the upstream resolver for this family until its settings change or b4 restarts", familyLabel(v6), err)
			}
			continue
		}
		fails.Store(0)
		log.Infof("TUN: DNS over TCP redirected to b4 on port %d (%s)", have.port, familyLabel(v6))
	}
}

func tunDNSTCPLost(cfg *config.Config) bool {
	if cfg.System.Tables.SkipSetup || tunFirewallClosed.Load() {
		return false
	}
	have := tunDNSTCPApplied.Load()
	lost := false
	for _, v6 := range []bool{false, true} {
		if have.lost(v6) {
			log.Tracef("Monitor: DNS over TCP redirect rules missing in TUN mode (%s)", familyLabel(v6))
			lost = true
		}
	}
	return lost
}

func restoreTUNDNSTCP() error {
	have := tunDNSTCPApplied.Load()
	var errs []error
	for _, v6 := range []bool{false, true} {
		if !have.lost(v6) {
			continue
		}
		if err := have.build(v6); err != nil {
			nftDNSTCPFails(v6).Store(1)
			errs = append(errs, fmt.Errorf("DNS over TCP redirect (%s): %w", familyLabel(v6), err))
		}
	}
	return errors.Join(errs...)
}

func clearTUNDNSTCP() {
	if have := tunDNSTCPApplied.Load(); have != nil {
		_ = applyTUNDNSTCP(nil, have)
	}
	retryTUNDNSTCPStale()
	for _, v6 := range []bool{false, true} {
		if len(tunDNSTCPStale[v6]) > 0 {
			log.Warnf("TUN: the DNS over TCP redirect (%s) could not be removed", familyLabel(v6))
		}
		tunDNSTCPStale[v6] = nil
	}
}
