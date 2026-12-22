package discovery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestPresetsSendQUICAndDNSFragmentsInTheOrderTheirReverseOrderGave(t *testing.T) {
	families := []StrategyFamily{
		FamilyTCPFrag, FamilyTLSRec, FamilyOOB, FamilyIPFrag, FamilyFakeSNI, FamilySACK, FamilySynFake,
		FamilyDesync, FamilyWindow, FamilyDelay, FamilyMutation, FamilyDisorder, FamilyOverlap,
		FamilyExtSplit, FamilyFirstByte, FamilyCombo, FamilyHybrid, FamilyIncoming, FamilyTCPMD5,
	}
	presets := GetPhase1Presets()
	best := map[StrategyFamily]ConfigPreset{}
	for _, family := range families {
		for _, p := range GetPhase2Presets(family) {
			presets = append(presets, p)
			if !p.Config.Fragmentation.ReverseOrder {
				best[family] = p
			}
		}
	}
	presets = append(presets, GetCombinationPresets([]StrategyFamily{FamilyTCPFrag, FamilyFakeSNI, FamilySACK}, best)...)

	tailFirst := 0
	for _, fragment := range []bool{true, false} {
		ds := seededSuite(t, false, "order.example")
		ds.discoveredDNS = config.DNSConfig{Enabled: true, TargetDNS: "192.0.2.53", FragmentQuery: fragment}
		for _, p := range presets {
			for _, set := range []*config.SetConfig{ds.buildTestConfig(p).Sets[0], ds.buildTestConfigMulti(p).Sets[0]} {
				reverse := set.Fragmentation.ReverseOrder
				if set.UDP.Mode == config.UDPModeFake && set.QUICFragmentsHeadFirst() != reverse {
					t.Errorf("%s: QUIC head first %v with reverse_order %v, want the order reverse_order gave before", p.Name, set.QUICFragmentsHeadFirst(), reverse)
				}
				if set.DNS.FragmentQuery && set.DNSFragmentsHeadFirst() != reverse {
					t.Errorf("%s: DNS head first %v with reverse_order %v, want the order reverse_order gave before", p.Name, set.DNSFragmentsHeadFirst(), reverse)
				}
				if set.UDP.Mode == config.UDPModeFake && !reverse {
					tailFirst++
				}
			}
		}
	}
	if tailFirst == 0 {
		t.Fatal("no preset fakes QUIC with reverse_order off, so nothing here could send its fragments tail first")
	}
}

func TestAPlainFixSetSavedSparseStillCountsAsAPlainFix(t *testing.T) {
	for _, c := range []struct {
		name   string
		family StrategyFamily
		dns    config.DNSConfig
	}{
		{presetDNSRedirect, FamilyDNSRedirect, config.DNSConfig{Enabled: true, TargetDNS: "192.0.2.53", FragmentQuery: true}},
		{presetDNSRedirect, FamilyDNSRedirect, config.DNSConfig{Enabled: true, TargetDNS: "192.0.2.53"}},
		{presetAltAddress, FamilyAltAddress, config.DNSConfig{Enabled: true, DoHURL: "https://1.1.1.1/dns-query"}},
		{presetECHStrip, FamilyECHStrip, config.DNSConfig{}},
	} {
		ds := seededSuite(t, false, "plain.example")
		ds.discoveredDNS = c.dns
		set := ds.plainFixSet(c.name, c.family)
		set.Id, set.Name, set.Enabled = "plain", "plain", true

		path := filepath.Join(t.TempDir(), "b4.json")
		saved := config.NewConfig()
		saved.Sets = []*config.SetConfig{set}
		if err := saved.SaveToFile(path); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "fragment_order") {
			t.Errorf("%s %+v: the file carries a fragment order its reverse_order already implies", c.name, c.dns)
		}
		var loaded config.Config
		if err := loaded.LoadFromFile(path); err != nil {
			t.Fatal(err)
		}
		got := loaded.Sets[0]
		if got.UDP.FragmentOrder != set.UDP.FragmentOrder || got.DNS.FragmentOrder != set.DNS.FragmentOrder {
			t.Errorf("%s %+v: orders %q/%q after the file, want %q/%q", c.name, c.dns, got.UDP.FragmentOrder, got.DNS.FragmentOrder, set.UDP.FragmentOrder, set.DNS.FragmentOrder)
		}
		if !isPlainFixStrategy(SetRunStrategy(got)) {
			t.Errorf("%s %+v: a plain-fix set read back from the file no longer counts as a plain fix, so Discovery would try it as a strategy", c.name, c.dns)
		}
	}
}
