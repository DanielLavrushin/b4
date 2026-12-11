package quic

// readVar decodes a QUIC variable‑length integer and returns (value, bytesRead).
// bytesRead==0 signals an error (truncated buffer).
func readVar(b []byte) (uint64, int) {
	if len(b) == 0 {
		return 0, 0
	}
	ln := 1 << (b[0] >> 6) // 0b00→1, 0b01→2, 0b10→4, 0b11→8
	if len(b) < ln {
		return 0, 0
	}
	v := uint64(b[0] & 0x3F)
	for i := 1; i < ln; i++ {
		v = v<<8 | uint64(b[i])
	}
	return v, ln
}
