package hubwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestASharedSetWithAClientHelloMutationOpensWithoutItAndWithoutAWarning(t *testing.T) {
	projection := map[string]interface{}{
		"targets":       map[string]interface{}{"sni_domains": []interface{}{"example.com"}},
		"fragmentation": map[string]interface{}{"strategy": "tcp"},
		"faking": map[string]interface{}{
			"ttl":          float64(5),
			"sni_mutation": map[string]interface{}{"mode": "full", "grease_count": float64(5), "fake_snis": []interface{}{"ya.ru"}},
		},
	}
	shared := Fingerprint(projection)
	imp, err := Open(&Envelope{Format: Format, Title: "shared", Set: projection, Fingerprint: shared}, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.Warnings) > 0 {
		t.Errorf("the set opens with warnings %+v", imp.Warnings)
	}
	if imp.Set.Faking.TTL != 5 || imp.Set.Fragmentation.Strategy != "tcp" {
		t.Errorf("the rest of the strategy was lost: ttl %d, strategy %q", imp.Set.Faking.TTL, imp.Set.Fragmentation.Strategy)
	}
	if data, err := json.Marshal(imp.Set); err != nil || strings.Contains(string(data), "sni_mutation") {
		t.Errorf("the opened set still carries the mutation (%v): %s", err, data)
	}
	if live, err := LiveFingerprint(&imp.Set, nil); err != nil || live != imp.Set.Hub.Hash || live == shared {
		t.Errorf("a freshly opened set must read as unmodified: live %s, stamped %s, shared %s (%v)", live, imp.Set.Hub.Hash, shared, err)
	}
	projection["faking"].(map[string]interface{})["sni_mutation"] = map[string]interface{}{"mode": "full"}
	if accepted := FingerprintWithoutRetired(projection); accepted != imp.Set.Hub.Hash {
		t.Errorf("the hub expects %s from a vote on the published set, the router sends %s", accepted, imp.Set.Hub.Hash)
	}
	if Fingerprint(projection) == imp.Set.Hub.Hash {
		t.Error("the hub's check changed the projection it was given")
	}

	projection["faking"].(map[string]interface{})["ttl"] = float64(6)
	imp, err = Open(&Envelope{Format: Format, Title: "edited", Set: projection, Fingerprint: shared}, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := warningCodes(imp.Warnings)["fingerprint_mismatch"]; !ok {
		t.Errorf("a set edited after it was shared opens without the fingerprint warning: %+v", imp.Warnings)
	}
}
