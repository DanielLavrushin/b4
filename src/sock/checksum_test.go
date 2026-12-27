package sock

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

func plainChecksum(parts ...[]byte) uint16 {
	sum := 0
	for _, part := range parts {
		for i, b := range part {
			if i%2 == 0 {
				sum += int(b) << 8
			} else {
				sum += int(b)
			}
		}
	}
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	return ^uint16(sum)
}

func randomBytes(r *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func randomPacket(r *rand.Rand, v6, udp bool) (pkt []byte, l3 int) {
	segment := randomBytes(r, 22+r.IntN(1500))
	if udp {
		binary.BigEndian.PutUint16(segment[4:6], uint16(len(segment)))
	}
	if v6 {
		pkt = append(randomBytes(r, 40), segment...)
		pkt[0] = 0x60
		binary.BigEndian.PutUint16(pkt[4:6], uint16(len(segment)))
		return pkt, 40
	}
	l3 = 20 + 4*r.IntN(11)
	pkt = append(randomBytes(r, l3), segment...)
	pkt[0] = 0x40 | byte(l3/4)
	binary.BigEndian.PutUint16(pkt[2:4], uint16(len(pkt)))
	return pkt, l3
}

func TestEveryTransportChecksumIsThePlainSumOverItsPseudoHeader(t *testing.T) {
	fixUDP := func(pkt []byte) { FixUDPChecksum(pkt, int(pkt[0]&0x0f)*4) }
	for _, c := range []struct {
		name    string
		v6, udp bool
		fix     func([]byte)
	}{
		{"TCP over IPv4", false, false, FixTCPChecksum},
		{"UDP over IPv4", false, true, fixUDP},
		{"fake UDP over IPv4", false, true, udpChecksumIPv4},
		{"TCP over IPv6", true, false, FixTCPChecksumV6},
		{"UDP over IPv6", true, true, FixUDPChecksumV6},
		{"fake UDP over IPv6", true, true, udpChecksumIPv6},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := rand.New(rand.NewPCG(1, 2))
			for range 3000 {
				pkt, l3 := randomPacket(r, c.v6, c.udp)
				segment := pkt[l3:]
				addresses, protocol, field, zero := pkt[12:20], byte(6), segment[16:18], uint16(0)
				if c.v6 {
					addresses = pkt[8:40]
				}
				if c.udp {
					protocol, field, zero = 17, segment[6:8], 0xffff
				}
				pseudo := []byte{0, protocol, byte(len(segment) >> 8), byte(len(segment))}

				binary.BigEndian.PutUint16(field, 0)
				binary.BigEndian.PutUint16(segment[20:22], 0)
				want := plainChecksum(addresses, pseudo, segment)
				binary.BigEndian.PutUint16(field, 0xbeef)
				c.fix(pkt)
				if got := binary.BigEndian.Uint16(field); got != want && want != 0 {
					t.Fatalf("a %d-byte segment got the checksum %#04x, want %#04x", len(segment), got, want)
				}

				binary.BigEndian.PutUint16(segment[20:22], want)
				c.fix(pkt)
				if got := binary.BigEndian.Uint16(field); got != zero {
					t.Fatalf("a segment whose sum comes out as zero got %#04x, want %#04x", got, zero)
				}
			}
		})
	}
}

func TestTheIPv4HeaderAndICMPChecksumsArePlainSums(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 3000 {
		header := randomBytes(r, 20+4*r.IntN(11))
		header[0] = 0x40 | byte(len(header)/4)
		FixIPv4Checksum(header)
		if sum := plainChecksum(header); sum != 0 {
			t.Fatalf("a %d-byte IPv4 header does not sum to zero: %#04x", len(header), sum)
		}

		quoted, _ := randomPacket(r, false, false)
		quoted = quoted[:20+r.IntN(len(quoted)-20)]
		quoted[0] = 0x45
		reject := BuildICMPv4Reject(quoted, randomBytes(r, 4), 443, randomBytes(r, 4))
		if sum := plainChecksum(reject[20:]); sum != 0 {
			t.Fatalf("an ICMPv4 reject of a %d-byte packet does not sum to zero: %#04x", len(quoted), sum)
		}

		quoted, _ = randomPacket(r, true, false)
		reject = BuildICMPv6Reject(quoted, randomBytes(r, 16), randomBytes(r, 16))
		icmp := reject[40:]
		if sum := plainChecksum(reject[8:40], []byte{0, 58, byte(len(icmp) >> 8), byte(len(icmp))}, icmp); sum != 0 {
			t.Fatalf("an ICMPv6 reject of a %d-byte packet does not sum to zero: %#04x", len(quoted), sum)
		}
	}
}

func TestTheUDPChecksumNeverReadsAddressesBehindTheEndOfThePacket(t *testing.T) {
	for _, c := range []struct{ length, capacity, ihl int }{{16, 64, 8}, {8, 32, 0}, {19, 20, 8}} {
		pkt := make([]byte, c.length, c.capacity)
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("a %d-byte packet in a %d-byte buffer got a checksum", c.length, c.capacity)
				}
			}()
			FixUDPChecksum(pkt, c.ihl)
		}()
		if !bytes.Equal(pkt[:c.capacity], make([]byte, c.capacity)) {
			t.Errorf("a %d-byte packet in a %d-byte buffer was changed: %x", c.length, c.capacity, pkt[:c.capacity])
		}
	}
}
