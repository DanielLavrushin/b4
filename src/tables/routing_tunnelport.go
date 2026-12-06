package tables

import (
	"fmt"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/netif"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

const routeTunnelNetlinkDeadline = 2 * time.Second

const (
	routeAmneziaWGGenlName    = "amneziawg"
	routeAmneziaWGGenlVersion = 3
)

var routeTunnelListenPort = routeTunnelListenPortNetlink

var (
	routeTunnelPortMu   sync.Mutex
	routeTunnelPortSeen = make(map[string]uint16)
)

var routeTunnelPortWarned sync.Map

func routeTunnelFamily(iface string) (string, uint8, bool) {
	switch netif.Of(iface) {
	case netif.KindWireGuard:
		return unix.WG_GENL_NAME, unix.WG_GENL_VERSION, true
	case netif.KindAmneziaWG:
		return routeAmneziaWGGenlName, routeAmneziaWGGenlVersion, true
	}
	return "", 0, false
}

func routeTunnelListenPortNetlink(family string, version uint8, iface string) (uint16, error) {
	c, err := netlink.Dial(unix.NETLINK_GENERIC, nil)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(routeTunnelNetlinkDeadline)); err != nil {
		return 0, err
	}
	id, err := routeGenlFamilyID(c, family)
	if err != nil {
		return 0, err
	}
	ae := netlink.NewAttributeEncoder()
	ae.String(unix.WGDEVICE_A_IFNAME, iface)
	attrs, err := ae.Encode()
	if err != nil {
		return 0, err
	}
	msgs, err := c.Execute(netlink.Message{
		Header: netlink.Header{Type: netlink.HeaderType(id), Flags: netlink.Request | netlink.Dump},
		Data:   append([]byte{unix.WG_CMD_GET_DEVICE, version, 0, 0}, attrs...),
	})
	if err != nil {
		return 0, err
	}
	for _, m := range msgs {
		if port, ok := routeGenlAttrU16(m.Data, unix.WGDEVICE_A_LISTEN_PORT); ok {
			return port, nil
		}
	}
	return 0, fmt.Errorf("%s answered without a listen port for %s", family, iface)
}

func routeGenlFamilyID(c *netlink.Conn, family string) (uint16, error) {
	ae := netlink.NewAttributeEncoder()
	ae.String(unix.CTRL_ATTR_FAMILY_NAME, family)
	attrs, err := ae.Encode()
	if err != nil {
		return 0, err
	}
	msgs, err := c.Execute(netlink.Message{
		Header: netlink.Header{Type: unix.GENL_ID_CTRL, Flags: netlink.Request},
		Data:   append([]byte{unix.CTRL_CMD_GETFAMILY, 1, 0, 0}, attrs...),
	})
	if err != nil {
		return 0, fmt.Errorf("generic netlink family %s: %w", family, err)
	}
	for _, m := range msgs {
		if id, ok := routeGenlAttrU16(m.Data, unix.CTRL_ATTR_FAMILY_ID); ok && id != 0 {
			return id, nil
		}
	}
	return 0, fmt.Errorf("generic netlink family %s has no id", family)
}

func routeGenlAttrU16(data []byte, typ uint16) (uint16, bool) {
	if len(data) < unix.GENL_HDRLEN {
		return 0, false
	}
	ad, err := netlink.NewAttributeDecoder(data[unix.GENL_HDRLEN:])
	if err != nil {
		return 0, false
	}
	for ad.Next() {
		if ad.Type() != typ {
			continue
		}
		v := ad.Uint16()
		return v, ad.Err() == nil
	}
	return 0, false
}

func routeTunnelPortOf(iface string) (uint16, bool) {
	family, version, ok := routeTunnelFamily(iface)
	if !ok {
		return 0, false
	}
	port, err := routeTunnelListenPort(family, version, iface)
	routeTunnelPortMu.Lock()
	defer routeTunnelPortMu.Unlock()
	if err == nil && port != 0 {
		routeTunnelPortSeen[iface] = port
		return port, true
	}
	if err != nil {
		log.Tracef("Routing: reading the listen port of %s failed: %v", iface, err)
	}
	return routeTunnelPortSeen[iface], true
}

func routeResolveTunnelPort(st *routeState) {
	st.tunnel, st.tunnelPort = false, 0
	if st.mode != config.RoutingModeInterface || st.iface == "" {
		return
	}
	st.tunnelPort, st.tunnel = routeTunnelPortOf(st.iface)
	if !st.routerOut && KeeneticOS() {
		return
	}
	if st.tunnelPort != 0 || !st.tunnel {
		routeTunnelPortWarned.Delete(st.setID)
		return
	}
	if prev, warned := routeTunnelPortWarned.Load(st.setID); warned && prev == st.iface {
		return
	}
	routeTunnelPortWarned.Store(st.setID, st.iface)
	if KeeneticOS() {
		log.Warnf("Routing: b4 could not read the listen port of %s, %s, so set '%s' gets no rule for the router's own connections ahead of KeeneticOS's WAN rules: those connections keep the WAN they started on until b4 reads the port",
			st.iface, netif.Describe(st.iface), routeStateSetName(*st))
		return
	}
	log.Warnf("Routing: b4 could not read the listen port of %s, %s, so it cannot keep the tunnel's own packets out of set '%s': if the set's addresses include the tunnel's server, the tunnel can send its own packets into itself and stop passing traffic",
		st.iface, netif.Describe(st.iface), routeStateSetName(*st))
}

func routeTunnelPortUnknown(st routeState) bool {
	return st.tunnel && st.tunnelPort == 0
}

func routeTunnelPortMoved(st routeState) bool {
	if st.mode != config.RoutingModeInterface || st.iface == "" {
		return false
	}
	family, version, ok := routeTunnelFamily(st.iface)
	if !ok {
		return false
	}
	if !st.tunnel {
		return true
	}
	port, err := routeTunnelListenPort(family, version, st.iface)
	return err == nil && port != 0 && port != st.tunnelPort
}

func routeTunnelPortsToRebuild() bool {
	routeMu.Lock()
	defer routeMu.Unlock()
	if routeSyncRetry != nil {
		return false
	}
	for _, st := range routeRuleCache {
		if routeTunnelPortMoved(st) {
			return true
		}
	}
	return false
}

func routeForgetTunnelPorts() {
	routeTunnelPortMu.Lock()
	routeTunnelPortSeen = make(map[string]uint16)
	routeTunnelPortMu.Unlock()
	routeTunnelPortWarned.Clear()
}
