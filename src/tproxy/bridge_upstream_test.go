package tproxy

import (
	"testing"
	"time"

	"github.com/daniellavrushin/b4/socks5"
)

func TestASessionTheBridgeCarriedIsNotAlsoSentToAnUpstream(t *testing.T) {
	up := startMockSocks(t, 0, okReply)
	bridge, _ := bridgeListener(t, &passOnBridge{handled: true}, nil)
	bridge.Upstream = socks5.ClientConfig{Host: "127.0.0.1", Port: up.port(), Timeout: 2 * time.Second}

	p := acceptedPair(t)
	if _, err := p.client.Write(realClientHello(t, "example.org")); err != nil {
		t.Fatal(err)
	}
	done := handleInBackground(t, bridge, p)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the listener held on to a session the bridge had finished")
	}
	noSocksRequest(t, up, 100*time.Millisecond)
}
