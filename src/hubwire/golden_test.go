package hubwire

import (
	"encoding/json"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestFingerprintsAndRecordIDsKeepTheirPublishedValues(t *testing.T) {
	projection := map[string]interface{}{
		"name":          "not part of the fingerprint",
		"tcp":           map[string]interface{}{"conn_bytes_limit": 19, "dport_filter": "443,80"},
		"fragmentation": map[string]interface{}{"strategy": "tls", "sni_position": 1},
		"faking":        map[string]interface{}{"sni": true, "ttl": 7, "tls_mod": []interface{}{"rnd", "dupsid"}},
		"dns":           map[string]interface{}{"pins": map[string]interface{}{"example.com": "192.0.2.1"}},
	}
	members := []GroupFingerprintMember{
		{FP: "ABCDEF", Escalate: &GroupEscalation{To: 1, RstThreshold: 3, TtlSec: 60}},
		{FP: "012345"},
	}
	record := &Record{
		V:     WireVersion,
		Kind:  RecordVote,
		Key:   "rRHQJTsJaBzitKgCwhD2Q2dtRDAbCO3xEzHewM8zS1o",
		TS:    1767225600,
		Nonce: "000102030405060708090a0b0c0d0e0f",
		Body:  json.RawMessage(`{"set_id":"s1","version":2,"fp":"abc","kind":"works"}`),
		Sig:   "c2ln",
	}
	payload, err := validatePayload(config.FakeSNI1, ProtocolTLS)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		got  string
		want string
	}{
		{"set", Fingerprint(projection), "63fd22fe3664469a61ef6bcca55031d2c4073c3e137ef0cf645da064257c758a"},
		{"empty set", Fingerprint(nil), "44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a"},
		{"group", GroupFingerprint(members), "c04b1581f0d2689066afd173040230daa99b149337f95e8be65390d7313ec7c1"},
		{"record", record.ID(), "74f0dce7daa2a5c623755c60e5d9ef2efbd52ac5cd4ec9d7b53f8a8c9bc01079"},
		{"payload", payload.SHA256, "f254d15db39f41ba817b6fb682714e65c76a8babe450d44bbce2bd46f1c5f68f"},
		{"blob", BlobHash([]byte("abc")), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s hash = %s, want %s", tc.name, tc.got, tc.want)
		}
	}
}
