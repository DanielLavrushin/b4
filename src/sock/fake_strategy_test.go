package sock

import (
	"encoding/binary"
	"testing"
)

func TestTheTimestampStrategyLowersByTheSameDefaultInBothFamilies(t *testing.T) {
	const tsval = 5000000
	option := []byte{1, 1, 8, 10, 0, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(option[4:8], tsval)
	for _, v6 := range []bool{false, true} {
		original, l3 := buildMinimalIPv4TCPPacket(100), 20
		if v6 {
			original, l3 = buildMinimalIPv6TCPPacket(100), 40
		}
		original = withTCPOptions(original, l3, option)
		for configured, want := range map[uint32]uint32{0: tsval - 600000, 1234: tsval - 1234} {
			set := seqFakeSet("timestamp", 0, nil)
			set.Faking.TimestampDecrease = configured
			fake := buildSeqFake(t, original, v6, set)
			if got := binary.BigEndian.Uint32(fake[l3+24 : l3+28]); got != want {
				t.Errorf("%s decrease=%d: TSval %d, want %d", familyName(v6), configured, got, want)
			}
		}
	}
}

func TestARandSeqFakeWithoutAnOffsetDrawsItsSequenceNumber(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		original, l3 := helloPacket(t, v6)
		drawn := map[uint32]bool{}
		for range 50 {
			seq, _ := tcpSeqAndPayload(buildSeqFake(t, original, v6, seqFakeSet("randseq", 0, nil)), l3)
			drawn[seq] = true
		}
		if len(drawn) < 45 {
			t.Errorf("%s: 50 fakes carried only %d different sequence numbers", familyName(v6), len(drawn))
		}
	}
}
