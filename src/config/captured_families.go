package config

import "sync/atomic"

const (
	capturedKnown uint32 = 1 << iota
	capturedIPv4
	capturedIPv6
)

var capturedFamilies atomic.Uint32

func SetCapturedFamilies(v4, v6 bool) {
	bits := capturedKnown
	if v4 {
		bits |= capturedIPv4
	}
	if v6 {
		bits |= capturedIPv6
	}
	capturedFamilies.Store(bits)
}

func ClearCapturedFamilies() { capturedFamilies.Store(0) }
