package config

import "testing"

func escalationTargetConfig(mode string) (*Config, *SetConfig, *SetConfig) {
	from := NewSetConfig()
	from.Id, from.Name, from.Enabled = "from", "from", true
	from.Targets.SNIDomains = []string{"instagram.com"}
	from.Escalate.To = "backup"

	backup := NewSetConfig()
	backup.Id, backup.Name, backup.Enabled = "backup", "backup", true
	backup.Routing.Enabled, backup.Routing.Mode = true, mode
	backup.Routing.Upstream.Host, backup.Routing.Upstream.Port = "127.0.0.1", 20000
	backup.Routing.EgressInterface = "wg0"

	cfg := NewConfig()
	cfg.Sets = []*SetConfig{&from, &backup}
	return &cfg, &from, &backup
}

func TestARoutedBackupWithoutTargetsDivertsTheSitesEscalatedToIt(t *testing.T) {
	for _, mode := range []string{RoutingModeProxy, RoutingModeInterface} {
		cfg, _, backup := escalationTargetConfig(mode)
		if backup.RoutingDivertsPackets() {
			t.Fatalf("%s: before the config is validated nothing has marked the backup, so it diverts nothing", mode)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("%s: validate: %v", mode, err)
		}
		if !backup.EscalatedTo || !backup.RoutesEscalations() || !backup.RoutingDivertsPackets() {
			t.Fatalf("%s: a routed backup without targets must route the sites escalated to it (target=%t routes=%t diverts=%t)",
				mode, backup.EscalatedTo, backup.RoutesEscalations(), backup.RoutingDivertsPackets())
		}
	}
}

func TestOnlyALiveLinkMakesAnEscalationTarget(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(cfg *Config, from, backup *SetConfig)
	}{
		{"no set escalates to it", func(_ *Config, from, _ *SetConfig) { from.Escalate.To = "" }},
		{"the set that escalates is off", func(_ *Config, from, _ *SetConfig) { from.Enabled = false }},
		{"it escalates to itself", func(_ *Config, from, backup *SetConfig) { from.Escalate.To = ""; backup.Escalate.To = backup.Id }},
	} {
		cfg, from, backup := escalationTargetConfig(RoutingModeProxy)
		c.edit(cfg, from, backup)
		cfg.MarkEscalationTargets()
		if backup.EscalatedTo || backup.RoutingDivertsPackets() {
			t.Errorf("%s: the backup must not count as an escalation target", c.name)
		}
	}
}

func TestABackupKeepsItsOwnTargetsAndModesOutsideTheEscalationRule(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(backup *SetConfig)
	}{
		{"routing off", func(b *SetConfig) { b.Routing.Enabled = false }},
		{"block mode", func(b *SetConfig) { b.Routing.Mode = RoutingModeBlock }},
		{"WSSIZE reuse mode", func(b *SetConfig) { b.Routing.Mode = RoutingModeWSReuse }},
		{"an ASN not resolved yet", func(b *SetConfig) { b.Targets.ASNs = []string{"64496"} }},
		{"collected addresses", func(b *SetConfig) { b.Targets.UseCollectedIPs = true }},
		{"domain-only matching", func(b *SetConfig) { b.Targets.DomainOnly = true }},
		{"a TCP port filter that catches connections by port", func(b *SetConfig) { b.TCP.DPortFilter = "443" }},
		{"a UDP port filter that catches datagrams by port", func(b *SetConfig) { b.UDP.DPortFilter = "443" }},
	} {
		cfg, _, backup := escalationTargetConfig(RoutingModeProxy)
		c.edit(backup)
		cfg.MarkEscalationTargets()
		if !backup.EscalatedTo {
			t.Fatalf("%s: the link still makes the backup an escalation target", c.name)
		}
		if backup.RoutesEscalations() || backup.RoutingDivertsPackets() {
			t.Errorf("%s: only a proxy or interface backup that catches no connection of its own routes the sites escalated to it", c.name)
		}
	}
}
