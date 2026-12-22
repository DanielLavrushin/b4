---
sidebar_position: 4
title: DNS & Routing
description: The set editor tab that picks a resolver for the set's domains and sends the set's traffic through an interface, a proxy or a DSCP value.
---

The **DNS & Routing** tab of the set editor decides which resolver answers the set's domains and where the set's traffic goes. Guides that use it:

- [Routing sites through a VPN or another interface](../guides/vpn.md)
- [Sending sites through a SOCKS5 proxy](../guides/proxy.md)
- [Passing sets to another router](../guides/dscp.md)
- [DNS](../dns.md), for resolvers, pinned addresses and ECH
- [Blocking ads and sites](./blocking.md)

## DNS Redirect {#dns-redirect}

The sub-tab sends the DNS queries for the set's domains to the set's own resolvers. Other domains keep the resolver the device uses. **Fail closed when no resolver is reachable**, **Fragment DNS Queries** and **Fragment Order** are under **Advanced**.

![The DNS Redirect sub-tab with two DoH resolvers and one plain DNS resolver](/img/dns/20261218151430.png)

| Field | What it does | Default |
| --- | --- | --- |
| **Enable DNS Redirect** | Sends the queries for the set's domains to the resolvers below. | Off |
| **Fail closed when no resolver is reachable** | On, the set's names stop resolving while none of its resolvers is reachable. Off, b4 answers from the last good reply or from the device's own resolver. | Off |
| **Resolvers** | The set's resolvers, up to eight: IP addresses for plain DNS and `https://` URLs for DoH. b4 asks them in the order shown, see [A set with more than one resolver](../dns.md#more-resolvers). | Empty |
| **Fragment DNS Queries** | Splits each query to a resolver given by its IP address into IP fragments, for DPI that reads names in DNS queries. Shown when **Resolvers** holds an IP address. | Off |
| **Fragment Order** | Which fragment of a query goes first: **Start first** sends the one with the start of the query, **End first** the one with its end. Shown while **Fragment DNS Queries** is on. | **Start first** |
| **Recommended DNS Servers** | Public resolvers to pick from, all of them or only **Plain DNS** or **DNS-over-HTTPS**. A click adds a server to **Resolvers**, and a click on an added server removes it. | **All** |
| **Remove AAAA records for this set's domains** | Removes the IPv6 addresses from DNS answers for the set's domains, so devices reach them over IPv4, also while **Enable IPv6 Support** is on. See [The IPv4 fallback](../dns.md#the-ipv4-fallback). | Off |
| **Remove ECH keys from DNS answers** | Browsers then send an ordinary ClientHello. See [Removing ECH keys](../dns.md#removing-ech-keys). | Off |
| **Domain and addresses** | Pinned addresses in hosts file order: `157.240.0.174 www.instagram.com`. A pin applies only to names the set targets, also with the redirect off. | Empty |

On a router with NAT, **Fragment Order** has no effect: Linux puts the fragments of a query back together, then sends the query whole or splits it again by its own rules, with the start first. See [IP fragments and connection tracking](../internals/capture.md#ip-fragments).

## Traffic Routing {#traffic-routing}

The sub-tab sends the set's traffic through a network interface or a SOCKS5 proxy, relays it to Telegram, or blocks it.

![The Traffic Routing sub-tab with routing on](/img/routing/20261222001400.png)

| Field | What it does | Default |
| --- | --- | --- |
| **Enable Routing** | Turns routing on for the set. | Off |
| **Routing mode** | **Network interface**, **Upstream SOCKS5 proxy**, **Telegram over WebSocket (built-in)** or **Block (blackhole)**, described below. | **Network interface** |
| **Source Interfaces** | Limits the set to traffic that arrives on the selected interfaces, such as the LAN bridge. See [Which interface is which](../guides/interfaces.md). | None, every interface |
| **Resolved IP TTL (seconds)** | How long an address learned for the set's domains stays in the set. IP targets stay as long as the set lists them. Under **Advanced: learned addresses**. | `3600` |

Routing matches destination addresses: the set's IP, CIDR, GeoIP and ASN targets, the [collected IPs](./targets.md#collected-ips) while **Use collected IPs** is on, and the addresses b4 learns for its domains unless **Domain-only matching** is on. The match happens on the first packet of a connection, before the domain is known, so the set routes the connections to these addresses even when a set without routing has the domain, higher in the list or not. A set higher in the list with [IP priority](./targets.md#ip-addresses) on can keep its addresses out of what this set learns. A set with no domain, IP, GeoIP or ASN target and with **Use collected IPs** off routes nothing, and the tab warns about it. There are three exceptions:

- A set in **Block (blackhole)** mode that [handles only calls](./udp.md#protocol-selection) blocks the calls it takes.
- A set in **Upstream SOCKS5 proxy** mode can route [UDP by port](#udp-by-port).
- A set in **Network interface** or **Upstream SOCKS5 proxy** mode that is another set's [escalation](./escalation.md) backup routes the sites escalated to it, unless it has a port filter or **Domain-only matching** on.

[Source Devices](./targets.md#source-devices) only limit whose traffic the set takes: routing everything a device sends also needs **Match any IP address** under **Targets > IP Addresses**.

### On a kernel without ipset {#no-ipset}

With iptables, routing needs ipset support in the kernel, in every mode. Routing through nftables does not use ipset. On a kernel without it, such as RouterOS on 32-bit ARM routers, no set with routing on installs its rules. b4 finds this out when such a set first fails to install. While a set with routing on stays turned on:

- the tab shows **Firewall rules not installed: this kernel has no ipset support.** under **Enable Routing**;
- **Routing mode** marks **Network interface** and **Telegram over WebSocket (built-in)** with **Needs ipset support in the kernel**. Of the two, only the set's current mode can be selected;
- **Enable per-set DSCP** in the [DSCP](#dscp) block cannot be turned on;
- **System Info** shows **No ipset in the kernel** under **Firewall**. See [A kernel without ipset](../internals/routing.md#no-ipset).

On RouterOS, [Routing sets route nothing](../troubleshooting/platforms.md#mikrotik-no-ipset) describes what still works and how to route sites there.

### Network interface {#output-interface}

The set's traffic leaves through the selected interface, such as a WireGuard or OpenVPN tunnel or a second uplink.

| Field | What it does | Default |
| --- | --- | --- |
| **Output Interface** | The interface the set's traffic leaves by. A missing one is marked **unavailable**, and one that is down is marked **down**. The set's routing stops until the interface is back. | None |
| **Egress IP (optional)** | Rewrites the source address of the set's traffic. b4 adds the address to the output interface itself. The device upstream then routes by that source. | Empty |
| **Gateway (optional)** | The device on the output interface's network that receives the set's traffic, such as a VPN gateway or another router. Empty uses the gateway b4 finds for the interface in the router's routing tables, or a plain route through it. | Empty |
| **Router's own traffic** | Whether the router's own connections to the set's addresses use the output interface too. See [below](#routers-own-traffic). | **Automatic** |
| **Kill switch** | Drops the set's traffic while the output interface is gone. See [below](#kill-switch). | Off |

Traffic that arrives on the output interface itself does not follow the set. With an IPv4 address in **Gateway (optional)** on an Ethernet port, bridge, VLAN, Wi-Fi or TAP interface, IPv4 devices on that network follow the set too, apart from the gateway itself. b4 ignores a gateway that is outside the interface's network or is one of the router's own addresses, and logs the reason. When the field is empty and b4 finds no gateway for an Ethernet port, bridge, VLAN, Wi-Fi or TAP interface, the plain route reaches only the devices on that network. b4 logs a warning that names the set. The field then needs the address of the device that forwards the set's traffic, such as the uplink's router or a VPN gateway. See [Gateway](../internals/routing.md#gateway) and [Sites through a VPN on another device](../guides/vpn.md#another-device).

When the output interface is a tunnel that is up, such as WireGuard or a TUN or TAP device, b4 does not split, fake or duplicate the set's packets and does not detect IP blocks for it. **Drop** and **Reject** for [UDP](./udp.md#blocking-quic) still apply. The set's TCP connections end with `[routed->wg0]` on the **Logs** page. A connection that the router sends out by another interface, such as one from a device in a KeeneticOS internet access policy, ends with `reroute->` and that interface's name instead, or `tunnel->` when the interface is a tunnel. A set routed to a plain interface, such as a second uplink, keeps its bypass strategy.

#### Router's own traffic

The setting covers connections the router opens itself, such as package updates or a proxy running on it. Traffic from the devices on the network follows the set either way.

| Value | What happens |
| --- | --- |
| **Automatic** | The router's own traffic follows the set, except into a TUN or TAP device read by a program on the router, such as Xray or sing-box |
| **Route it too** | Always follows the set |
| **Leave it alone** | Always takes the normal route |

The exception prevents a loop: a proxy behind a TUN device opens its own connection to each destination, which would go back into the same TUN until the router runs out of memory. See [Using b4 with Xray or XrayUI](../guides/xray.md). The field is greyed out on a set limited to a source interface, to selected source devices or to source IP addresses, which never takes the router's own traffic.

#### Kill switch

Without the kill switch, the set's traffic leaves through the normal uplink with the router's real address while the output interface is gone, for example while a VPN client reconnects. With it on, that traffic is dropped. Other traffic is not affected, and routing resumes by itself when the interface returns.

The kill switch also drops the set's traffic while the output interface has not appeared since b4 started, such as the tunnel of a VPN client that starts after b4. Until the interface first appears, the router's own connections to the set's addresses are dropped only with **Router's own traffic** set to **Route it too**. With **Automatic** they take the normal route, so a VPN client on the router can reach its server.

### Upstream SOCKS5 proxy {#upstream-socks5-proxy}

b4 takes over the set's TCP connections and opens each one again through a SOCKS5 proxy, such as Xray or sing-box on the router or on another host. The set's bypass strategy does not apply in this mode. The router's own TCP connections to the set's addresses go through the proxy as well. This includes the lookups of a DNS over TLS resolver on the router when its server is in the set. A set limited to a source interface, to selected source devices or to source IP addresses leaves them alone.

| Field | What it does | Default |
| --- | --- | --- |
| **Upstream SOCKS5 host** | The proxy's host name or address, `127.0.0.1` for a proxy on the router itself. | Empty |
| **Upstream SOCKS5 port** | The proxy's port, commonly `1080`. | `0` |
| **Username (optional)**, **Password (optional)** | For a proxy that requires authentication. | Empty |
| **Send domain name to upstream** | Sends the proxy the host name instead of the address when b4 can tie a name to the connection. Names pinned in the set always go as addresses. TCP only. | On |
| **Route UDP through upstream** | Sends the set's UDP through the proxy too. Off, or with **Block QUIC (force TCP)** on under [Strategy > UDP](./udp.md#blocking-quic), b4 refuses the set's QUIC, and browsers fall back to TCP. A set without targets needs it to route [UDP by port](#udp-by-port). | Off |
| **Fall back to direct on upstream failure** | Connects directly while the proxy cannot be reached. | Off |

#### UDP by port {#udp-by-port}

A set in this mode with no domain, IP, GeoSite, GeoIP or ASN target can send UDP through the proxy by destination port alone, whatever the address. It suits games, calls and other applications whose servers have no fixed addresses. The set routes by port when all of this holds:

- **Route UDP through upstream** is on.
- **Port Filter** under [Strategy > UDP](./udp.md#what-udp-traffic-to-match) lists the ports.
- **Calls** there is not set to **Handle only calls**.
- **Source Interfaces** names an interface, such as the LAN bridge, the set has [source IP addresses](./targets.md#source-ips), or [source devices](./targets.md#source-devices) are selected with **All devices except selected** off.

The tab then names the ports the set routes. When the last condition is not met, b4 installs no rule, and a warning on the tab says what to select. A rule that matched by port alone would also take replies and connections that come in from the internet.

| Traffic | What happens |
| --- | --- |
| UDP that the selected interfaces or devices send to the listed ports | Goes through the proxy |
| UDP to port 53 | Stays with b4's [DNS handling](../dns.md), also when the port is listed |
| TCP | Not routed |
| The router's own UDP | Not taken |
| IPv6 UDP to the listed ports while **Enable IPv6 Support** is off under [Settings > Core](../settings/core.md#protocols) | Leaves directly |

The other UDP settings do not apply to such a set and are hidden. [Routing UDP by port](../guides/proxy.md#udp-by-port) sets one up step by step.

#### Requirements

This mode, the **Telegram over WebSocket (built-in)** mode and the Telegram over WebSocket switch need TPROXY support in the kernel. On OpenWrt with nftables it comes from `kmod-nft-tproxy` and `kmod-nft-socket`, with iptables from `kmod-ipt-tproxy`, `kmod-ipt-socket` and `iptables-mod-tproxy`. Keenetic firmware has the modules. `kmod-nft-fib`, or `kmod-ipt-extra` with `iptables-mod-extra`, lets the rule skip the router's own addresses by type; without them b4 lists the addresses. **System Info** on **Settings > System > Service** shows under **Kernel Capabilities** whether **Transparent proxy (TPROXY)** is available, and names the missing packages.

#### Verifying that it works

A connection the set sends through the proxy ends with `[proxy]` on the **Logs** page, and so does UDP the set routes by port. Without that line the connection was not diverted, usually because its address is not in the set. See [Checking the result](../guides/proxy.md#checking-the-result).

#### When the upstream itself is down

While the proxy does not answer, every connection to the set's addresses hangs and fails, on every TCP port, including other sites on a shared CDN address. UDP the set sends through the proxy is dropped, or leaves directly with **Fall back to direct on upstream failure** on. The dashboard shows **Set X: proxy ... unreachable** and **upstream down**. See [When the upstream is down](../guides/proxy.md#when-the-upstream-is-down).

#### Connections through the built-in SOCKS5 proxy

A client of b4's own [SOCKS5 proxy](../settings/core.md#socks5-proxy) that asks for a host name a proxy set matches goes straight to that set's upstream. See [The built-in SOCKS5 proxy](../internals/routing.md#the-built-in-socks5-proxy).

#### Bridge netfilter

With bridge netfilter on, as OpenWrt's `dockerd` package sets it, connections from devices behind a network bridge such as `br-lan` hang in this mode and in the Telegram modes. See [Bridge netfilter](../internals/routing.md#bridge-netfilter) for the fix.

### Telegram over WebSocket (built-in)

The set's Telegram traffic is relayed over Telegram's WebSocket edge, with no proxy in the Telegram app. The switch on **Settings > Telegram** does the same for every device without a set. See [Telegram over WebSocket](../telegram/websocket-bridge.md).

### Block (blackhole)

The set's traffic never leaves the router. **Block action** decides how: **Reject (fail fast)**, the default, ends the connection at once, and **Drop (silent blackhole)** lets it time out. See [Blocking ads and sites](./blocking.md).

## DSCP {#dscp}

The **DSCP** block at the bottom of **Traffic Routing** writes the set's own DSCP value into the packets sent to the set's addresses, with routing on or off. The router in front of b4 reads the value and routes the set's traffic, for example through a VPN. See [Passing sets to another router](../guides/dscp.md).

### Fields {#dscp-settings}

| Field | What it does | Default |
| --- | --- | --- |
| **Enable per-set DSCP** | Writes the set's value. Turned on with the value at `0`, it fills in the first of `7`, `31`, `6` and `25` that no other set and no **Set DSCP** uses. | Off |
| **DSCP value** | 0-63. `0` clears the field. | `0` |

In packets to the set's addresses, this value replaces the **Set DSCP** value from [Settings > Core > Firewall](../settings/core.md#dscp). The interface list there limits it too, even while **Set DSCP** is off. A [shared set](./sharing.md) does not include the value. Under the [TUN engine](../discovery.md#tun), Discovery and the watchdog's heals cannot test a set with its own value.

### Choosing the value {#dscp-values}

`7`, `31`, `6` and `25` keep normal priority in Linux Wi-Fi, cake and pfifo_fast; the hint under the field lists where other values land. pfSense cannot match these four, and there AF11-AF13 (`10`, `12`, `14`) disturb traffic least. Sets meant for different routes need different values.

### Which packets carry the value {#dscp-addresses}

The value goes by destination address alone, whatever the protocol and port: the set's IP, CIDR, GeoIP and ASN targets, the [collected IPs](./targets.md#collected-ips) while **Use collected IPs** is on, and the addresses b4 learned for its domains. A set higher in the list with [IP priority](./targets.md#ip-addresses) on can keep its addresses out of what this set learns. A CDN address shared by several sites carries the value for all of them. See [Which packets get the value](../internals/dscp.md#dscp-addresses) for overlapping sets.

### The first connection {#dscp-first-connection}

A packet to an address b4 has not written for the set yet leaves without the value. A domain's address is written when b4 sees its DNS answer. Where the devices' DNS does not pass through b4, as with b4 in a [container on MikroTik](../install/mikrotik.md), IP, CIDR, GeoIP and ASN targets give the value from the first packet.

### When the value is not written {#dscp-modes}

The block names the reason, and the switch cannot be turned on while it holds. No value is written:

- in the **Upstream SOCKS5 proxy**, **Telegram over WebSocket (built-in)** and **Block (blackhole)** modes;
- for a set with [source devices](./targets.md#source-devices), included or excluded, or [source IP addresses](./targets.md#source-ips), or with routing limited to **Source Interfaces**;
- for any set while [Device Filtering](../settings/core.md#device-filtering) is on with a device selected;
- for a set with no IP, GeoIP or ASN target and **Use collected IPs** off, when it also has no domain or has **Domain-only matching** on;
- while **Skip IPTables/NFTables Setup** is on.

With iptables, no value is written either where ipsets do not work, such as on a kernel without [ipset support](#no-ipset). The block names this reason after a set with a value is saved.

Through a tunnel such as WireGuard, the router in front of b4 sees only the tunnel's packets, which usually do not carry the value.

### Reading the value on the next router {#dscp-reader}

See [Reading the value on the next router](../guides/dscp.md#reading-the-value-on-the-next-router).

#### Linux with nftables {#dscp-reader-nftables}

See [Linux with nftables](../guides/dscp.md#linux-with-nftables).

#### RouterOS {#dscp-reader-routeros}

See [Routing a set's traffic by its DSCP value](../install/mikrotik.md#routing-by-dscp).

### Firewall rules {#dscp-firewall}

With iptables, the sets' values need the `ipset` command and the `xt_set` kernel module. The rules and their cost per packet are in [Firewall rules and cost](../internals/dscp.md#dscp-firewall).

## How it works in detail

See [How routing sets work](../internals/routing.md), [DSCP rules](../internals/dscp.md) and [Packet marks](../guides/marks.md).

### When the rules cannot be installed {#install-failures}

The **Routing Sets** row under **Firewall** in **System Info** shows how many routing sets are installed. While installing fails, the rows below it show the error. See [When the rules cannot be installed](../internals/routing.md#install-failures).
