package quic

import (
	"bytes"
	"testing"
)

func sealedWithTypeBits(t *testing.T, typeBits byte, version uint32, pnLen int, dcid, plain []byte) (pkt []byte, payloadOff int) {
	t.Helper()
	hp, aead, iv, err := deriveInitial(dcid, version)
	if err != nil {
		t.Fatal(err)
	}
	pkt = testLongHeader(0xC0|typeBits|byte(pnLen-1), version, dcid, nil)
	pkt = writeVar(pkt, 0)
	pkt = writeVar(pkt, uint64(pnLen+len(plain)+aead.Overhead()))
	pnOff := len(pkt)
	payloadOff = pnOff + pnLen
	pkt = append(pkt, make([]byte, pnLen)...)
	pkt = aead.Seal(pkt, iv, plain, pkt)

	var mask [16]byte
	hp.Encrypt(mask[:], pkt[pnOff+4:pnOff+20])
	pkt[0] ^= mask[0] & 0x0f
	for i := range pnLen {
		pkt[pnOff+i] ^= mask[1+i]
	}
	return pkt, payloadOff
}

func TestLocateSNIOffsetFindsANameOnlyInAnInitial(t *testing.T) {
	dcid := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	host := []byte("example.com")
	plain := testCryptoPayload(fuzzClientHello(string(host)))
	for _, c := range []struct {
		name     string
		version  uint32
		typeBits byte
		initial  bool
	}{
		{"v1 Initial", versionV1, 0x00, true},
		{"v1 0-RTT", versionV1, 0x10, false},
		{"v1 Handshake", versionV1, 0x20, false},
		{"v1 Retry", versionV1, 0x30, false},
		{"v2 Retry", versionV2, 0x00, false},
		{"v2 Initial", versionV2, 0x10, true},
		{"v2 0-RTT", versionV2, 0x20, false},
		{"v2 Handshake", versionV2, 0x30, false},
	} {
		for pnLen := 1; pnLen <= 4; pnLen++ {
			pkt, payloadOff := sealedWithTypeBits(t, c.typeBits, c.version, pnLen, dcid, plain)
			if got, ok := DecryptInitial(dcid, pkt); !ok || !bytes.Equal(got, plain) {
				t.Fatalf("%s: the fixture must open with the Initial keys, or only the type check is left to refuse it", c.name)
			}
			wantOff, wantLen := -1, 0
			if c.initial {
				wantOff, wantLen = payloadOff+bytes.Index(plain, host), len(host)
			}
			if off, length := LocateSNIOffset(pkt); off != wantOff || length != wantLen {
				t.Errorf("%s with a %d-byte packet number: name at %d+%d, want %d+%d", c.name, pnLen, off, length, wantOff, wantLen)
			}
		}
	}
}
