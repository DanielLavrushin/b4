---
sidebar_position: 3
title: UDP
description: The UDP settings of a set's strategy, which decide the UDP and QUIC traffic the set matches and what b4 does with it.
---

With **UDP** and **All settings** chosen, the [Strategy](./strategy.md) tab shows which UDP traffic the set matches, QUIC above all, and what b4 does with it. Most often these settings are used to refuse QUIC, so that the browser falls back to TCP, where the set's [TCP](./tcp/index.md) strategy applies.

## Blocking QUIC

| Field | What it does | Default |
| --- | --- | --- |
| **Block QUIC (force TCP)** | Answers QUIC to the set's targets and to addresses learned for its domains with ICMP port unreachable. It sets **QUIC Matching** to **By SNI or matched destination** and **Action Mode** to **Reject**. | Off |

QUIC carries HTTP/3 for YouTube, Google, Discord and other sites. b4 cannot desync its handshake the way it does with TLS over TCP: only decoys and a fragmented Initial packet are left, and both are weak. When a provider silently drops UDP to port 443, a video stalls without an error, and nothing tells the browser to stop trying QUIC. Browsers also remember that a host offered HTTP/3 and keep trying QUIC with it. A refusal from the router makes the browser switch to TCP at once.

On a set sent through an [Upstream SOCKS5 proxy](./routing.md#upstream-socks5-proxy) with **Route UDP through upstream** on, the switch refuses only the set's QUIC, and the rest of its UDP goes through the proxy. The other UDP settings do not apply to what goes through the proxy.

## What UDP Traffic to Match

| Field | What it does | Default |
| --- | --- | --- |
| **QUIC Matching** | **By SNI** takes QUIC whose ClientHello names one of the set's domains, which is also how b4 learns the addresses of those domains. **By SNI or matched destination** also takes QUIC to an address learned for those domains, when it carries no server name or a name no set lists. With either choice, the set takes QUIC to its IP targets as well, see [QUIC](../internals/matching.md#quic). | **By SNI** |
| **Port Filter** | UDP ports to match, such as `5000-6000,8000`, for VoIP, games and other UDP applications. It also limits the rest of the set: a set with `8443` here does not act on UDP port 443. Empty matches any port, except the ports that only a [set for calls](#protocol-selection) lists. On a set that routes [UDP by port](./routing.md#udp-by-port), these are the ports that go through the proxy. | Empty |
| **Calls** | How the set treats calls, see the table below. | **Pass call setup** |
| **Which calls** | Shown with **Handle only calls**: the calls the set takes, see [Sets for calls](#protocol-selection). | **Discord app and browsers** |

| Calls | What happens |
| --- | --- |
| **Pass call setup** | STUN requests, which start calls in browsers and apps, and the Discord app's voice packets pass unchanged. The set's **Action Mode** still applies to the rest of a call, such as browser audio and video. |
| **Handle only calls** | The set takes no targets and acts only on calls, see [Sets for calls](#protocol-selection). A set with targets cannot choose it. |
| **Handle like other UDP** | STUN requests and the Discord app's voice packets get the set's action like the rest of its UDP. With **Drop** or **Reject**, the set blocks calls too. |

A set with only a **Port Filter** takes QUIC on its ports that no other set's addresses cover. As a [block set](./blocking.md), it blocks that QUIC only with **By SNI or matched destination**. With **By SNI** and no domains, GeoSite categories, IP targets or **Port Filter**, the set takes no QUIC by itself, and the tab shows a warning unless **Action Mode** is **Off**. UDP to port 53 is DNS and goes to b4's [DNS handling](../dns.md) instead.

A set that routes [UDP by port](./routing.md#udp-by-port) through an upstream proxy shows only **Port Filter** here: the other settings do not apply to UDP that goes through the proxy. A [set for calls](#protocol-selection) does not route by port.

### Sets for calls {#protocol-selection}

With **Calls** on **Handle only calls**, the set applies its **Action Mode**, such as fakes, only to the packet that opens each call on the ports in its **Port Filter**, whatever the address. **Which calls** decides which calls it takes:

| Which calls | The set takes |
| --- | --- |
| **Discord app and browsers** | Calls in the Discord app, in browsers and in other apps that start calls with STUN. |
| **Discord app** | Calls and voice channels in the Discord app. |
| **Browsers** | Calls in browsers, Discord in a browser included, and in other apps that start calls with STUN. |

The rest of a call the set takes belongs to the set: its later packets pass untouched, or are blocked when the set blocks. Fakes go only before the packet that opens the call. Every other packet on those ports is left to the other sets, or passes untouched. A set with an empty UDP **Port Filter** leaves those ports alone. A call the set takes belongs to it even when another set matches its destination address, such as a GeoIP set that covers the same servers. The same holds when that address belongs to a domain another set handles.

A set for calls has three requirements. When it breaks one, b4 refuses to save it, and a warning on the tab names the cause.

- No targets: no domains, IPs, GeoSite or GeoIP categories, no ASNs and [Use collected IPs](./targets.md#collected-ips) off. Source devices and source IP addresses are allowed.
- A UDP **Port Filter** with the ports the calls arrive on. While it is empty, the warning offers **Use Discord ports**, which enters `19294-19344,50000-50100`.
- An empty **Port Filter** in the [TCP settings](./tcp/general.md). Without targets, a TCP port filter would make the set act on every TCP connection on those ports. A warning is shown there too.

While **Handle only calls** is chosen, the tab hides **Blocking QUIC**, **QUIC Matching** and **Fragment Order**. With **Action Mode** on **Drop** or **Reject**, or with **Block (blackhole)** routing on the [DNS & Routing](./routing.md) tab, the set blocks the packet that opens each call, and a warning says so. The **IP Version Filter** on the [Targets](./targets.md) tab limits such a set as well.

Choosing **Handle only calls** changes **Fake Packet Payload** from **(default: STUN for QUIC, else zeros)** or **(auto: QUIC Initial)** to **(auto: STUN request)**, and any other payload stays. On some networks zero-filled fakes cut Discord calls short. Leaving **Handle only calls** in the same edit restores the previous payload. When a set without targets leaves **Handle only calls** and keeps its UDP **Port Filter**, it acts on all UDP on those ports, and a hint on the tab says so. A set that routes [UDP by port](./routing.md#udp-by-port) sends that UDP through the proxy instead. [Discord voice calls](../guides/discord-voice.md) sets up such a set step by step.

## How to Handle Matched Traffic

| Field | What it does | Default |
| --- | --- | --- |
| **Action Mode** | What b4 does with the UDP the set matched, see the table below. | **Fake & Fragment** |

| Mode | What happens |
| --- | --- |
| **Off** | Matched UDP passes unchanged. b4 still reads the QUIC ClientHello, so a set with domains keeps learning their addresses, for example for routing. |
| **Fake & Fragment** | Decoy packets go before the real one, and the Initial packet is fragmented. Weak against QUIC. |
| **Drop** | The packet is dropped without an answer, and for QUIC so is the rest of its connection. The client falls back to TCP once it stops waiting, usually after several seconds. |
| **Reject** | The packet is dropped, and for QUIC so is the rest of its connection. An ICMP port unreachable goes back to the client, which switches to TCP at once. The recommended way to refuse QUIC. |
| **Coalesce QUIC Initial** | Sends the handshake packet that carries the server name behind a padding packet in the same datagram. Inspection that reads only the first packet of a datagram no longer sees the name. Three fake STUN requests go out ahead of that datagram, at the set's **Fake TTL** from [Strategy > TCP > Faking](./tcp/faking.md). Without them, on some networks sites on Cloudflare and other CDNs hang over HTTP/3. The rest of the connection goes out untouched, and the handshake itself is unchanged. |

When the set blocks its traffic on the [DNS & Routing](./routing.md) tab, the block action applies instead of the action mode. In a set with IP block detection and **Cache Blocked IPs** on, QUIC to a [banned address](./tcp/general.md#banned-addresses) is refused whatever the action mode.

Whether the rest of a dropped QUIC connection is dropped too depends on the router. [System Info](../settings/system.md#system-info) shows it under **Kernel Capabilities** in the row **QUIC drop holds for the whole connection**. Where the row reads **unavailable**, only the first packets of the connection are dropped, and the row shows what the router lacks. [Dropped QUIC connections](../internals/capture.md#dropped-quic-connections) describes the cases.

The UDP settings apply to IPv6 only while **Enable IPv6 Support** is on under [Settings > Core](../settings/core.md#protocols). With it off, b4 sees no IPv6 packets, and QUIC to IPv6 addresses passes unchanged.

## Fake & Fragment settings {#fake-settings}

Shown in **Fake & Fragment** mode, the last three under **Advanced**.

| Field | What it does | Default |
| --- | --- | --- |
| **Fake Packet Count** | How many fakes go before the real packet, 1 to 20. | `6` |
| **Fake Packet Size** | The payload size of each fake, 32 to 1472 bytes. Over IPv6 a fake carries at most 1452 bytes. | `64` |
| **Fake Packet Payload** | What the fakes carry: **(default: STUN for QUIC, else zeros)** for a fresh STUN request before a QUIC packet and zeros before other UDP, **(auto: QUIC Initial)** for a fresh random QUIC Initial in each fake, **(auto: STUN request)** for a fresh STUN request in each fake, **QUIC preset 1**, **QUIC preset 2**, or a payload from [Settings > Payloads](../settings/payloads.md). Presets and payload files are cut or padded with zeros to **Fake Packet Size**, **(auto: STUN request)** is padded with random bytes, and 1200 bytes suits **(auto: QUIC Initial)**. | **(default: STUN for QUIC, else zeros)** |
| **Evasion Technique** | How the fakes are made unusable to the server. UDP fakes always use the set's **Fake TTL** from [Strategy > TCP > Faking](./tcp/faking.md): **None** sends them without extra corruption, **TTL** is the same as **None**, **Checksum** also breaks the UDP checksum. | **None** |
| **Segment 2 Delay** | The pause after each fake and between the fragments of the Initial packet, 0 to 1000 ms. With a range, b4 picks a random value for each packet. | `0` |
| **Fragment Order** | Which fragment of the Initial packet goes first: **Start first** sends the one with the start of the packet, **End first** the one with its end. | **Start first** |

On a router with NAT, **Fragment Order** has no effect: Linux puts the two fragments back together, then sends the packet whole or splits it again by its own rules. The start of the packet goes out first, with no pause between the fragments. See [IP fragments and connection tracking](../internals/capture.md#ip-fragments).

When **Fake Packet Payload** is **QUIC preset 1**, **QUIC preset 2** or a payload file, and **Fake Packet Size** is smaller than it, a note on the tab says how many of its bytes go out. **Use the file size** sets **Fake Packet Size** to the size of the payload. A payload over 1472 bytes does not fit one fake: the note says so, and its button sets the largest size, 1472 bytes. [Built In](../settings/payloads.md#built-in) lists the sizes of the presets.

![The UDP settings in Fake & Fragment mode, with a note that only 64 of 1200 bytes go out](/img/udp/20261221145529.png)

A payload file the set names that is gone from the router stays selected, with (file missing) after its name, and an empty one with (file empty); the fakes carry the default payload until another one is picked. A file that is on the router but not in the payload list gets (not in the list), and the fakes carry it.
