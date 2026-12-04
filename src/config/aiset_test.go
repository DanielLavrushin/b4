package config

import "testing"

func TestAIUpstreamSetIsOnlyAnEnabledProxySet(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*Config)
		usable bool
	}{
		{"an enabled proxy set", func(*Config) {}, true},
		{"no set chosen", func(c *Config) { c.System.AI.UpstreamSet = "" }, false},
		{"the assistant is off", func(c *Config) { c.System.AI.Enabled = false }, false},
		{"the chosen set no longer exists", func(c *Config) { c.System.AI.UpstreamSet = "gone" }, false},
		{"the chosen set is disabled", func(c *Config) { c.Sets[0].Enabled = false }, false},
		{"routing off", func(c *Config) { c.Sets[0].Routing.Enabled = false }, false},
		{"no upstream port", func(c *Config) { c.Sets[0].Routing.Upstream.Port = 0 }, false},
		{"an interface set", func(c *Config) {
			c.Sets[0].Routing.Mode, c.Sets[0].Routing.EgressInterface = RoutingModeInterface, "wg0"
		}, false},
		{"a block set", func(c *Config) { c.Sets[0].Routing.Mode = RoutingModeBlock }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := NewConfig()
			set := NewSetConfig()
			set.Id, set.Name, set.Enabled = "ai", "AI", true
			set.Routing.Enabled, set.Routing.Mode, set.Routing.Upstream.Port = true, RoutingModeProxy, 7890
			cfg.Sets = []*SetConfig{&set}
			cfg.System.AI.Enabled, cfg.System.AI.UpstreamSet = true, "ai"
			c.change(&cfg)
			if got := cfg.AIUpstreamSet() != nil; got != c.usable {
				t.Fatalf("usable %v, want %v", got, c.usable)
			}
			if got := cfg.IsAIUpstreamSet(&set); got != c.usable {
				t.Fatalf("IsAIUpstreamSet %v, want %v", got, c.usable)
			}
		})
	}
	var none *Config
	if none.AIUpstreamSet() != nil {
		t.Fatal("a nil config has no AI set")
	}
}
