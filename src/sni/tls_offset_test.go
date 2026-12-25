package sni

import (
	"bytes"
	"strings"
	"testing"
)

func TestAClientHelloIsFoundBehindAnyBytes(t *testing.T) {
	hello := tlsRecordWithSNI("example.com")
	for _, c := range []struct {
		name   string
		prefix []byte
		found  bool
	}{
		{"nothing", nil, true},
		{"one other byte", []byte{0x17}, true},
		{"text", []byte(strings.Repeat("text without a record ", 60)), true},
		{"empty records", bytes.Repeat([]byte{0x16, 0, 0, 0, 0}, 9), true},
		{"an unrelated handshake record", []byte{0x16, 3, 3, 0, 4, 2, 0, 0, 0}, true},
		{"a handshake record that covers the hello", []byte{0x16, 3, 3, 0xff, 0xff, 2, 0, 0, 0}, false},
	} {
		host, version, ok := ParseTLSClientHelloSNI(append(bytes.Clone(c.prefix), hello...))
		if ok != c.found || (ok && (host != "example.com" || version == 0)) || (!ok && host != "") {
			t.Errorf("behind %s: got (%q, %#x, %v), want found=%v", c.name, host, version, ok, c.found)
		}
	}
	for _, b := range [][]byte{nil, {0x16}, []byte("GET / HTTP/1.1\r\n"), {1, 2, 3, 4, 5, 0x16}, {1, 2, 3, 4, 5, 6, 0x16, 3, 1, 0}} {
		if host, version, ok := ParseTLSClientHelloSNI(b); ok || host != "" || version != 0 {
			t.Errorf("%x: got (%q, %#x, %v) from bytes without a hello", b, host, version, ok)
		}
	}
}

func TestANameInAHelloEndsAtItsFirstForbiddenByte(t *testing.T) {
	for name, want := range map[string]string{
		"example.com":       "example.com",
		"example.com\x00ab": "example.com",
		"example.com /path": "example.com",
		"\x00example.com":   "",
		"b\xc3\xbccher.de":  "b\xc3\xbccher.de",
	} {
		if got := extractSNIFromExtension(sniExtensionData(name)); got != want {
			t.Errorf("extension with %q: got %q, want %q", name, got, want)
		}
		if got, _, ok := ParseTLSClientHelloSNI(tlsRecordWithSNI(name)); got != want || ok != (want != "") {
			t.Errorf("hello with %q: got (%q, %v), want %q", name, got, ok, want)
		}
	}
}
