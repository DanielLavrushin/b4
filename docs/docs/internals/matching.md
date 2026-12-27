---
sidebar_position: 50
title: How sets match traffic
description: The order in which b4 matches a connection to a set, how it chooses between sets, and how ASN targets are resolved.
---

b4 decides for each connection which set, if any, takes it. The decision follows a fixed order of checks, prefers the most specific of several matching sets, and uses addresses learned from earlier connections and DNS answers. ASN targets add prefixes that b4 fetches and refreshes itself. What a set targets is set on the [Targets](../sets/targets.md) tab.

## The order of checks

b4 checks each new TCP connection in the order below. A later step can replace the result of an earlier one, and every step also needs the set's port filter to allow the destination port.

```mermaid
flowchart TD
    A["New connection"] --> B["Steps 1-4: a match by address,\nDNS answer, learned address or port"]
    B --> C{"ClientHello names\na server that\na set targets?"}
    C -->|"Yes"| P{"An address match\nwith IP priority ranks\nabove that set?"}
    P -->|"No"| D["The set of that name"]
    P -->|"Yes"| HOLD["The set of the\naddress match"]
    C -->|"No"| E{"Match from steps 1-4,\nand its TLS version\nfilter fits?"}
    E -->|"Yes"| F["That set"]
    E -->|"No"| SKIP["No set:\nthe packet passes unchanged"]
    D --> G{"Is the host\nescalated?"}
    F --> G
    HOLD -->|"only to a backup\non its chain\nor ranked above it"| G
    G -->|"Yes"| H["The backup set"]
    G -->|"No"| OK["Apply the set"]

    style A fill:#4a9eff,color:#fff,stroke:none
    style OK fill:#4caf50,color:#fff,stroke:none
    style SKIP fill:#666,color:#fff,stroke:none
    style H fill:#9c27b0,color:#fff,stroke:none
```

