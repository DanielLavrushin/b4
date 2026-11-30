package netif

import (
	"encoding/binary"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/log"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

const (
	routeDumpTimeout = time.Second
	ownerRetry       = time.Second
	specificBitsV4   = 8
	specificBitsV6   = 16
)

var MainRoutes = dumpMainRoutes

var LocalAddrs = readLocalAddrs

type familyRoutes struct {
	unreadable bool
	any        bool
	lengths    []int
	prefixes   map[netip.Prefix]struct{}
}

var (
	specificMu sync.Mutex
	specificAt [2]time.Time
	specific   [2]*familyRoutes
)

var (
	ownerMu      sync.Mutex
	ownerAt      time.Time
	ownerRetried time.Time
	owners       map[netip.Addr]string
)

func HasSpecificRoute(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap().WithZone("")
	family := 0
	if addr.Is6() {
		family = 1
	}
	specificMu.Lock()
	defer specificMu.Unlock()
	if specific[family] == nil || time.Since(specificAt[family]) >= routeTTL {
		specific[family] = loadFamilyRoutes(addr.Is6(), specific[family])
		specificAt[family] = time.Now()
	}
	routes := specific[family]
	if routes.unreadable || !routes.any {
		return true
	}
	for _, bits := range routes.lengths {
		if p, err := addr.Prefix(bits); err == nil {
			if _, hit := routes.prefixes[p]; hit {
				return true
			}
		}
	}
	return false
}

func loadFamilyRoutes(v6 bool, prev *familyRoutes) *familyRoutes {
	list, err := MainRoutes(v6)
	if err != nil {
		if prev == nil || !prev.unreadable {
			family := "IPv4"
			if v6 {
				family = "IPv6"
			}
			log.Warnf("DNS: the %s main routing table could not be read, so b4 handles DNS for every %s client until it can: %v", family, family, err)
		}
		return &familyRoutes{unreadable: true}
	}
	out := &familyRoutes{prefixes: map[netip.Prefix]struct{}{}}
	seen := map[int]bool{}
	shortest := specificBitsV4
	if v6 {
		shortest = specificBitsV6
	}
	for _, p := range list {
		if !p.IsValid() || p.Addr().Is6() != v6 {
			continue
		}
		out.any = true
		if p.Bits() < shortest {
			continue
		}
		p = p.Masked()
		out.prefixes[p] = struct{}{}
		if !seen[p.Bits()] {
			seen[p.Bits()] = true
			out.lengths = append(out.lengths, p.Bits())
		}
	}
	return out
}

func dumpMainRoutes(v6 bool) ([]netip.Prefix, error) {
	c, err := netlink.Dial(unix.NETLINK_ROUTE, nil)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(routeDumpTimeout)); err != nil {
		return nil, err
	}
	req := make([]byte, unix.SizeofRtMsg)
	req[0] = unix.AF_INET
	if v6 {
		req[0] = unix.AF_INET6
	}
	msgs, err := c.Execute(netlink.Message{
		Header: netlink.Header{Type: unix.RTM_GETROUTE, Flags: netlink.Request | netlink.Dump},
		Data:   req,
	})
	if err != nil {
		return nil, err
	}
	return parseMainRoutes(msgs, v6), nil
}

func parseMainRoutes(msgs []netlink.Message, v6 bool) []netip.Prefix {
	family, size := byte(unix.AF_INET), 4
	if v6 {
		family, size = unix.AF_INET6, 16
	}
	var out []netip.Prefix
	for _, m := range msgs {
		d := m.Data
		if m.Header.Type != unix.RTM_NEWROUTE || len(d) < unix.SizeofRtMsg || d[0] != family || int(d[1]) > 8*size {
			continue
		}
		if d[7] != unix.RTN_UNICAST || binary.NativeEndian.Uint32(d[8:12])&unix.RTM_F_CLONED != 0 {
			continue
		}
		ad, err := netlink.NewAttributeDecoder(d[unix.SizeofRtMsg:])
		if err != nil {
			continue
		}
		table := uint32(d[4])
		dst := make([]byte, size)
		for ad.Next() {
			switch ad.Type() {
			case unix.RTA_TABLE:
				table = ad.Uint32()
			case unix.RTA_DST:
				if b := ad.Bytes(); len(b) == size {
					copy(dst, b)
				}
			}
		}
		if ad.Err() != nil || table != unix.RT_TABLE_MAIN {
			continue
		}
		addr, _ := netip.AddrFromSlice(dst)
		out = append(out, netip.PrefixFrom(addr, int(d[1])))
	}
	return out
}

func AddrOwner(ip net.IP) string {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return ""
	}
	addr = addr.Unmap().WithZone("")
	ownerMu.Lock()
	defer ownerMu.Unlock()
	now := time.Now()
	if owners == nil || now.Sub(ownerAt) >= routeTTL {
		owners, ownerAt = LocalAddrs(), now
	}
	name, found := owners[addr]
	if !found && ownerAt != now && now.Sub(ownerRetried) >= ownerRetry {
		ownerRetried = now
		owners, ownerAt = LocalAddrs(), now
		name = owners[addr]
	}
	return name
}

func readLocalAddrs() map[netip.Addr]string {
	out := map[netip.Addr]string{}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if addr, ok := netip.AddrFromSlice(n.IP); ok {
				addr = addr.Unmap()
				if prev, dup := out[addr]; dup && prev != iface.Name {
					out[addr] = ""
				} else if !dup {
					out[addr] = iface.Name
				}
			}
		}
	}
	return out
}

func forgetRoutes() {
	specificMu.Lock()
	specific = [2]*familyRoutes{}
	specificMu.Unlock()
	ownerMu.Lock()
	owners = nil
	ownerRetried = time.Time{}
	ownerMu.Unlock()
}
