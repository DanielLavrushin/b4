package nfq

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/stun"
)

func udpFakesFor(t *testing.T, ver byte, payload []byte, file string, fakeLen int) [][]byte {
	t.Helper()
	set := udpFakeModeSet("udp-fake-payload", fakeLen)
	set.UDP.FakePayloadFile = file
	set.UDP.FakeSeqLength = 3
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&set}
	cfg.LoadCapturePayloads()
	w := newDualStackInjectingWorker(t, &set)
	sent := captureInjected(t, w)
	raw, dst, l3 := makeV4UDPPacket(payload, quicClient, quicServer, 51000, 443), quicServer, IPv4HeaderMinLen
	if ver == IPv6 {
		raw, l3 = makeV6UDPPacketWithExt(payload, 51000, 443, 0, nil), IPv6HeaderLen
		dst = raw[24:40]
	}
	injectUDPFake(w, &set, ver, raw, dst)
	pkts := sent()
	if len(pkts) < 3 {
		t.Fatalf("%d packets sent, want three fakes and the real packet", len(pkts))
	}
	var fakes [][]byte
	for _, p := range pkts[:3] {
		fakes = append(fakes, p[l3+UDPHeaderLen:])
	}
	return fakes
}

func TestTheDefaultFakeAheadOfQUICIsASTUNRequest(t *testing.T) {
	initial := buildQUICInitialWithSNI(t, []byte{1, 2, 3, 4, 5, 6, 7, 8}, "example.com")
	for _, ver := range []byte{IPv4, IPv6} {
		for _, fakeLen := range []int{16, 20, 22, 50, 64, 1200, config.MaxUDPFakeLen} {
			t.Run(fmt.Sprintf("v%d/%d", ver, fakeLen), func(t *testing.T) {
				for i, fake := range udpFakesFor(t, ver, initial, "", fakeLen) {
					if !stun.IsSTUNMessage(fake) {
						t.Fatalf("fake %d of %d bytes starts with % x: DPI that cuts a flow it cannot name takes it for unknown traffic", i, len(fake), fake[:8])
					}
				}
			})
		}
	}
}

func TestAPayloadFileThatDidNotLoadFallsBackToTheDefaultFake(t *testing.T) {
	initial := buildQUICInitialWithSNI(t, []byte{1, 2, 3, 4, 5, 6, 7, 8}, "example.com")
	for _, ver := range []byte{IPv4, IPv6} {
		for i, fake := range udpFakesFor(t, ver, initial, "missing.bin", 64) {
			if !stun.IsSTUNMessage(fake) {
				t.Fatalf("v%d: fake %d starts with % x, want the STUN request the default sends", ver, i, fake[:8])
			}
		}
	}
}

func TestTheDefaultFakeAheadOfOtherUDPIsZeros(t *testing.T) {
	for _, ver := range []byte{IPv4, IPv6} {
		for i, fake := range udpFakesFor(t, ver, []byte("not a quic initial, any udp payload"), "", 64) {
			if !bytes.Equal(fake, make([]byte, 64)) {
				t.Fatalf("v%d: fake %d is % x, want 64 zeros", ver, i, fake)
			}
		}
	}
}

func TestAChosenFakePayloadAheadOfQUICIsKept(t *testing.T) {
	initial := buildQUICInitialWithSNI(t, []byte{1, 2, 3, 4, 5, 6, 7, 8}, "example.com")
	for _, ver := range []byte{IPv4, IPv6} {
		for i, fake := range udpFakesFor(t, ver, initial, config.FakePayloadPreset1, 1200) {
			if !bytes.Equal(fake, config.FakeQUIC1) {
				t.Fatalf("v%d: fake %d is not the preset the set names", ver, i)
			}
		}
	}
}

func TestACoalescedHelloFollowsSTUNDecoys(t *testing.T) {
	initial := buildQUICInitialWithSNI(t, []byte{1, 2, 3, 4, 5, 6, 7, 8}, "www.blocked.example")
	destinationOptions := []byte{17, 0, 1, 4, 0, 0, 0, 0}
	for _, c := range []struct {
		name      string
		raw       []byte
		l3, ttlAt int
	}{
		{"v4", makeV4UDPPacket(initial, quicClient, quicServer, 51000, 443), IPv4HeaderMinLen, 8},
		{"v6", makeV6UDPPacketWithExt(initial, 51000, 443, 0, nil), IPv6HeaderLen, 7},
		{"v6 with an extension header", makeV6UDPPacketWithExt(initial, 51000, 443, 60, destinationOptions), IPv6HeaderLen, 7},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, l3, ttlAt := c.raw, c.l3, c.ttlAt
			ports := raw[len(raw)-len(initial)-UDPHeaderLen:][:4]
			set := newDomainOnlyQUICSet(config.UDPModeCoalesce)
			set.Faking.TTL = 6
			set.UDP.FakePayloadFile = config.FakePayloadPreset1
			set.UDP.FakeSeqLength = 0
			cfg := newUDPGateConfig(t, &set)
			cfg.Queue.IPv6Enabled = true
			w := newTestWorker(t, &cfg)
			sent := captureInjected(t, w)
			if v := w.ProcessPacket(raw); v != engine.VerdictDrop {
				t.Fatalf("the ClientHello datagram must be coalesced, got %v", v)
			}
			pkts := sent()
			if len(pkts) != coalesceDecoys+1 {
				t.Fatalf("%d packets sent, want %d decoys and the coalesced datagram", len(pkts), coalesceDecoys)
			}
			for i, p := range pkts[:coalesceDecoys] {
				if !stun.IsSTUNMessage(p[l3+UDPHeaderLen:]) {
					t.Errorf("decoy %d is no STUN message: DPI that cannot read the padding packet cuts a flow it cannot name", i)
				}
				if p[ttlAt] != 6 || !bytes.Equal(p[l3:l3+4], ports) {
					t.Errorf("decoy %d has TTL %d and ports % x, want the set's fake TTL and the ports of the connection", i, p[ttlAt], p[l3:l3+4])
				}
			}
			if last := pkts[coalesceDecoys][l3+UDPHeaderLen:]; !bytes.HasSuffix(last, initial) || len(last) <= len(initial) {
				t.Errorf("the last packet carries %d bytes, want the ClientHello behind the padding packet", len(last))
			}
		})
	}
}
