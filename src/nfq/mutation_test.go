package nfq

import (
	"encoding/binary"
	"fmt"
	"slices"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestAMutatedClientHelloDeclaresTheExtensionsItCarries(t *testing.T) {
	const grease = 0x0a0a
	for _, tc := range []struct {
		mode string
		want []uint16
	}{
		{"reorder", []uint16{0, 21, 43}},
		{"duplicate", []uint16{0, 0, 0, 21, 43}},
		{"grease", []uint16{0, 21, 43, grease, grease}},
		{"padding", []uint16{0, 21, 21, 43}},
		{"advanced", []uint16{0, 5, 21, 43, 45, 51}},
		{"full", []uint16{0, 1, 5, 5, 10, 10, 13, 16, 21, 21, 35, 43, 43, 45, 51, grease, grease}},
	} {
		for _, ver := range []byte{IPv4, IPv6} {
			t.Run(fmt.Sprintf("%s/v%d", tc.mode, ver), func(t *testing.T) {
				set := config.NewSetConfig()
				set.Faking.SNIMutation = config.SNIMutationConfig{
					Mode: tc.mode, GreaseCount: 2, PaddingSize: 64, FakeExtCount: 3, FakeSNIs: []string{"ya.ru", "vk.com"},
				}
				cfg := config.NewConfig()
				w := newTestWorker(t, &cfg)
				l3 := checksumHoleL3(ver)
				original := checksumHoleTCPPacket(ver, 65535, buildClientHello("www.example.org", 100, 0xAB))
				mutate := w.MutateClientHello
				if ver == IPv6 {
					mutate = w.MutateClientHelloV6
				}

				out := mutate(&set, original, checksumHoleDst(original))

				if got := describeWirePacket(original, out); got != fmt.Sprintf("18 seq+0 ack +0 ttl 64 data %d good", len(out)-l3-20) {
					t.Fatalf("the mutated packet is %q", got)
				}
				hello := out[l3+20:]
				if record := int(binary.BigEndian.Uint16(hello[3:5])); record != len(hello)-5 {
					t.Fatalf("the record declares %d bytes and carries %d", record, len(hello)-5)
				}
				extensions := hello[w.findExtensionsOffset(hello):]
				if declared := int(binary.BigEndian.Uint16(extensions)); declared != len(extensions)-2 {
					t.Fatalf("the hello declares %d bytes of extensions and carries %d", declared, len(extensions)-2)
				}
				var kinds []uint16
				for _, ext := range w.parseExtensions(extensions) {
					kind := binary.BigEndian.Uint16(ext)
					if slices.Contains(greaseValues, kind) {
						kind = grease
					}
					kinds = append(kinds, kind)
				}
				slices.Sort(kinds)
				if !slices.Equal(kinds, tc.want) {
					t.Fatalf("the hello carries extensions %v, want %v", kinds, tc.want)
				}
			})
		}
	}
}
