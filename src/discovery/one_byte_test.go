package discovery

import (
	"bytes"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestARunFindsAndSavesTheOneByteFake(t *testing.T) {
	oneByte := []byte{0x16}
	env := newCacheRun(t, func(fake []byte) bool { return bytes.Equal(fake, oneByte) })

	ds := env.suite()
	RegisterSuite(ds.CheckSuite)
	ds.RunDiscovery()

	result := ds.DomainDiscoveryResults[cacheRunDomain]
	if result.BestPreset != "fake-one-byte" {
		t.Fatalf("only the one-byte fake loads the site, so it must win, got %q", result.BestPreset)
	}
	set := result.Results["fake-one-byte"].Set
	if set == nil || set.Faking.SNIType != config.FakePayloadCustom || set.Faking.CustomPayload != string(oneByte) || set.Fragmentation.Strategy != config.ConfigNone {
		t.Fatalf("the set made from the result must send the same byte and no split, got %+v", set)
	}
	for name, payloads := range env.fakes.payloads {
		for _, payload := range payloads {
			if (name == "fake-one-byte") != bytes.Equal(payload, oneByte) {
				t.Errorf("%s went out with a %d byte fake", name, len(payload))
			}
		}
	}

	again := env.run()
	if r := again.DomainDiscoveryResults[cacheRunDomain].Results["cached-1-fake_sni"]; r == nil || r.Status != CheckStatusComplete {
		t.Errorf("the next run must start with the remembered one-byte fake and pass, got %+v", r)
	}
}
