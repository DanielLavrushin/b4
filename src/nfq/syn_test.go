package nfq

import (
	"fmt"
	"slices"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/sock"
)

func TestDropSACKReachesTheSynOfASetThatSendsFakeSyns(t *testing.T) {
	opts := []byte{0x02, 0x04, 0x05, 0xb4, 0x04, 0x02, 0x00, 0x00}
	for _, md5 := range []bool{false, true} {
		for _, ver := range []byte{IPv4, IPv6} {
			t.Run(fmt.Sprintf("md5=%v/v%d", md5, ver), func(t *testing.T) {
				set := config.NewSetConfig()
				set.Id, set.Name, set.Enabled = "sack", "sack", true
				set.Targets.IPs = []string{"1.2.3.4", "2001:db8::2"}
				set.Targets.IpsToMatch = set.Targets.IPs
				set.TCP.DropSACK = true
				set.TCP.SynFake, set.TCP.SynFakeLen = !md5, 16
				set.Faking.TCPMD5 = md5
				w := newDualStackInjectingWorker(t, &set)
				sent := captureInjected(t, w)

				if v := w.ProcessPacket(synWithOptions(ver, opts, nil, 1000)); v != engine.VerdictDrop {
					t.Fatalf("a SYN of a set that sends a fake SYN must be taken over, got %v", v)
				}
				got := sent()
				if len(got) != 2 {
					t.Fatalf("want the fake SYN and the SYN, got %d packets", len(got))
				}
				for i, pkt := range got {
					kinds := tcpOptionKinds(pkt)
					if slices.Contains(kinds, 4) {
						t.Errorf("packet %d keeps SACK-permitted with Drop SACK on: options %v", i, kinds)
					}
					if !slices.Contains(kinds, 2) {
						t.Errorf("packet %d lost its MSS: options %v", i, kinds)
					}
				}

				syn, l3 := got[1], 20
				if ver == IPv6 {
					l3 = IPv6HeaderLen
				}
				if hdr := int(syn[l3+12]>>4) * 4; len(syn) != l3+hdr || hdr != 24 {
					t.Errorf("the SYN without SACK-permitted: %d bytes with a %d-byte TCP header, want %d and 24", len(syn), hdr, l3+24)
				}
				var valid bool
				if ver == IPv4 {
					valid = sock.TCPChecksumValid(syn) && ipv4HeaderChecksumValid(syn[:l3])
				} else {
					valid = sock.TCPChecksumValidV6(syn)
				}
				if !valid {
					t.Error("the SYN must carry valid checksums")
				}
				if fake := got[0]; !md5 && int(fake[l3+12]>>4)*4 != 24 {
					t.Errorf("the fake SYN must carry the SYN's header, got a %d-byte TCP header", int(fake[l3+12]>>4)*4)
				}
			})
		}
	}
}