| Step | Check | Result |
| --- | --- | --- |
| 1 | The destination address is in a set's IP addresses, GeoIP categories or ASN prefixes, or in the [collected IPs](../sets/targets.md#collected-ips) of a set with **Use collected IPs** on | Address match |
| 2 | No address match, and the same device resolved one of a set's domains to this address in the last two minutes | DNS match |
| 3 | No DNS match, and the address was learned from a server name match | Learned match. It replaces an address match, apart from one that [IP priority](#ip-priority) holds |
| 4 | Still no match, and a set has a port filter and no destination targets at all | Port match |
| 5 | The ClientHello names a server that a set targets | Name match. It replaces any match above, and b4 learns the address. An address match that [IP priority](#ip-priority) holds takes the connection instead, and b4 learns nothing |
| 6 | A match from steps 1-4 whose [TLS version filter](../sets/targets.md#domains) does not fit the ClientHello | The match is dropped, and the set takes no later packet of the connection once the version is certain: b4 read the whole ClientHello, or its first part already offers TLS 1.3. The set can take packets of the connection again after a change of the sets, after two minutes without a packet from the client, or when the filter of another set does not fit a resent ClientHello either. A ClientHello without a server name keeps the match, and the filter does not limit [packet duplication](../sets/tcp/general.md#packet-duplication) |
| 7 | The host is escalated to a backup set | The backup set takes over, see [Escalation](../sets/escalation.md). A connection that [IP priority](#ip-priority) holds follows only a backup on its set's escalation chain or ranked above its set |

UDP to port 53 is DNS and goes to b4's [DNS handling](../dns.md) instead. A set that routes [UDP by port](../sets/routing.md#udp-by-port) is never matched by its UDP ports here: the firewall hands that UDP to the set's proxy.

b4 does not inspect TCP and UDP, apart from DNS, to private addresses: `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `127.0.0.0/8`, and IPv6 unique local (`fc00::/7`), link-local (`fe80::/10`) and loopback addresses. TCP to such an address is the exception when a set that applies to the device lists the address under **IP Addresses**, or a range inside these private ranges that holds it, and takes the port: b4 then handles the connection as usual. **Match any IP address** does not count as listing it. No set's strategy applies to any other such connection, and it does not show on the Traffic page. b4 does not learn its address from the server name either. Routing and the sets' own DSCP values still apply to these addresses and learn them from DNS answers. A connection from the internet to a server behind a port forward is one of these. A server on the local network with a public IPv4 or IPv6 address is not, and a set that matches its connections from the internet applies its strategy toward that server.

### A ClientHello in two packets {#split-hello}

A browser's ClientHello often does not fit into one packet, and the server name can be in the second one. In NFQUEUE mode b4 delays the first packet until the name arrives, so that the set of the name gets the whole ClientHello.

| The set from steps 1-4 | The first packet |
| --- | --- |
| None | Waits for the name |
| Leaves the ClientHello unchanged: no strategy for it, duplication, routing, blocking, [Escalation](../sets/escalation.md) or [IP Block Detection](../sets/tcp/general.md#ip-block-detection) | Waits for the name |
| Acts on the ClientHello, or the connection leaves by [another route](./capture.md#tunnel-egress) | Goes to that set at once |

b4 delays it only when the second packet can complete the ClientHello and some set with domains acts on it and takes the destination port. The wait is at most 100 ms, or 5 ms for the router's own connections. TUN mode delays nothing.

### QUIC {#quic}

b4 reads the server name in a QUIC Initial whatever the set's **QUIC Matching** setting is. The packet that completes the name goes to the set of that name, as in step 5. A packet without a readable name, such as the first of two Initial packets or any packet after the handshake, and a packet with a name that no set targets go to the first of:

1. the set of the address match, as in step 1;
2. the set of the connection's server name, when that set drops, rejects or blocks QUIC;
3. the set that learned the address, with **QUIC Matching** on **By SNI or matched destination**;
4. a set with a port filter and no destination targets at all.

When there is none, the packet passes unchanged. A block set that takes a packet by its port alone passes it too, unless **QUIC Matching** is on **By SNI or matched destination**. Packets after the handshake of a connection whose start b4 did not see count as other UDP. A set's [TLS version filter](../sets/targets.md#domains) decides only between sets that list the same name, with QUIC counted as TLS 1.3, and does not limit the list above. A dropped or rejected QUIC connection can stay dropped as a whole, see [Dropped QUIC connections](./capture.md#dropped-quic-connections).

## Choosing between sets

Several sets can target the same domain or address. b4 then picks the most specific match, not the first set in the list. The list order decides between matches that are equally specific, and between a domain and a `regexp:` entry.

**Domains.** A domain entry covers the name and its subdomains, and the most specific entry wins: `www.example.com` in one set before `example.com` in another. A `regexp:` entry, typed or from a GeoSite category, is neither more nor less specific than a domain: a set with a matching one ranks equally with the sets that list the most specific domain entry. Among these sets, in list order, b4 takes the first of:

1. a set limited to source devices or [source addresses](#source-ip-eligibility) that include the sender, with fitting TLS and IP version filters;
2. a set without either limit, with fitting version filters;
3. the same two again, with the version filters ignored.

A `regexp:` entry that matches every name comes after all other entries, whatever the position of its set and even when the set is limited to a device. These are `.*` and `.+`, the same with `^` and `$` around them, `(.*)` and `^(.*)$`. **Match any domain** adds `regexp:.*`.

When a set's port filter leaves out the destination port, the next set by these rules takes the connection. The set's entry still counts as the most specific one: with `www.example.com` only in a set for port 53, HTTPS to that site does not go to a set with `example.com`. Port filters do not apply to DNS queries, which go to the first set for the name.

**Addresses.** Among the sets whose IP addresses, GeoIP categories or ASN prefixes cover the destination, a set limited to source devices or source addresses that include the sender comes first, then the longest prefix. The list order breaks ties between prefixes of the same length. In both cases, a set with **All devices except selected** on counts as limited to every device that is not selected.

[Routing](../sets/routing.md) chooses differently, because firewall rules decide it, see [How routing sets work](./routing.md):

| Path | Which set takes the connection |
| --- | --- |
| DPI bypass | By the rules above |
| Routing | Prefix length plays no part. Sets limited to selected devices, source addresses or source interfaces are evaluated before the others, and among sets of the same kind the one higher in the list claims the connection |

A routing set for one service therefore keeps its traffic away from a routing set over a whole network only when it sits above it in the list. A set without routing never takes a connection from a routing set whose addresses cover it, wherever it stands in the list and whatever domains it has. The exception is **Reuse WSSIZE connection**, which routes TCP/443 connections to the set's IP, GeoIP and ASN targets and its collected IPs the same way.

## Learned addresses and DNS answers

When a server name matches a set, b4 remembers the destination address with the name and the set. A connection to that address then takes the same set before its ClientHello arrives, and so does a connection that carries no server name. The entry lasts 10 minutes after its last use. b4 learns a private address this way only over TCP, to an address a set lists under **IP Addresses** as described above. From a connection that [IP priority](#ip-priority) holds, b4 learns nothing.

When a DNS answer for a set's domain passes through b4, it notes the answered addresses for the device that asked. For two minutes, a connection from that device to one of those addresses takes the set when no address target matches. When several sets list the domain, each address goes to the set that [Choosing between sets](#choosing-between-sets) picks for the IP version of that address.

In both cases, on a port that the set's port filter leaves out, the connection goes to the next set for that name.

A set with **Domain-only matching** on neither learns addresses nor uses DNS answers. It matches its domains by the server name alone. While it is the first set for a name, b4 learns no address for that name, even when its port filter leaves the connection to another set. When another set has the address match, as in step 1, the TCP packets after the ClientHello go to that set.

## IP priority {#ip-priority}

**IP priority** is a switch on the [IP Addresses](../sets/targets.md#ip-addresses) sub-tab. It keeps a connection to one of the set's addresses with the set, even when a set lower in the list matches the connection by name. A match by name here is the server name in a ClientHello, the name in a QUIC Initial, or an address learned from an earlier connection's server name. The set's addresses are its IP addresses, GeoIP categories and ASN prefixes, and the collected IPs while **Use collected IPs** is on. The switch applies on save, without a restart. In this section, a set limited to [source IP addresses](#source-ip-eligibility) counts as limited to source devices.

### When the set holds a connection

The set holds a connection when every condition below is met. Otherwise b4 matches the connection as without the switch.

| Condition | Detail |
| --- | --- |
| The set wins the address match | As under [Choosing between sets](#choosing-between-sets): a set limited to source devices that include the sender first, then the longest prefix, then the list order. When a narrower range of a set with the switch off covers the address, that set wins, and nothing is held |
| Not through a catch-all | `0.0.0.0/0` and `::/0`, which **Match any IP address** adds, never count |
| The set ranks above the set of the name | A set limited to source devices that include the sender ranks before every set without source devices, wherever it sits in the list. Among sets of the same kind, the one higher in the list ranks first. A set without source devices holds nothing against a set higher in the list, or against one limited to the sender's device |
| No TLS version filter | On a set whose **TLS Version Filter** is not **Any**, the switch has no effect, and the sub-tab hides it. Over MCP, a write that combines the switch with `targets.tls` is saved, and the answer says the switch has no effect |
| The filters fit | The set's port filter for TCP or UDP takes the destination port, and its **IP Version Filter** fits the connection |

### One verdict per connection

A held TCP connection goes to the set with every packet, from the SYN on, retransmitted ClientHellos included. A held QUIC flow keeps its Initial and its later datagrams on the set. On the [Traffic](../connections.md) page, a held connection shows its domain and no set matched by domain. A held QUIC flow shows its domain only on the Initial. The set matched by IP is the set that handles it: this set, or the backup it follows.

Packets that carry no name yet are the exception when the address was learned for this set or for a set that ranks above it. The SYN then takes that set, as without the switch. So does the first part of a ClientHello split before the server name, unless it [waits for the name](#split-hello). When the learned site is escalated, they take its backup. From the part that carries the name on, the hold applies.

A [block set](../sets/blocking.md) lower in the list that matches the server name does not block a held connection. b4 still blocks the lookups of its names.

### What b4 learns

While the set holds a connection, b4 learns nothing from its server name for the set of the name.

Routing and the sets' own [DSCP values](./dscp.md) go by destination address in the firewall, without a name. A set lower in the list does not learn this set's addresses into its routing or DSCP entries: not from DNS answers, b4's own lookups, server names or escalation. The address match decides as above, among the sets without source devices, and this set's port filter plays no part.

| Set | Learns this set's addresses |
| --- | --- |
| A set lower in the list, without source devices | No |
| A set on this set's escalation chain, from its **Escalate to set** up to the first disabled set | Yes, so that an escalation of this set's sites can route them |
| A set limited to source devices | Yes |
| A set higher in the list | Yes |

A set with the switch on does not stop learning when it is limited to source devices, or when it is a block set limited to source interfaces. Static targets, the addresses, ranges, GeoIP categories and ASNs a set lists, are never affected.

Turning the switch on does not remove what sets lower in the list learned before. Those addresses stay in their routing and DSCP entries until their lifetime ends or b4 restarts. The lifetimes are listed in [How a set collects addresses](./routing.md#collecting-addresses) and [Which packets get the value](./dscp.md#dscp-addresses).

### Escalation

[Escalation](../sets/escalation.md) works per site. From the ClientHello on, a held connection follows an escalation of the site it names only to a backup on this set's escalation chain, or to one that ranks above this set. An escalation of that site to any other backup leaves the connection with this set.

When a held connection fails, b4 escalates its site to this set's backup, if the set has one. Connections to that site on other addresses then move to that backup as well. The backup learns the site's addresses into its routing and DSCP entries. These go by address and apply to every connection to those addresses.

Between sets without source devices, a backup below this set and off its chain never learns this set's addresses for its routing or DSCP value. That holds even when the escalation comes from a set that ranks above this set, or from a connection on a port that this set's port filter leaves out. b4 still hands such connections to that backup, without its routing and DSCP value. When the backup has targets of its own and routes through a proxy or a tunnel interface that is up, b4 leaves such TCP connections alone. They then get no strategy at all. Backups of the sets that rank above this set are best placed above it or on its escalation chain, when they route traffic or carry a DSCP value. A backup placed there also takes this set's held connections when their site escalates to it.

### Copies

A [shared set](../sets/sharing.md) never carries the switch, and the JSON of the **Import/Export** tab leaves it out.

| Copy | The switch |
| --- | --- |
| **Duplicate** on the **Sets** page | Off. The copy goes right after its source |
| A duplicate made by an AI assistant over [MCP](../settings/mcp.md) | Off. The answer warns when the copy lands above a source whose switch is in effect |
| A set from the Community Hub, new or replacing a local set | Off |
| A shared set pasted on the **Import/Export** tab, into a new or an existing set | Off |
| A plain JSON pasted on the **Import/Export** tab | The set keeps its own value |

A copy moved above its source wins the address match with the switch off. The source then holds nothing until the copy moves below it again, or until the copy has the switch turned on and holds instead.

## What happens on a match

For a TCP connection that a set takes, b4 holds the packet and sends a modified version instead, with the techniques turned on in the set's [TCP settings](../sets/tcp/index.md): SACK removal, ClientHello mutation, desync packets, window manipulation, fake packets and splitting. [Packet duplication](../sets/tcp/general.md#packet-duplication) replaces all of them for a connection the set takes before its ClientHello, by address, DNS answer, learned address or port. The [real TCP window rewrite](#wssize) starts earlier, at the SYN. For UDP, the set's [action mode](../sets/udp.md#how-to-handle-matched-traffic) decides. A set that routes through a tunnel interface that is up leaves the packets alone, except that **Drop** and **Reject** for UDP still apply. A set that routes through a proxy leaves alone what the proxy carries. While its **Route UDP through upstream** is off, b4 refuses the set's QUIC, and the action mode decides for the rest of its UDP. b4 also leaves alone TCP to port 443, other than its own connections, for a set with **Reuse WSSIZE connection** in effect, while the set counts as diverted and its **IP Version Filter** allows the packet's address family; see [Reuse WSSIZE connection](../guides/marks.md#reuse-wssize-connection). A packet that no set takes passes unchanged.

## ASN targets {#asn-targets}

### Where the prefixes come from

b4 fetches the prefixes itself from [RIPEstat](https://stat.ripe.net/), the RIPE NCC data service: the prefixes the ASN originates as seen by the RIS route collectors, without announcements that only a few collectors see. Private, reserved and documentation ranges and default routes are dropped, a prefix inside a wider one is dropped, and two adjacent halves of a larger prefix are merged into it. The browser never contacts RIPEstat.

The result is kept in `asn_cache.json` in the directory of the configuration file. Every set that names the ASN and every browser share the file, and the ASN labels on the [Traffic](../connections.md) page come from it. A file that is not valid JSON at start is moved aside to `asn_cache.json.corrupt`, and the ASNs the sets reference are fetched again.

### Refresh

| Event | What happens |
| --- | --- |
| b4 starts | `asn_cache.json` loads without a network request, and the sets use its prefixes however old they are. After a reboot without internet access, the sets keep matching the last known prefixes |
| Right after start, then every hour | A background check fetches each ASN that any set references, enabled or not, whose entry is missing or older than 20 hours. ASNs are fetched one at a time |
| A set gains an ASN without prefixes | The check runs at once |
| A fetch fails | The last good copy stays in use. The next attempt follows after 30 seconds, and the wait doubles with each further failure, up to one hour |
| The prefixes change | Every set that references the ASN is expanded again, and the firewall rules are refreshed |

An answer without prefixes is refused. An answer that covers less than half the address space known before, counted in IPv4 addresses or in IPv6 /64 networks, is held back. It is taken only after three fetches in a row, an hour apart, return the same shrink. Until then the previous list stays in use, so a gap in the RIPEstat data does not empty a set. **Refresh from RIPEstat** in the set editor follows the same rule: it keeps the previous list and reports the shrink, and only the background check can accept it.

### Before the first fetch

An ASN without cached prefixes contributes no addresses, and the set does not match that network's traffic until the first fetch succeeds. The set editor and the set card show it as unresolved. A set whose domains, addresses, categories and ASNs all resolve to nothing matches nothing: it does not act on every connection to its ports, its MSS clamp is not installed, and its routing rules appear once a target resolves.

### How the prefixes join a set

The prefixes join the set's address list after the GeoIP categories and before the addresses entered by hand. The set's **IP Version Filter** applies to them strictly: with **IPv4** only the IPv4 prefixes are loaded, with **IPv6** only the IPv6 ones.

From there an ASN behaves like the same prefixes entered as IP addresses: the DPI bypass, routing, blocking, packet duplication and the MSS clamp all use them, and an ASN counts as an IP target for the scope of the [MSS clamp](../sets/tcp/general.md#mss-clamping). A set with ASN targets and no domains cannot be kept working by the [watchdog](../watchdog.md), which confirms the set that handles a site by its host name.

### Size

No size limit is enforced. A large network expands into thousands of prefixes. Each prefix is an element of the firewall sets that routing, packet duplication and the MSS clamp build, and an entry in b4's address matcher. On a small router this costs memory and load time. The **Networks (ASN)** panel on **IP Addresses** warns above 2,000 prefixes or 16,777,216 IPv4 addresses.

## Early window rewriting {#wssize}

[Real TCP window (wssize)](../sets/tcp/general.md#wssize) changes a connection from its first packet, so its set is the one that steps 1-4 above give for the SYN. When the host of a DNS or learned match is escalated, that is its backup set, as in step 7. A name match in step 5 comes too late to start the rewrite, and the first connection to a domain whose address b4 has not seen passes unchanged.

A connection that started with one set's rewrite keeps it up to the stop, also when step 5 moves the connection to another set or step 6 drops the match. The set's **TLS Version Filter** plays no part in the rewrite. [Real TCP window rewriting](./wssize.md) describes the packets and the limits.

## Source IP addresses {#source-ip-eligibility}

A set with [source IP addresses](../sets/targets.md#source-ips) takes a packet only when its source address falls in one of the entries. b4 compares the address the packet carries when it reaches b4, so a router or NAT in between that replaces the client's address hides the client. [Device Filtering](../settings/core.md#device-filtering) still decides first which devices get DPI bypass at all.

- **Devices.** The addresses and the set's source devices both have to admit the client. With **All devices except selected** on, the selected devices stay out even inside the listed networks.
- **Priority.** The set ranks with sets limited to source devices, as in [Choosing between sets](#choosing-between-sets). A narrower network gives no priority over a wider one in another set; the list order decides between them. A set chosen by its port alone goes by the list order, without that rank.
- **Version filters.** When the address does not fit, the fallback that ignores the TLS and IP version filters does not take the set either.
- **Learned addresses.** Addresses learned from DNS answers and names, and the per-connection decisions b4 keeps, apply only to clients inside the list.
- **No client address.** A lookup that has none never picks such a set: a watchdog check, or the built-in SOCKS5 server choosing a proxy set. The web interface still names it as the set a domain or address belongs to, as it does for a set limited to devices.
- **The router's own traffic.** A routing set with source addresses never routes, proxies or blocks traffic the router sends, as a set with source interfaces does not. For DPI bypass, b4 compares the source address of the router's own connections like any other.
- **Domain overlap warning.** The log warns about a domain listed in several enabled sets, except when the ranges of the sets limited to source addresses do not overlap one another and the domain is listed by at most one other set, which is not limited to selected devices.

Under the **TUN interface** engine, forwarded packets reach b4 with the router's own address. b4 recovers the client's IPv4 address from `/proc/net/nf_conntrack`; IPv6 clients and a kernel without that file leave the client unknown. Without the file, the log names every enabled set limited to source addresses or source devices, since none of them matches a forwarded client. The firewall rules of a routing set with source addresses are listed under [Source IP addresses](../guides/marks.md#source-ip-guards).
