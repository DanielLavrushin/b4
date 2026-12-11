package quic

import "testing"

func fuzzClientHello(host string) []byte {
	sni := append([]byte{0x00, byte(len(host) >> 8), byte(len(host))}, host...)
	list := append([]byte{byte(len(sni) >> 8), byte(len(sni))}, sni...)
	ext := append([]byte{0x00, 0x00, byte(len(list) >> 8), byte(len(list))}, list...)
	body := append([]byte{0x03, 0x03}, make([]byte, 32)...)
	body = append(body, 0x00, 0x00, 0x02, 0x13, 0x01, 0x01, 0x00, byte(len(ext)>>8), byte(len(ext)))
	body = append(body, ext...)
	return append([]byte{0x01, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}, body...)
}

func FuzzInitialPacket(f *testing.F) {
	dcid := []byte{0x83, 0x94, 0xc8, 0xf0, 0x3e, 0x51, 0x57, 0x08}
	f.Add(testLongHeader(0xc3, 1, dcid, nil))
	f.Add(testCoalescedHandshake(dcid))
	f.Add(malformedInitialWithToken([]byte{0x40, 0x10}, 64))
	f.Add(append(testLongHeader(0xc3, 1, dcid, []byte{1, 2}), testCryptoPayload(fuzzClientHello("example.com"))...))
	f.Fuzz(func(t *testing.T, b []byte) {
		IsInitial(b)
		LooksLikeQUIC(b)
		LooksLikeShortHeader(b)
		LooksLikeVersionedLongHeader(b)
		ParseInitialCIDs(b)
		ExtractCrypto(b)
		if off, n := LocateSNIOffset(b); off >= 0 && off+n > len(b) {
			t.Fatalf("name at %d+%d lies outside a %d-byte packet", off, n, len(b))
		}
		if id := ParseDCID(b); id != nil {
			DecryptInitial(id, b)
		}
	})
}

func FuzzInitialPlaintext(f *testing.F) {
	f.Add(testCryptoPayload(fuzzClientHello("example.com")))
	f.Add(oneByteCryptoFrames(1, 64))
	f.Fuzz(func(t *testing.T, plain []byte) {
		parseCryptoFrames(plain)
		if off, n := locateSNIInCrypto(plain); off >= 0 && off+n > len(plain) {
			t.Fatalf("name at %d+%d lies outside a %d-byte payload", off, n, len(plain))
		}
		dcid := []byte("fuzz-dcid")
		AssembleCrypto(dcid, plain)
		ClearDCID(dcid)
	})
}
