package ai

import (
	"fmt"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

const ownReuseTopic = "tcp.wssize_reuse.own_collected"

func TestOwnReuseTopicNamesEveryConditionOfThePredicate(t *testing.T) {
	set := config.NewSetConfig()
	set.Enabled = true
	set.Targets.SNIDomains = []string{"googlevideo.com"}
	set.TCP.IPBlockDetect.Enabled = true
	set.TCP.IPBlockDetect.Action = "collect"
	set.TCP.WSSizeReuse.Enabled = true
	if !set.ReusesOwnCollected() {
		t.Fatal("precondition: a Collect set with domains and reuse reuses its own collected addresses")
	}
	for name, undo := range map[string]func(*config.SetConfig){
		"targets.domain_only":       func(s *config.SetConfig) { s.Targets.DomainOnly = true },
		"targets.use_collected_ips": func(s *config.SetConfig) { s.Targets.UseCollectedIPs = true },
		"action collect":            func(s *config.SetConfig) { s.TCP.IPBlockDetect.Action = "block" },
		"tcp.ip_block_detect on":    func(s *config.SetConfig) { s.TCP.IPBlockDetect.Enabled = false },
		"tcp.wssize_reuse.enabled":  func(s *config.SetConfig) { s.TCP.WSSizeReuse.Enabled = false },
		"targets.sni_domains":       func(s *config.SetConfig) { s.Targets.SNIDomains = nil },
	} {
		changed := set
		undo(&changed)
		if changed.ReusesOwnCollected() {
			t.Errorf("%s no longer decides the mode, but the topic names it as a condition", name)
		}
	}
	facts := TopicFacts(ownReuseTopic)
	for _, want := range []string{
		"targets.sni_domains or targets.geosite_categories, without targets.domain_only",
		"tcp.ip_block_detect on with action collect and tcp.wssize_reuse.enabled, and no targets.use_collected_ips",
		"An address it collects goes to its own reuse relay only",
		"A set with targets.use_collected_ips never gets the addresses this set collected",
		fmt.Sprintf("a queue.mark overlapping 0x%x, reuse does nothing: the set watches and collects nothing", config.SelfDialRelayMark),
	} {
		if !strings.Contains(facts, want) {
			t.Errorf("%s does not say %q: %s", ownReuseTopic, want, facts)
		}
	}
}

func TestReuseAndCollectTopicsPointAtTheOwnReuseMode(t *testing.T) {
	for _, key := range []string{"tcp.wssize_reuse.enabled", "tcp.ip_block_detect.action", "targets.use_collected_ips"} {
		if !strings.Contains(TopicFacts(key), ownReuseTopic) {
			t.Errorf("%s does not point at %s, so a set with domains, Collect and reuse reads as refused or as feeding every consumer", key, ownReuseTopic)
		}
	}
	if strings.Contains(TopicFacts("tcp.wssize_reuse.enabled"), "Domain/TLS filters, routing, duplication and escalation are refused.") {
		t.Error("tcp.wssize_reuse.enabled still refuses domains in every set, but a Collect set with domains reuses its own collected addresses")
	}
}

func TestIPBlockDetectTopicsStateTheDefaultsFromTheConfig(t *testing.T) {
	ibd := config.NewSetConfig().TCP.IPBlockDetect
	for key, want := range map[string]string{
		"system.ip_health.retest_interval_sec": fmt.Sprintf("Default %d; 0 or a negative value means %d.", config.DefaultIPHealthRetestSec, config.DefaultIPHealthRetestSec),
		"tcp.ip_block_detect.syn_threshold":    fmt.Sprintf("Default %d; 0 or a negative value means %d.", config.DefaultIPBlockSynThreshold, config.DefaultIPBlockSynThreshold),
		"tcp.ip_block_detect.heal_ttl_sec":     fmt.Sprintf("Default %d; 0 or a negative value means %d.", config.DefaultIPBlockHealTTLSec, config.DefaultIPBlockHealTTLSec),
		"tcp.ip_block_detect.syn_detect":       fmt.Sprintf("Boolean, default %v in a new set.", ibd.SynDetect),
		"tcp.ip_block_detect.heal_dns":         fmt.Sprintf("Boolean, default %v.", ibd.HealDNS),
	} {
		if !strings.Contains(TopicFacts(key), want) {
			t.Errorf("%s does not say %q: %s", key, want, TopicFacts(key))
		}
	}
	if ibd.SynThreshold != config.DefaultIPBlockSynThreshold || ibd.HealTTLSec != config.DefaultIPBlockHealTTLSec {
		t.Errorf("a new set's syn_threshold %d and heal_ttl_sec %d are not the constants the topics state", ibd.SynThreshold, ibd.HealTTLSec)
	}
}
