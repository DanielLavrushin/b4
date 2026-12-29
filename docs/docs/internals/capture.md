---
sidebar_position: 50
title: Packet capture
description: How packets reach b4 with NFQUEUE and TUN, the firewall rules b4 installs, kernel requirements, and how the engine starts.
---

The packet engine is the part of b4 that sees traffic. It reads the first packets of each connection, matches them against the sets and applies the strategies. Packets reach it in one of two ingestion modes, NFQUEUE or TUN, selected under [Settings > Core > Packet Engine](../settings/core.md#packet-engine). Both depend on firewall rules that b4 installs and keeps in place.

## NFQUEUE {#nfqueue}

In NFQUEUE mode, iptables or nftables rules hand packets to netfilter queues, and b4 reads them. b4 reads one queue per worker thread, numbered upward from **Queue Start Number**: 537 to 540 with the defaults.

Only the start of each connection is queued. **TCP Connection Packets Limit** and **UDP Connection Packets Limit** under [Settings > Core](../settings/core.md#queue-and-packet-processing) set how many packets, 19 and 8 by default. With iptables the count uses the `connbytes` match. The fakes and split segments b4 sends into a connection count toward the limit as well. A limit below these defaults is raised to them when the configuration is saved. The limits apply to every set.

### Where the rules sit {#hooks}

| Traffic | Hook | Interface compared by Capture Interfaces |
| --- | --- | --- |
| Forwarded by the router | `postrouting`, after the routing decision | The one the packet leaves by |
| Forwarded, with **Device Filtering** on and devices selected | `forward`, matching the source MAC address, or the source IP address of a device added by hand | The one the packet leaves by |
| Opened by the router itself | `postrouting`; `output` with **Device Filtering** on and devices selected | The one the packet leaves by |
| The reply direction, and DNS | `prerouting` | The one the packet arrives on |

The TCP rules select packets by conntrack direction. In `postrouting`, `forward` and `output` they take the packets in the direction of a connection's first packet, in `prerouting` the replies. b4 takes the direction of a TCP packet from the hook it was queued at. Where the kernel cannot select by direction, see [When b4 tells the direction by port](#direction-by-port).

Packets whose mark has every bit of b4's queue mark and no other bit outside `0x77067fff` pass without being queued. On kernels 3.14 and later, b4 also releases from the queue unchanged a packet that a socket on the router sent with every bit of the queue mark. The queue mark is described under [Packet marks](../guides/marks.md#the-queue-mark).

With iptables, an address family whose iptables lacks the `NFQUEUE` target or the `connbytes` match gets no capture rules. When neither IPv4 nor IPv6 can take them, the engine does not start.

### Packets that leave by another route {#tunnel-egress}

A packet that leaves through a WireGuard or AmneziaWG interface or a TUN or TAP device that is up gets no strategy: a set that matches it sends no fakes, splits nothing and leaves its QUIC and the replies of its connection alone. Block sets still block it. The connection of such a packet that a set matches ends with `[tunnel->wg0]` on the **Logs** page, and `flags:tunnel` finds it on the **Traffic** page.

The DPI on the uplink sees only the tunnel's own packets. A service that routes by mark, such as MagiTrickle, sends the connection's own packets into the tunnel. The packets b4 injects carry the queue mark instead of that service's mark. They follow the router's main routing and can leave outside the tunnel.

A tunnel that carries the IPv4 default route of the main table, the one with the lowest metric, is the router's uplink. The packets b4 injects follow it too, and packets that leave through it get strategies as usual.

A packet that carries another service's mark gets no strategy in the same way when the packets b4 injects for its address would leave by another interface than the packet or, over IPv4, would find no route at all. b4 asks the kernel which interface a packet with the mark of the packets it injects, the queue mark with `0x2000000` added, takes to that address. This covers a VPN over PPP, an IPsec tunnel interface and a second uplink that the service chooses by its mark. Such a connection ends with `[reroute->ppp1]` on the **Logs** page, and `flags:reroute` finds it on the **Traffic** page. When the packet carries the route mark of one of b4's own sets that routes through its interface, b4 asks with that mark, so a connection that the set routes keeps its strategy. A packet whose mark has every bit of the queue mark, as KeeneticOS gives the devices of its hotspot, gets no strategy either while an enabled set routes addresses through another interface than the packet leaves by. That set's rule sends the packets b4 injects to its addresses through its own interface, and b4 cannot tell whether the packet's address is among them. A set with **Domain-only matching** on and no IP address listed routes nothing and does not count. A set without destinations that routes the sites [escalated](../sets/escalation.md) to it counts only for the connections to those sites. b4 makes this check for every mark only with legacy iptables, as long as no other service on the router keeps nftables tables and **Skip IPTables/NFTables Setup** is off. b4 looks for those tables when it sets up its rules and again with every rule check at **Firewall Monitor Interval (seconds)**. In other setups, the output chains of other services still see the packets b4 injects and can give them their own mark. There b4 checks only a mark that has every bit of the queue mark.

A set that b4 itself routes into such a tunnel keeps its own rules; see [Packet manipulation with a tunnel egress](../guides/xray.md#packet-manipulation-with-a-tunnel-egress).

### Capture Interfaces in depth {#capture-interfaces}

**Capture Interfaces** is a filter on the rules above, not a list of interfaces b4 attaches to, and it does not choose a direction. For forwarded traffic the interface compared is the one the packet leaves by, which the routing table decides. A VPN client or a transparent proxy that moves the default route therefore moves every packet to another interface, and a selection made before that stops matching.

While the selection matches nothing, packets are still queued to b4, at the same cost, and every one is accepted unchanged. No set applies and no strategy runs. The card on **Packet Engine** then names the interface the traffic leaves by and, while some traffic still matches, the share b4 does not inspect. The per-interface counts behind that notice are in the diagnostics report as `packets_leaving` and `packets_arriving`. [Which interface is which](../guides/interfaces.md) compares this field with the interface fields of a set.

## TUN {#tun}

In TUN mode, target traffic is routed through a virtual interface, `b4tun0` by default, that b4 reads. b4 sends each processed packet on through a raw socket and out the uplink, which follows the default route unless **Uplink interface** pins it. TUN mode handles IPv4 only.

### What TUN captures {#tun-capture}

| Kernel | Captured | **Capture** row in System Diagnostics |
| --- | --- | --- |
| With the `connbytes` match | The first packets of each connection to the capture ports | `ports` |
| Without `connbytes` | The whole default route goes through the TUN device | `default` |

The capture ports are TCP and UDP 443, the ports in the port filters of the sets, and TCP 80 while a set uses **Empty line before HTTP method**.

In `ports` mode with the `xt_conntrack` match, the TCP capture rules take only the packets in the direction of a connection's first packet, and the reset capture only resets in the reply direction. With **Skip IPTables/NFTables Setup** off, b4 takes the direction of a TCP packet it reads from the TUN device from the first of these that applies:

- In `ports` mode with `xt_conntrack`, every packet other than a reset is the device's.
- Where b4 counts the packets itself, without `connbytes`, the first packet b4 saw of the connection decides: after a SYN its packets are the device's, after a SYN-ACK they are replies.
- Otherwise the ports decide: for a reset in `ports` mode with `connbytes`, for every packet in `ports` mode with `connbytes` but without `xt_conntrack`, and for a connection whose first packet b4 did not see. See [When b4 tells the direction by port](#direction-by-port).

### Forwarded traffic and the raw table {#tun-forwarded}

The router forwards packets for other hosts, such as LAN clients or Docker containers on a bridge network. TUN sends such a packet on as a copy, and the copy has to skip connection tracking. b4 arranges this with a `NOTRACK` rule in the iptables `raw` table. Without it, the kernel's NAT gives the copy a new source port, and the reply never reaches the client.

A kernel without the `raw` table (`iptable_raw`) or without the `CT` target (`xt_CT`), such as the Synology DSM kernel, cannot hold that rule. b4 treats a failed SNAT into the TUN device the same way. In both cases it captures only the connections the router makes itself, those of its SOCKS5 and MTProto proxies included:

- forwarded traffic gets no bypass strategies, and b4 does not see its DNS queries;
- routing and blocking sets still apply to forwarded traffic;
- where `connbytes` is missing as well, every packet of the captured connections goes through the TUN device, and b4 counts them itself to process only the first ones.

The log says so at startup, and **System Diagnostics** shows **This device only** in the **Captured Traffic** row under **Engine**. With **Skip IPTables/NFTables Setup** on, b4 installs neither rule and keeps capturing forwarded traffic.

### Address translation {#tun-nat}

The TUN engine itself rewrites the source address of captured packets to the uplink address. Its rule stays ahead of any masquerade rule that names no outgoing interface. NAT Masquerade leaves out the TUN device and the device [Discovery uses under TUN](./discovery.md#tun), so the probes keep the source address their route gives them. When TUN captures only the router's own traffic, the rule is a NAT exemption instead, `-o <device> -j ACCEPT`, which keeps the source address.

## When b4 tells the direction by port {#direction-by-port}

b4 tells a TCP packet's direction by its ports with **Skip IPTables/NFTables Setup** on. In NFQUEUE mode it does so as well for an address family whose kernel lacks the conntrack direction match: `xt_conntrack` with iptables, `ct direction` of `nft_ct` with nftables. The cases in TUN mode are listed under [What TUN captures](#tun-capture). A packet from one of the TCP ports b4 queues, 443, the ports in the sets' TCP port filters and 80 while a set uses **Empty line before HTTP method**, counts as a server's reply. Rules added by hand while **Skip IPTables/NFTables Setup** is on are expected to queue a device's packets by destination port and the replies by source port.

Devices pick the source ports of their own connections from 32768-60999 (Linux, Android) or 49152-65535 (Windows, macOS, iOS). In this mode, a set's TCP port filter that covers these ports makes b4 pass the connections from them unprocessed. **Recent changes** on the [dashboard](../dashboard.md#recent-changes) then shows **TCP port filters cover the source ports of client connections**, with the ports. A filter below 32768 avoids it.

## Connection tracking with Skip IPTables/NFTables Setup {#skip-setup-conntrack}

Without **Skip IPTables/NFTables Setup**, b4 sets the kernel's TCP connection tracking to accept packets outside the expected window (`net.netfilter.nf_conntrack_tcp_be_liberal` set to `1`) and to skip checksum checks while it runs. With the switch on, both settings stay as they are. In NFQUEUE mode the fakes of **TCP Check**, and of **TCP Timestamp** on connections without TCP timestamps, acknowledge data the server never sent. Strict tracking marks such a fake invalid, so the router's NAT does not translate it, and a rule that drops invalid packets on the output path drops it. The log warns once when a set sends such fakes while `net.netfilter.nf_conntrack_tcp_be_liberal` is `0`.

## IP fragments and connection tracking {#ip-fragments}

b4 sends a packet as two IP fragments in three cases:

- a QUIC Initial in the [Fake & Fragment](../sets/udp.md#fake-settings) mode;
- a TCP packet with the [IP Fragmentation](../sets/tcp/splitting.md) method;
- a DNS query with [Fragment DNS Queries](../sets/routing.md#dns-redirect) on.

Linux connection tracking puts the fragments back together, in NFQUEUE and TUN mode alike. It is active when a firewall rule needs it, as NAT and b4's own capture rules do. The [`NOTRACK` rule](#tun-forwarded) of TUN mode applies only after the fragments are joined. The kernel may then split the joined packet itself, which changes what the settings do:

| Setting | With connection tracking |
| --- | --- |
| **Fragment Order**, and **Reverse Fragment Order** with **IP Fragmentation** | The fragment with the start of the packet always goes first. |
| **Segment 2 Delay** between the fragments | The whole packet waits, and the fragments go out one right after the other. |
| The cut | Depends on the kernel: the first fragment keeps its size or takes the size of the larger one, or the packet leaves whole. |

An IPv4 packet that fits the MTU leaves whole on kernels older than 5.11 whose stable updates do not include the fix from 5.11. TCP segments and fakes are separate packets, and connection tracking does not join them.

A router with NAT between b4 and the provider, such as the RouterOS host of a b4 container, joins the fragments too.

## Dropped QUIC connections {#dropped-quic-connections}

b4 sees only the first packets of a connection. When a set drops or rejects a QUIC connection, by its UDP action mode, as a block set or because the address is [banned](../sets/tcp/general.md#banned-addresses), b4 keeps the later packets of the connection from passing as well:

| Engine | How | Needs |
| --- | --- | --- |
| NFQUEUE, nftables | The connection's addresses and ports go into the set `b4_udp_drop4` or `b4_udp_drop6` in `inet b4_mangle` for 2 minutes, and a rule in `b4_chain` drops its packets. b4 also deletes the connection's conntrack entry, and once the set lets go of the connection, its packets reach b4 again | `nf_conntrack_netlink` for the deletion |
| NFQUEUE, iptables | b4 deletes the connection's conntrack entry. The later packets start a new entry, reach b4 and are dropped again | `nf_conntrack_netlink` |
| TUN, with `xt_connbytes` | b4 deletes the connection's conntrack entry, and the later packets are steered into the TUN device again | `nf_conntrack_netlink` |
| TUN, without `xt_connbytes` | b4 processes every later packet of the connection | Nothing |

Without `nf_conntrack_netlink`, iptables and TUN with `xt_connbytes` drop only the packets b4 sees, the first 8 by default (**UDP Connection Packets Limit**). With nftables the drop set still holds the connection, for 2 minutes or until b4 rebuilds its rules. On OpenWrt the module is in the package `kmod-nf-conntrack-netlink`, which the installer recommends. The row **QUIC drop holds for the whole connection** under **Kernel Capabilities** in [System Info](../settings/system.md#system-info) shows whether the router holds such a drop. UDP other than QUIC that a set drops, such as a game's, is dropped only within the packets b4 sees.

A settings change applies to the held connections too. b4 decides each of them again under the new settings. With nftables, b4 empties the drop sets for this only where `nf_conntrack_netlink` is available. Without it, a connection in a drop set stays dropped until its 2 minutes pass or b4 rebuilds its rules.

The drop set holds a connection by its addresses and ports. A new QUIC connection that a device opens from the same port to the same server address and port within those 2 minutes is dropped as well, whatever name it carries.

## Collected IP targets {#collected-ips}

[Collect detected IPs](../sets/tcp/general.md#collect-detected-ips) judges a connection by what the NFQUEUE engine sees of it and by its conntrack entry. It opens no connection of its own. [Collected IPs](../sets/targets.md#collected-ips) describes what the pool does for the sets that use it.

### What counts as silent {#collected-silent}

b4 starts to watch a connection of a Collect set at its ClientHello, when it knows where the ClientHello ends and conntrack holds an established entry with packet counters for the connection. At the **Detection Timeout** the connection counts as silent when it is still the same established entry, the server has acknowledged the whole ClientHello and the reply counters show no data from the server since then. Acknowledgements without data do not count as an answer, and neither does a SYN-ACK the server sends again. Server data, a closed or replaced entry or counters b4 cannot read end the watch without a count. b4 never watches the connections of **Reuse WSSIZE connection** that it opens itself.

Until two connections are counted, a silent connection whose ClientHello came before the **Detection Timeout** of the last counted connection to the same address and port had run out is not counted: the two ran at the same time. b4 holds it as long as a counted one and resets it with the others when the address is collected. A server answer on it starts the count over.

| Item | Value |
| --- | --- |
| How long b4 holds the first silent connection, to reset it with the second | Up to 2 minutes past its **Detection Timeout** |
| Addresses in the pool | 1024, in memory only; the pool is empty after b4 restarts |
| Lifetime of a collected address | 6 hours from its collection, never extended |
| Addresses whose silent connections are being counted | 1024 |
| Connections of Collect sets that b4 remembers | 4096 |

When the pool, the counted addresses or the remembered connections reach their limit, b4 logs one warning until the number drops below it again.

Collect reads the reply counters of conntrack. In NFQUEUE mode, b4 turns on `net.netfilter.nf_conntrack_acct` while some enabled set with **Collect detected IPs** does not itself use collected IPs, and puts the saved value back once no set reads the counters. When the value already reads `1` and b4 has saved none, for example because its own packet limits turned accounting on, b4 leaves it as it is. On nftables, the queue rules for replies count the reply packets of a connection while such a set is enabled, as on iptables, instead of the packets in the connection's original direction.

### Which set takes the address {#collected-owner}

A set with **Use collected IPs** that sends traffic through its proxy, its interface, the Telegram over WebSocket mode or WSSIZE reuse takes a connection when its firewall rules are in place for that address family and apply to the device, wherever the set sits in the list. WSSIZE reuse takes only TCP to port 443 of an address family its **IP Version Filter** allows, and only while reuse is in effect. The router's own connections count only where the set carries the router's traffic. b4's own connections are never taken this way. An answer from the server on a watched connection that no such set takes, and whose own set does not use collected IPs, starts the count over and removes the address from the pool. An answer on any other watched connection does neither.

b4 collects an address only when a set with **Use collected IPs** would take the next connection to it from that device. That is a set that takes it as above, or else the set with **Use collected IPs** that wins the address match for the device and port. When that set has no rules yet, for example because it has no address so far, it takes the address if it sends traffic through its proxy, its interface or the Telegram over WebSocket mode, or if it has WSSIZE reuse in effect and the port is 443. Otherwise it must also win the address match among all sets and keep the connection against a set that names the server, as [IP priority](./matching.md#ip-priority) decides. When no set qualifies, b4 logs `not collected: no set with Use collected IPs takes its next connection` at the info level, or `not collected: no enabled set has Use collected IPs` when no enabled set has the option. Later silent connections of the same set from the same device and interface to that address and port then end without a count until a save or a change of the pool. While an enabled set is limited to source addresses, this covers only connections from the same source address.

A [set that collects for itself](../sets/tcp/general.md#own-collected) gets a reuse relay of its own, which b4 adds after all the sets and shows under the set's name. The set's IP, GeoIP and ASN targets move to the relay, which keeps the set's place in the list for address matches. Only that relay takes the addresses the set collects, by the WSSIZE reuse rule above, and it takes none that other sets collected. When the relay does not take an address, b4 logs `not collected: the reuse relay of set '<name>' does not take its next connection` instead. Its firewall divert and listener start with the first address the set collects, or at once when the set has IP, GeoIP or ASN targets.

### Installing the pool {#collected-install}

Every change of the pool is installed before the packet engine matches it: the destination sets and [guard sets](../guides/marks.md#collected-addresses) of the routing sets that use collected IPs, the capture sets below, and a check that their transparent listeners run for each address family they hold collected addresses of. Only then does b4 reset the silent connections, so that the device's retries reach the set. A save during an install makes the install run again at the next pass.

When the install fails, b4 logs a warning, puts back the pool it had installed before and does not collect the new address. After a save that changes the firewall rules, the install fails the same way until the firewall holds the new configuration, and b4 logs this once at the info level instead of a warning. An address that was leaving the pool stays in it, and b4 tries that removal again after 10 seconds, doubling the wait up to 5 minutes. A delete the kernel refuses counts as a failure as well.

For the per-set MSS clamp and packet duplication, b4 keeps collected addresses in capture sets of their own, in NFQUEUE mode only:

| Set | Present while | nftables, in `inet b4_mangle` | iptables |
| --- | --- | --- | --- |
| `b4_mss_<n>_v4c`, `b4_mss_<n>_v6c` | An enabled set with **MSS Clamping** uses collected IPs; `<n>` is its position in the set list, from 0. Only for an enabled address family its source devices cover | Type `ipv4_addr` or `ipv6_addr` | ipset `hash:ip` |
| `b4_dup_v4c`, `b4_dup_v6c` | Any enabled set with packet duplication uses collected IPs, for each enabled address family | Type `ipv4_addr` or `ipv6_addr` | ipset `hash:ip` |

The MSS rules for these sets are those of the set's other addresses, at its clamp size. Duplication adds one queue rule per address family to `b4_chain` or `B4`, next to the rule for the set's other duplication addresses. A change of the pool only adds and deletes members. Turning **Use collected IPs**, the clamp or duplication on or off in such a set, or removing the set, rebuilds the firewall, and a rebuild or a restore by the firewall monitor fills the sets from the pool installed last. The monitor checks their rules, not their members. On iptables without a usable `ipset`, b4 leaves them out and logs a warning.

## Kernel requirements {#kernel-requirements}

| Feature | Needs |
| --- | --- |
| NFQUEUE with iptables | `nfnetlink_queue`, the `xt_NFQUEUE` target and the `xt_connbytes` match. `xt_conntrack` for selecting TCP packets by direction |
| NFQUEUE with nftables | `nfnetlink_queue` and `nft_queue`. `nft_ct` for the packet limits and for selecting TCP packets by direction |
| TUN | `/dev/net/tun` and the `iptables` command or the iptables-nft shim; `iptables-legacy` where `iptables` cannot reach the kernel's firewall. `xt_connbytes` for capture by port, `xt_conntrack` for selecting TCP packets by direction, `iptable_raw` and `xt_CT` for forwarded traffic |
| The device behind forwarded traffic in TUN mode | `/proc/net/nf_conntrack`, or `nf_conntrack_netlink` where that file is missing, as in distribution kernels and the MikroTik container. Without either, logs and device filters show the uplink address, b4 sends the device none of its resets and ICMP rejects, a connection a set blocks waits out its timeout, and a DNS query a set would answer passes unchanged to the resolver the device asked, or is dropped by a block set or a set with **Fail closed when no resolver is reachable** |
| Holding a dropped QUIC connection | `nf_conntrack_netlink`, with iptables and in TUN mode with `xt_connbytes`; with nftables for deleting the conntrack entry and for releasing held connections after a settings change, see [Dropped QUIC connections](#dropped-quic-connections) |
| Testing a silent server for a ban before the device gives up | `nf_conntrack_netlink` and conntrack accounting. The packet limits of b4's capture rules turn accounting on: `xt_connbytes`, or `ct original packets` with nftables. Without them, accounting needs `net.netfilter.nf_conntrack_acct` set to `1`. When either is missing, a silent connection counts toward the test only if the device gives up on it within 2 minutes after the **Detection Timeout**, see [Banned addresses](../sets/tcp/general.md#banned-addresses) |
| Collect detected IPs | `nf_conntrack_netlink` and conntrack accounting, which b4 turns on itself, see [What counts as silent](#collected-silent) |
| Collected addresses of a routing set | With iptables, `xt_connmark`, `xt_CONNMARK` and `xt_conntrack`; without the first two, a set other than a block set works without its [collected rules](../guides/marks.md#collected-addresses) and b4 logs a warning. With nftables, `nft_ct` |
| DSCP with iptables | The `xt_DSCP` module, on OpenWrt in `kmod-ipt-ipopt` and `iptables-mod-ipopt`. The values of sets also need the `ipset` command and the `xt_set` module |
| DSCP with nftables | Nothing extra |
| Interception of DNS over TCP | The `REDIRECT` target in the `nat` table |

The **Kernel Modules** and **Kernel Capabilities** sections of [System Info](../settings/system.md#system-info) show which of these are present, and the packages that provide a missing one. They do not show conntrack accounting, which `sysctl net.netfilter.nf_conntrack_acct` reports.

## Engine start and retries {#engine-start-and-retries}

b4 starts the packet engine before the web interface. When the engine fails, b4 removes the rules it had installed and keeps running without it:

- traffic passes through the router untouched;
- the web interface, the SOCKS5 proxy and the MTProto proxy stay up, and so do the rules of their **Expose to internet** switches;
- the other firewall rules, the routing sets and the watchdog stay off.

The reason is logged at the ERROR level, shown on the [dashboard](../dashboard.md#packet-engine-not-running) and on the **Packet Engine** card. For example, on a kernel without the queue modules iptables rejects the `NFQUEUE` target. A TUN engine with an automatic uplink finds no default route while the WAN or VPN is still down.

b4 retries by restarting itself in place: it shuts down as on a stop signal and starts again with the same command line, which reads the configuration file anew. The process ID stays the same, and a container runtime or a supervisor sees no exit.

| Retry | After |
| --- | --- |
| First | 15 seconds |
| Second | 30 seconds |
| Third | 60 seconds |

A cause that clears up by itself, such as a WAN link that comes up after b4, is picked up by one of these retries. After the third failed retry, b4 stays without the engine until it is restarted, from the web interface or by the service manager, which starts the count again. With the web server off, port `0`, b4 exits with the error instead.

## Keeping the rules in place {#firewall-monitor}

Router firmware rebuilds its firewall on events such as an interface coming up or a change of port forwarding, and removes the rules of b4 with it. At **Firewall Monitor Interval (seconds)** b4 checks its rules and puts back the missing ones. `SIGUSR1` starts the check at once.

- In NFQUEUE mode, `0` turns the check off, and removed rules stay removed.
- In TUN mode the interval is at least 10 seconds, and `0` turns nothing off. The TUN engine checks its capture chain `B4_TUN` and the jumps into it, and the monitor checks the masquerade, MSS clamp, DSCP, DNS over TCP redirect and routing-set rules. With **Skip IPTables/NFTables Setup** on, only the capture rules are checked.

When TUN captures by port, the **Capture Rules** row of **System Diagnostics** compares the rules in the capture chain with the number b4 installed. After the first restore, the **Capture Rules Restored** row and, in either engine mode, the **Rules Restored by the Monitor** row count the restores and show the last one. A count that keeps growing points to another service on the router that rewrites the firewall.

## Rules of the Firewall sub-tab {#firewall-sub-tab-rules}

| Rule | iptables | nftables |
| --- | --- | --- |
| NAT Masquerade | Chain `B4_MASQ` in the `nat` table, jumped from the end of `POSTROUTING` | Table `ip b4_nat` |
| DSCP | Chain `B4_DSCP` in the `mangle` table, jumped from the top of `POSTROUTING`, above the capture jump of b4 | Table `inet b4_dscp` |
| MSS clamping | `TCPMSS` rules at the top of mangle `OUTPUT`, `FORWARD` and `B4_PREROUTING`; in TUN mode at the top of mangle `PREROUTING` instead of `B4_PREROUTING` | Rules at the top of `prerouting`, `output` and `forward` in `inet b4_mangle` |

Masquerading covers IPv4, and IPv6 only with iptables in NFQUEUE mode while **Enable IPv6 Support** is on. Packets b4 sends toward LAN clients keep their source address.

The DSCP jump sits above the capture jump because a packet that b4 inspects leaves `mangle POSTROUTING` at that jump, and a rule below it never sees the packet. When the kernel refuses the DSCP rule with iptables, b4 logs it once and leaves that address family without the value. With nftables, a refused table leaves both families without it. How sets write their own values is described under [DSCP](../sets/routing.md#dscp).

The MSS rules sit above the queue rules of b4 for the same reason: a SYN-ACK, or a SYN of the router itself, that b4 inspects never reaches a rule below them.

With iptables, a device in the **MSS** column that is matched by its MAC address can be matched only on the packets it sends. While the global clamp is off, b4 therefore also sets the smallest such value on every SYN-ACK it forwards from port 443, whichever device it goes to. A device added by hand is matched by its IP address in both directions.

## Expose to internet rules {#expose-to-internet-rules}

The **Expose to internet** switches, described in [Securing the web interface](../settings/security.md#expose-to-internet), add one accept rule per exposed port. The rule goes wherever the firewall of the host can drop the connection, whichever **Firewall Engine** b4 uses for its own rules.

- **iptables.** A chain `B4_EXPOSE` in the `filter` table holds the accept rules, and one jump in `INPUT` leads to it. The jump goes right below the last ban-list rule in `INPUT`, or at the top when there is none, so an address banned there stays banned on the ports of b4. Ban-list rules are jumps to fail2ban `f2b-*` chains, to CrowdSec, sshguard or `ufw-before-input`, and `DROP` or `REJECT` rules that match an ipset of source addresses. IPv4 rules go through `iptables` and IPv6 rules through `ip6tables`, wherever that variant already has a `filter` table.
- **nftables.** An `accept` goes at the top of every filter chain on the input hook in tables that b4 does not own, such as `inet fw4 input` on OpenWrt. Its comment reads like `b4-expose:mtproto`. A chain whose policy is `accept` and whose priority is below `filter` gets no rule; fail2ban, CrowdSec and banIP place their chains there, so the addresses they ban stay banned. In nftables an `accept` ends the path of a packet through one base chain only. A `drop` in any other chain on the hook is still final, so a rule in a table of b4 itself would leave the port closed.

A host with no such chain has nothing that drops the connection, and b4 adds no rule there. A listener bound to one address gets a rule for that address only, a listener on loopback gets none, and a listener that did not start gets none either.

The rules are checked with the other rules of b4, at **Firewall Monitor Interval (seconds)** and on `SIGUSR1`, whatever the packet engine does. A rule is added to an input chain that appeared since the last check. A save removes the rules of the ports it closes before the listeners take the new settings. Turning the switch off, stopping b4 or `b4 --clear-tables` removes the rule. At start, b4 removes rules left behind by a run that ended without cleaning up, unless **Skip IPTables/NFTables Setup** is on.

firewalld 2.2 and later marks its nftables table as owned where Linux 6.9 and nftables 1.1 support it, as on Fedora 42, RHEL 10 and Debian 13. The kernel then refuses changes from other programs. b4 recognises the refusal, tries that table again every 10 minutes instead of at every check, and logs the `firewall-cmd` commands that open the port in firewalld itself. `NftablesTableOwner=no` in `/etc/firewalld/firewalld.conf` turns the ownership off. The rule then sits at the top of the `filter_INPUT` chain of firewalld, above its zones, so an address blocked in a zone can still reach the exposed ports.

The DNS-over-TCP listener and the transparent-proxy listeners of proxy sets and of Telegram over WebSocket have no switch. They exist only as targets of the redirect and diversion rules of b4.
