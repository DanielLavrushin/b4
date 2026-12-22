package config

import "sync/atomic"

const (
	capturedKnown uint32 = 1 << iota
	capturedIPv4
	capturedIPv6
	ipv6CaptureFailed
)

const (
	IPv6BypassOff        = "off"
	IPv6BypassUncaptured = "uncaptured"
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

func NoteIPv6CaptureFailed() { capturedFamilies.Or(ipv6CaptureFailed) }

func (c *Config) IPv6CaptureFailed() bool {
	return c.Queue.IPv6Enabled && capturedFamilies.Load()&ipv6CaptureFailed != 0
}

func (c *Config) IPv6Uncaptured() bool {
	bits := capturedFamilies.Load()
	return c.Queue.IPv6Enabled && bits&capturedKnown != 0 && bits&capturedIPv6 == 0
}
