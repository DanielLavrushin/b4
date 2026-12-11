package sni

import "testing"

func tlsRecord(handshake []byte) []byte {
	return append([]byte{0x16, 0x03, 0x01, byte(len(handshake) >> 8), byte(len(handshake))}, handshake...)
}

func FuzzParseTLSClientHelloSNI(f *testing.F) {
	hello := tlsRecord(qBuildClientHello([]byte("example.com")))
	f.Add(hello)
	f.Add(hello[:len(hello)-4])
	f.Add(append(tlsRecord(qBuildClientHello([]byte("localhost"))), hello...))
	f.Add([]byte{0x16, 0x03, 0x01, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, b []byte) {
		sni, _, ok := ParseTLSClientHelloSNI(b)
		if ok && !validateSNI(sni) {
			t.Fatalf("returned an invalid name %q", sni)
		}
	})
}

func FuzzParseTLSClientHelloBodySNI(f *testing.F) {
	f.Add(qBuildClientHello([]byte("example.com"))[4:])
	f.Fuzz(func(t *testing.T, ch []byte) {
		ParseTLSClientHelloBodySNI(ch)
	})
}

func FuzzExtractSNIFromQUIC(f *testing.F) {
	f.Add(qBuildClientHello([]byte("example.com")))
	f.Fuzz(func(t *testing.T, crypto []byte) {
		host, err := extractSNIFromQUIC(crypto)
		if err == nil && (len(host) == 0 || len(host) > MaxSNINameLen) {
			t.Fatalf("returned a name of %d bytes", len(host))
		}
	})
}
