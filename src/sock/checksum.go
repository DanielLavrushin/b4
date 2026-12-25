package sock

import "encoding/binary"

const ipv6HdrLen = 40

func addWords(sum uint32, b []byte) uint32 {
	for len(b) >= 4 {
		v := binary.BigEndian.Uint32(b)
		sum += v>>16 + v&0xffff
		b = b[4:]
	}
	if len(b) >= 2 {
		sum += uint32(binary.BigEndian.Uint16(b))
		b = b[2:]
	}
	if len(b) == 1 {
		sum += uint32(b[0]) << 8
	}
	return sum
}

func foldChecksum(sum uint32) uint16 {
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	return ^uint16(sum)
}

func udpFoldChecksum(sum uint32) uint16 {
	if checksum := foldChecksum(sum); checksum != 0 {
		return checksum
	}
	return 0xffff
}
