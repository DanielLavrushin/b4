package nfq

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/iphealth"
)

func portLimitedSet(entry, tcpPorts, udpPorts string) *config.SetConfig {
	set := newSetOrderNameSet("limited", "Limited", 9, 21, entry)
	set.TCP.DPortFilter, set.UDP.DPortFilter = tcpPorts, udpPorts
	return set
}

func portOpenSet(entry string) *config.SetConfig {
	return newSetOrderNameSet("open", "Open", 3, 5, entry)
}

func domainOnly(set *config.SetConfig) *config.SetConfig {
	set.Targets.DomainOnly = true
	return set
}

func (o setOrderObs) outcome() string {
	return fmt.Sprintf("picked=%q verdict=%s strategy=%q rows=%v", o.picked(), setOrderVerdict(o.verdict), o.strategy, o.rows)
}

func TestASetWhosePortFilterLeavesThePortOutHidesNoOtherSet(t *testing.T) {
	const pattern, same, parent, all = `regexp:^rr[1-8]---sn-`, setOrderGGCName, "googlevideo.com", "regexp:.*"
	dropsQUIC := func(set *config.SetConfig) *config.SetConfig {
		set.UDP.Mode = config.UDPModeDrop
		return set
	}
	holds := func(ipVersion string) *config.SetConfig {
		set := newSetOrderGGCSetWith(true)
		set.Targets.IPVersion = ipVersion
		return set
	}
	for _, c := range []struct {
		name    string
		limited func() *config.SetConfig
		rest    func() []*config.SetConfig
	}{
		{"a pattern above a domain", func() *config.SetConfig { return portLimitedSet(pattern, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{portOpenSet(parent)} }},
		{"a domain above the same domain", func() *config.SetConfig { return portLimitedSet(parent, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{portOpenSet(parent)} }},
		{"a domain above a pattern", func() *config.SetConfig { return portLimitedSet(same, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{portOpenSet(pattern)} }},
		{"a pattern above a pattern", func() *config.SetConfig { return portLimitedSet(pattern, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{portOpenSet(`regexp:\.googlevideo\.com$`)} }},
		{"any domain above any domain", func() *config.SetConfig { return portLimitedSet(all, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{portOpenSet(all)} }},
		{"a domain above any domain", func() *config.SetConfig { return portLimitedSet(parent, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{portOpenSet(all)} }},
		{"a pattern above a set by name alone", func() *config.SetConfig { return portLimitedSet(pattern, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{domainOnly(portOpenSet(parent))} }},
		{"above a set that drops QUIC", func() *config.SetConfig { return portLimitedSet(pattern, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{dropsQUIC(portOpenSet(parent))} }},
		{"above an address set with IP priority", func() *config.SetConfig { return portLimitedSet(pattern, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{holds(""), dropsQUIC(portOpenSet(parent))} }},
		{"above an address set with IP priority for IPv6", func() *config.SetConfig { return portLimitedSet(pattern, "53", "53") }, func() []*config.SetConfig { return []*config.SetConfig{holds("6"), dropsQUIC(portOpenSet(parent))} }},
	} {
		for _, packet := range setOrderCases {
			t.Run(c.name+"/"+packet.id, func(t *testing.T) {
				alone := packet.run(t, newSetOrderHarness(t, nil, c.rest()))
				below := packet.run(t, newSetOrderHarness(t, nil, append([]*config.SetConfig{c.limited()}, c.rest()...)))
				if below.outcome() != alone.outcome() {
					t.Errorf("below a set limited to port 53: %s\nalone: %s", below.outcome(), alone.outcome())
				}
			})
		}
	}
}

func TestTheSetOfANameIsChosenForEachProtocolByItsOwnPortFilter(t *testing.T) {
	const quic, tcp = "QUIC", "TCP"
	for _, c := range []struct {
		name               string
		tcpPorts, udpPorts string
		wantTCP, wantQUIC  string
	}{
		{"the first set takes only TCP", "443", "53", "Limited", "Open"},
		{"the first set takes only QUIC", "53", "443", "Open", "Limited"},
		{"the first set takes both", "443", "443", "Limited", "Limited"},
		{"the first set takes neither", "53", "53", "Open", "Open"},
	} {
		for _, order := range [][]string{{quic, tcp, quic, tcp}, {tcp, quic, tcp, quic}} {
			t.Run(c.name+", "+order[0]+" first", func(t *testing.T) {
				h := newSetOrderHarness(t, nil, []*config.SetConfig{portLimitedSet("googlevideo.com", c.tcpPorts, c.udpPorts), portOpenSet("googlevideo.com")})
				for i, proto := range order {
					if proto == quic {
						if got := h.quicInitial(t, setOrderGGCName).picked(); got != c.wantQUIC {
							t.Errorf("step %d: the QUIC Initial went to %q, want %q", i, got, c.wantQUIC)
						}
						continue
					}
					conn := newSetOrderConn(setOrderGGCAddr, uint16(38854+i), uint32(1000*(i+1)))
					syn := h.syn(t, conn)
					if got := syn.picked(); i > 0 && got != c.wantTCP {
						t.Errorf("step %d: the SYN went to %q, want %q", i, got, c.wantTCP)
					}
					if got := h.hello(t, conn, setOrderGGCName).picked(); got != c.wantTCP {
						t.Errorf("step %d: the ClientHello went to %q, want %q", i, got, c.wantTCP)
					}
				}
			})
		}
	}
}

func TestADNSAnswerOfASetWithoutPort443LeavesTheConnectionToTheNextSet(t *testing.T) {
	for _, c := range []struct {
		name string
		sets []*config.SetConfig
		want string
	}{
		{"another set lists the name", []*config.SetConfig{portLimitedSet("googlevideo.com", "53", "53"), portOpenSet("googlevideo.com")}, "Open"},
		{"another set lists it by name alone", []*config.SetConfig{portLimitedSet("googlevideo.com", "53", "53"), domainOnly(portOpenSet("googlevideo.com"))}, setOrderNoSet},
		{"no other set lists the name", []*config.SetConfig{portLimitedSet("googlevideo.com", "53", "53"), portOpenSet("other.example")}, setOrderNoSet},
		{"the set takes port 443", []*config.SetConfig{portLimitedSet("googlevideo.com", "443", "53"), portOpenSet("googlevideo.com")}, "Limited"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newSetOrderHarness(t, nil, c.sets)
			h.w.storeHostHints(net.ParseIP(setOrderClient), c.sets[0], setOrderGGCName, []net.IP{net.ParseIP(setOrderGGCAddr)})
			if got := h.syn(t, newSetOrderConn(setOrderGGCAddr, 38854, 1000)).picked(); got != c.want {
				t.Errorf("the SYN after the DNS answer went to %q, want %q", got, c.want)
			}
		})
	}
}

func TestAHostHintIsResolvedForThePortOfTheConnection(t *testing.T) {
	sets := []*config.SetConfig{portLimitedSet("googlevideo.com", "443", "53"), portOpenSet("googlevideo.com")}
	h := newSetOrderHarness(t, nil, sets)
	h.w.storeHostHints(net.ParseIP(setOrderClient), sets[0], setOrderGGCName, []net.IP{net.ParseIP(setOrderGGCAddr)})
	for port, want := range map[uint16]string{443: "Limited", 8443: "Open"} {
		set, host, _, _ := h.w.lookupHostHint(h.w.getConfig(), setOrderClient, setOrderGGCAddr, "", port)
		if set == nil || set.Name != want || host != setOrderGGCName {
			t.Errorf("port %d: the hint gives %v for %q, want %s", port, set, host, want)
		}
	}
}

func TestAPortLimitedSetSavedAboveKeepsOpenConnectionsWithTheirSet(t *testing.T) {
	for _, c := range []struct {
		name    string
		open    func() *config.SetConfig
		wantSYN string
	}{
		{"a set that learns addresses", func() *config.SetConfig { return portOpenSet("googlevideo.com") }, "Open"},
		{"a set by name alone", func() *config.SetConfig { return domainOnly(portOpenSet("googlevideo.com")) }, setOrderNoSet},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newSetOrderHarness(t, nil, []*config.SetConfig{c.open()})
			conn := setOrderFirstConnection(t, h)
			h.reload(t, []*config.SetConfig{portLimitedSet(`regexp:^rr[1-8]---sn-`, "53", "53"), c.open()})
			if got := h.data(t, conn).picked(); got != "Open" {
				t.Errorf("after the save the open connection went to %q, want %q", got, "Open")
			}
			if got := h.syn(t, newSetOrderConn(setOrderGGCAddr, 38856, 20000)).picked(); got != c.wantSYN {
				t.Errorf("after the save a new connection to the address went to %q, want %q", got, c.wantSYN)
			}
		})
	}
}

func TestAnAddressLearnedOverOneProtocolKeepsTheSetOfTheOther(t *testing.T) {
	for _, c := range []struct {
		name               string
		tcpPorts, udpPorts string
		wantTCP, wantUDP   string
	}{
		{"the first set takes only TCP", "443", "53", "Limited", "Open"},
		{"the first set takes only UDP", "53", "443", "Open", "Limited"},
		{"the first set takes neither", "53", "53", "Open", "Open"},
	} {
		for _, learnedOver := range []string{"TCP", "QUIC"} {
			t.Run(c.name+", learned over "+learnedOver, func(t *testing.T) {
				limited, open := portLimitedSet("googlevideo.com", c.tcpPorts, c.udpPorts), portOpenSet("googlevideo.com")
				limited.UDP.FilterQUIC, open.UDP.FilterQUIC = "all", "all"
				h := newSetOrderHarness(t, nil, []*config.SetConfig{limited, open})
				if learnedOver == "TCP" {
					setOrderFirstConnection(t, h)
				} else {
					h.quicInitial(t, setOrderGGCName)
				}
				other := newSetOrderConn(setOrderGGCAddr, 41000, 7000).from(setOrderOtherClient)
				if got := h.syn(t, other).picked(); got != c.wantTCP {
					t.Errorf("the SYN of another client went to %q, want %q", got, c.wantTCP)
				}
				for i, payload := range [][]byte{buildQUICInitialWithSNI(t, []byte{9, 9, 9, 9, 9, 9, 9, 9}, setOrderUnlisted), []byte("not a QUIC datagram")} {
					sport := uint16(42000 + i)
					raw := makeV4UDPPacket(payload, net.ParseIP(setOrderOtherClient), net.ParseIP(setOrderGGCAddr), sport, 443)
					if got := h.send(t, "UDP of another client", raw, setOrderOtherClient, setOrderGGCAddr, sport).picked(); got != c.wantUDP {
						t.Errorf("UDP datagram %d of another client went to %q, want %q", i, got, c.wantUDP)
					}
				}
			})
		}
	}
}

func TestASetByNameAloneAboveDecidesOnlyThePortsItTakes(t *testing.T) {
	for _, c := range []struct {
		tcpPorts, udpPorts string
		wantTCP, wantQUIC  string
	}{
		{"53", "53", "Open", "Open"},
		{"443", "53", "Limited", "Open"},
		{"53", "443", "Open", "Limited"},
	} {
		t.Run("TCP "+c.tcpPorts+", UDP "+c.udpPorts, func(t *testing.T) {
			open := portOpenSet("googlevideo.com")
			open.TCP.Duplicate.Enabled, open.TCP.Duplicate.Count = true, 2
			h := newSetOrderHarness(t, nil, []*config.SetConfig{domainOnly(portLimitedSet("googlevideo.com", c.tcpPorts, c.udpPorts)), open})
			for i := range 2 {
				if got := h.quicInitial(t, setOrderGGCName).picked(); got != c.wantQUIC {
					t.Errorf("round %d: the QUIC Initial went to %q, want %q", i, got, c.wantQUIC)
				}
				conn := newSetOrderConn(setOrderGGCAddr, uint16(38854+i), uint32(1000*(i+1)))
				h.syn(t, conn)
				if got := h.hello(t, conn, setOrderGGCName).picked(); got != c.wantTCP {
					t.Errorf("round %d: the ClientHello went to %q, want %q", i, got, c.wantTCP)
				}
				if got := h.quic(t, setOrderGGCAddr, "UDP", []byte("not a QUIC datagram")).picked(); got == "Limited" {
					t.Errorf("round %d: a datagram without a name went to the set that matches by name alone", i)
				}
			}
		})
	}
}

func TestTwoSitesOnOneAddressKeepTheirSetsBelowASetForAnotherPort(t *testing.T) {
	site := func(id, name string) *config.SetConfig { return newSetOrderNameSet(id, id, 3, 5, name) }
	duplicates := func(set *config.SetConfig) *config.SetConfig {
		set.TCP.Duplicate.Enabled, set.TCP.Duplicate.Count = true, 2
		return set
	}
	limited := func() *config.SetConfig {
		set := portLimitedSet("one.example", "53", "53")
		set.Targets.SNIDomains = []string{"one.example", "two.example"}
		return set
	}
	for _, c := range []struct {
		name    string
		sets    []*config.SetConfig
		wantSYN string
	}{
		{"each site has its set", []*config.SetConfig{limited(), duplicates(site("one", "one.example")), site("two", "two.example")}, setOrderNoSet},
		{"only the second site has a set", []*config.SetConfig{limited(), site("two", "two.example")}, "two"},
		{"the first site has a set by name alone", []*config.SetConfig{limited(), domainOnly(site("one", "one.example")), site("two", "two.example")}, setOrderNoSet},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newSetOrderHarness(t, nil, c.sets)
			for _, name := range []string{"one.example", "two.example"} {
				h.w.storeHostHints(net.ParseIP(setOrderClient), c.sets[0], name, []net.IP{net.ParseIP(setOrderGGCAddr)})
			}
			conn := newSetOrderConn(setOrderGGCAddr, 38854, 1000)
			if got := h.syn(t, conn).picked(); got != c.wantSYN {
				t.Errorf("the SYN went to %q, want %q", got, c.wantSYN)
			}
			if got := h.hello(t, conn, "two.example").picked(); got != "two" {
				t.Errorf("the ClientHello for two.example went to %q, want %q", got, "two")
			}
		})
	}
}

func TestALearnedAddressDoesNotReachANextSetByNameAlone(t *testing.T) {
	byName := domainOnly(newSetOrderNameSet("byname", "byname", 4, 6, "googlevideo.com"))
	byName.TCP.DPortFilter = "53"
	h := newSetOrderHarness(t, nil, []*config.SetConfig{portLimitedSet("googlevideo.com", "53", "53"), byName, portOpenSet("googlevideo.com")})
	if conn := setOrderFirstConnection(t, h); h.data(t, conn).picked() != "Open" {
		t.Fatal("the connection that teaches the address did not go to the open set")
	}
	if got := h.quic(t, setOrderGGCAddr, "UDP", []byte("not a QUIC datagram")).picked(); got != setOrderNoSet {
		t.Errorf("a datagram without a name went to %q, want no set", got)
	}
}

func TestAClientHelloOfASetByNameAloneLeavesALearnedAddressToItsSet(t *testing.T) {
	two := newSetOrderNameSet("two", "two", 4, 6, "two.example")
	byName := domainOnly(newSetOrderNameSet("byname", "byname", 3, 5, "one.example"))
	h := newSetOrderHarness(t, nil, []*config.SetConfig{portLimitedSet("one.example", "53", "53"), byName, two})
	h.hello(t, newSetOrderConn(setOrderGGCAddr, 38854, 1000), "two.example")
	for i, teach := range []func(){
		func() {},
		func() { h.hello(t, newSetOrderConn(setOrderGGCAddr, 38855, 1000), "one.example") },
		func() { h.quicInitial(t, "one.example") },
	} {
		teach()
		if got := h.syn(t, newSetOrderConn(setOrderGGCAddr, uint16(38900+i), 5).from(setOrderOtherClient)).picked(); got != "two" {
			t.Errorf("step %d: the SYN of another client went to %q, want %q", i, got, "two")
		}
	}
}

func TestAnUnknownClientStaysOutOfASetForSomeAddressesOnEveryPort(t *testing.T) {
	limited, scoped := portLimitedSet("googlevideo.com", "53", "53"), portOpenSet("googlevideo.com")
	scoped.Targets.SourceIPs = []string{"10.99.0.0/16"}
	h := newSetOrderHarness(t, nil, []*config.SetConfig{limited, scoped})
	conn := newSetOrderConn(setOrderGGCAddr, 38854, 1000)
	h.syn(t, conn)
	if got := h.hello(t, conn, setOrderGGCName).picked(); got != setOrderNoSet {
		t.Errorf("a client outside the set's source addresses went to %q, want no set", got)
	}
}

func TestADeadAddressMovesTheSiteWhoseSetTakesThePort(t *testing.T) {
	limited := func() *config.SetConfig {
		set := portLimitedSet("one.example", "53", "53")
		set.Targets.SNIDomains = []string{"one.example", "two.example"}
		return set
	}
	for _, c := range []struct {
		name  string
		above *config.SetConfig
	}{
		{"below a set for port 53", limited()},
		{"below a set for port 53 by name alone", domainOnly(limited())},
	} {
		t.Run(c.name, func(t *testing.T) {
			two := newSetOrderNameSet("two", "two", 4, 6, "two.example")
			two.Escalate.To = "backup"
			h := newSetOrderHarness(t, nil, []*config.SetConfig{c.above, two, newSetOrderNameSet("backup", "backup", 5, 7, "backup.example")})
			h.w.ipHealth = iphealth.NewTracker(func(string, uint16, int) bool { return false })
			t.Cleanup(h.w.ipHealth.Stop)
			for range 5 {
				h.w.ipHealth.RecordSyn(setOrderGGCAddr, 443, 0, 1, time.Millisecond)
				time.Sleep(20 * time.Millisecond)
			}
			if !waitFor(t, func() bool { return h.w.ipHealth.IsDead(setOrderGGCAddr) }) {
				t.Fatal("the address was not marked dead")
			}
			client, address := net.ParseIP(setOrderClient), []net.IP{net.ParseIP(setOrderGGCAddr)}
			h.w.storeHostHints(client, c.above, "one.example", address)
			h.w.storeHostHints(client, c.above, "two.example", address)
			h.syn(t, newSetOrderConn(setOrderGGCAddr, 38854, 1000))
			if to, _, ok := h.w.destState.GetEscalation("two.example"); !ok || to != "backup" {
				t.Errorf("two.example escalated to %q (%v), want backup", to, ok)
			}
			if to, _, ok := h.w.destState.GetEscalation("one.example"); ok {
				t.Errorf("one.example, which no set takes on port 443, escalated to %q", to)
			}
		})
	}
}
