package nfq

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/log"
)

func TestDNSOverTCPReportsAFailedDialToTheAskedResolver(t *testing.T) {
	const ownPort = 5300
	asked := net.ParseIP("198.51.100.9")
	for _, query := range []struct {
		purpose  string
		msg      []byte
		answered bool
	}{
		{"relay", dns.BuildQuery("www.other.test", 1, dnsTypeA), true},
		{"fallback", dns.BuildQuery("www.example.com", 2, dnsTypeA), true},
		{"passthrough", dns.BuildQuery("www.other.test", 3, dnsTypeAXFR), false},
	} {
		for _, dst := range []struct {
			name  string
			ip    net.IP
			port  int
			err   error
			dials bool
		}{
			{"unreachable", asked, 5353, nil, true},
			{"unknown", asked, 5353, errors.New("no original destination"), false},
			{"without an address", nil, 5353, nil, false},
			{"without a port", asked, 0, nil, false},
			{"b4 itself", asked, ownPort, nil, false},
		} {
			t.Run(query.purpose+"/"+dst.name, func(t *testing.T) {
				thisHost(t)
				resetDNSAnswerCache()
				t.Cleanup(resetDNSAnswerCache)
				w := redirectWorker(t, false, redirectSet("", "http://"+refusedAddr(t)+"/dns-query"))
				logs := &syncBuffer{}
				wsCaptureLog(t, log.LevelTrace, logs)

				var dialed []string
				prevDst, prevDial := dnsTCPOriginalDst, dialDNSTCPUpstream
				dnsTCPOriginalDst = func(net.Conn) (net.IP, int, error) { return dst.ip, dst.port, dst.err }
				dialDNSTCPUpstream = func(_ context.Context, _ *config.Config, addr string) (net.Conn, error) {
					dialed = append(dialed, addr)
					return nil, errors.New("no route")
				}
				t.Cleanup(func() { dnsTCPOriginalDst, dialDNSTCPUpstream = prevDst, prevDial })

				s := newDNSTCPServer(w, ownPort)
				t.Cleanup(s.cancel)
				clientEnd, serverEnd := net.Pipe()
				handled := make(chan struct{})
				go func() {
					defer close(handled)
					s.handle(remoteAddrConn{Conn: serverEnd, remote: &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 40000}})
				}()
				_ = clientEnd.SetDeadline(time.Now().Add(5 * time.Second))
				if err := writeDNSTCPMessage(clientEnd, query.msg, time.Second); err != nil {
					t.Fatal(err)
				}
				resp, err := readDNSTCPMessage(clientEnd)
				if rcode, _ := dns.ResponseRcode(resp); (err == nil) != query.answered || query.answered && rcode != dns.RcodeServFail {
					t.Fatalf("answer %x, error %v; want SERVFAIL %v", resp, err, query.answered)
				}
				clientEnd.Close()
				select {
				case <-handled:
				case <-time.After(5 * time.Second):
					t.Fatal("the connection handler never returned")
				}

				var want []string
				if dst.dials {
					want = []string{"198.51.100.9:5353"}
				}
				if !slices.Equal(dialed, want) {
					t.Errorf("dialed %q, want %q", dialed, want)
				}
				line := "DNS TCP: " + query.purpose + " dial 198.51.100.9:5353 failed: no route\n"
				if got := wsLogged(logs, line); got != len(want) {
					t.Errorf("%d failed dials logged, want %d in %q", got, len(want), logs.String())
				}
			})
		}
	}
}
