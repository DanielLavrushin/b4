package discovery

import (
	"slices"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestAProbedAddressThatIsAlreadyExpectedEntersTheTestSetOnce(t *testing.T) {
	ds := altSuite(t, "a.example", &DNSDiscoveryResult{
		ExpectedIPs:  []string{"1.1.1.1"},
		ProbeResults: []DNSProbeResult{{ResolvedIP: "1.1.1.1"}, {ResolvedIP: "2.2.2.2"}},
	})
	ds.Domain = ds.Domains[0].Domain

	targets := ds.buildTestConfig(ConfigPreset{Name: "tested", Config: config.NewSetConfig()}).Sets[0].Targets

	if want := []string{"1.1.1.1/32", "2.2.2.2/32"}; !slices.Equal(targets.IPs, want) {
		t.Errorf("the test set targets %v, want %v", targets.IPs, want)
	}
}
