package quic

import "testing"

func malformedInitialWithToken(tokenVarint []byte, tail int) []byte {
	pkt := []byte{0xC3, 0x00, 0x00, 0x00, 0x01, 8, 1, 2, 3, 4, 5, 6, 7, 8, 0}
	pkt = append(pkt, tokenVarint...)
	return append(pkt, make([]byte, tail)...)
}

func TestLocateSNIOffsetRejectsATokenLongerThanThePacket(t *testing.T) {
	for _, c := range []struct {
		name  string
		token []byte
	}{
		{"two byte varint", []byte{0x7f, 0xff}},
		{"four byte varint", []byte{0x80, 0x00, 0x40, 0x00}},
		{"four byte varint at its maximum", []byte{0xbf, 0xff, 0xff, 0xff}},
		{"eight byte varint", []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}},
	} {
		t.Run(c.name, func(t *testing.T) {
			pkt := malformedInitialWithToken(c.token, 64)
			if !IsInitial(pkt) {
				t.Fatal("the fixture must be an Initial, or it never reaches the parser")
			}
			off, length := LocateSNIOffset(pkt)
			if off != -1 || length != 0 {
				t.Fatalf("got offset %d length %d for a token that cannot fit in %d bytes", off, length, len(pkt))
			}
		})
	}
}

func TestLocateSNIOffsetSurvivesEveryTruncationOfAnInitial(t *testing.T) {
	full := malformedInitialWithToken([]byte{0x80, 0x00, 0x40, 0x00}, 1200)
	for i := 0; i <= len(full); i++ {
		off, length := LocateSNIOffset(full[:i])
		if off > 0 && off+length > i {
			t.Fatalf("truncated to %d bytes: offset %d length %d points past the packet", i, off, length)
		}
	}
}

func TestDecryptInitialRejectsATokenLongerThanThePacket(t *testing.T) {
	dcid := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	for _, token := range [][]byte{
		{0x7f, 0xff},
		{0x80, 0x00, 0x40, 0x00},
		{0xbf, 0xff, 0xff, 0xff},
		{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
	} {
		pkt := malformedInitialWithToken(token, 64)
		if _, ok := DecryptInitial(dcid, pkt); ok {
			t.Fatalf("a token of %x in a %d byte packet decrypted", token, len(pkt))
		}
	}
}

func TestInitialPacketNumberParsersSurviveEveryTruncation(t *testing.T) {
	dcid := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	full := malformedInitialWithToken([]byte{0x80, 0x00, 0x40, 0x00}, 1200)
	for i := 0; i <= len(full); i++ {
		DecryptInitial(dcid, full[:i])
		IsInitial(full[:i])
		LooksLikeQUIC(full[:i])
		LooksLikeShortHeader(full[:i])
		ParseDCID(full[:i])
		ParseInitialCIDs(full[:i])
		CoalesceInitial(full[:i], 0)
	}
}

func TestACryptoLengthPastTheIntRangeIsRejected(t *testing.T) {
	dcid := []byte{0x83, 0x94, 0xc8, 0xf0, 0x3e, 0x51, 0x57, 0x08}
	for _, c := range []struct {
		name   string
		length []byte
	}{
		{"2^31", []byte{0xc0, 0x00, 0x00, 0x00, 0x80, 0x00, 0x00, 0x00}},
		{"2^32-1", []byte{0xc0, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff}},
		{"2^62-1", []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}},
	} {
		t.Run(c.name, func(t *testing.T) {
			plain := append([]byte{0x06, 0x00}, c.length...)
			plain = append(plain, make([]byte, 1000)...)
			if frames := parseCryptoFrames(plain); len(frames) != 0 {
				t.Fatalf("parsed %d frames from a frame longer than its payload", len(frames))
			}
			if off, length := locateSNIInCrypto(plain); off != -1 || length != 0 {
				t.Fatalf("located a name at %d+%d in a frame longer than its payload", off, length)
			}
			if off, length := LocateSNIOffset(testSealInitial(t, dcid, plain)); off != -1 || length != 0 {
				t.Fatalf("located a name at %d+%d in a sealed Initial whose frame is longer than its payload", off, length)
			}
		})
	}
}
