package nfq

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestASetSavedWithAClientHelloMutationSendsTheClientHelloAsTheClientWroteIt(t *testing.T) {
	hello := buildClientHello("www.example.org", 100, 0xAB)
	for _, mode := range []string{"duplicate", "grease", "padding", "reorder", "advanced", "full"} {
		path := filepath.Join(t.TempDir(), "b4.json")
		stored := fmt.Sprintf(`{"version":52,"sets":[{"id":"s","name":"S","enabled":true,
			"targets":{"sni_domains":["example.org"]},"fragmentation":{"strategy":"tcp"},
			"faking":{"sni":false,"sni_mutation":{"mode":%q,"grease_count":2,"padding_size":64,"fake_snis":["ya.ru"]}}}]}`, mode)
		if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg := config.NewConfig()
		if _, err := cfg.LoadWithMigration(path); err != nil {
			t.Fatalf("%s: load: %v", mode, err)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("%s: validate: %v", mode, err)
		}

		for _, ipv6 := range []bool{false, true} {
			got := make([]byte, len(hello))
			for _, p := range InjectedRealPieces(t, cfg.Sets[0], ipv6, hello) {
				if end := p.Offset + len(p.Data); end > len(got) {
					got = append(got, make([]byte, end-len(got))...)
				}
				copy(got[p.Offset:], p.Data)
			}
			if !bytes.Equal(got, hello) {
				t.Errorf("%s, IPv6 %v: the server gets a ClientHello of %d bytes that differs from the client's %d", mode, ipv6, len(got), len(hello))
			}
		}

		if err := cfg.SaveToFile(path); err != nil {
			t.Fatalf("%s: save: %v", mode, err)
		}
		saved, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(saved, []byte("sni_mutation")) {
			t.Errorf("%s: the saved configuration still carries the mutation", mode)
		}
	}
}
