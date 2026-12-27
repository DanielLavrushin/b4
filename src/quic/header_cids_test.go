package quic

import (
	"bytes"
	"testing"
)

func TestParseInitialCIDsReturnsBothIDsOfAnInitialOnly(t *testing.T) {
	dcid, scid := []byte{1, 2, 3, 4, 5, 6, 7, 8}, []byte{9, 10, 11}
	longest, tooLong := bytes.Repeat([]byte{7}, 20), bytes.Repeat([]byte{7}, 21)
	for _, c := range []struct {
		name       string
		first      byte
		version    uint32
		dcid, scid []byte
		ok         bool
	}{
		{"v1 Initial", 0xC0, versionV1, dcid, scid, true},
		{"v2 Initial", 0xD0, versionV2, dcid, scid, true},
		{"empty IDs", 0xC0, versionV1, []byte{}, []byte{}, true},
		{"longest IDs", 0xC0, versionV1, longest, longest, true},
		{"destination ID too long", 0xC0, versionV1, tooLong, scid, false},
		{"source ID too long", 0xC0, versionV1, dcid, tooLong, false},
		{"v1 Handshake", 0xE0, versionV1, dcid, scid, false},
		{"unknown version", 0xC0, 0x0a0a0a0a, dcid, scid, false},
	} {
		pkt := testLongHeader(c.first, c.version, c.dcid, c.scid)
		gotDCID, gotSCID, version, ok := ParseInitialCIDs(pkt)
		if !c.ok {
			c.dcid, c.scid, c.version = nil, nil, 0
		}
		if ok != c.ok || version != c.version || !bytes.Equal(gotDCID, c.dcid) || !bytes.Equal(gotSCID, c.scid) {
			t.Errorf("%s: got (%x, %x, %#x, %v), want (%x, %x, %#x, %v)", c.name, gotDCID, gotSCID, version, ok, c.dcid, c.scid, c.version, c.ok)
		}
		if c.ok && len(c.scid) > 0 {
			if _, _, _, ok := ParseInitialCIDs(pkt[:len(pkt)-1]); ok {
				t.Errorf("%s: accepted without the last byte of the source ID", c.name)
			}
		}
	}
}
