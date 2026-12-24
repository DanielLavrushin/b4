---
title: Strategy
description: The Strategy tab of the set editor, with a drawing of the packets the set sends and all its TCP and UDP settings.
---

The **Strategy** tab holds the set's DPI bypass: how b4 splits the first packets of a connection, which fake packets it adds and when each packet leaves. [Discovery](../discovery.md) finds a strategy and writes it into a set. The strategy it suggests is the first one to try, and it can be viewed and tuned on this tab.

Two switches at the top choose what the tab shows:

| Switch | What it shows |
| --- | --- |
| **TCP** / **UDP** | The strategy for TCP connections, such as HTTPS, or for UDP, which carries QUIC, games and calls. |
| **Drawing** / **All settings** | The first packets of a connection as a drawing, or every setting as a form. |

[TCP](./tcp/index.md) and [UDP](./udp.md) describe the settings one by one. A path such as **Strategy > TCP > Splitting** means the **Splitting** sub-tab, which is there while **TCP** and **All settings** are chosen.

![The Strategy tab with the drawing of a TCP connection](/img/strategy/20261223152400.png)

## Presets {#presets}

The **Preset** menu, shown for **TCP**, replaces the set's TCP strategy with a ready one. The drawing and the form change at once. The router uses the new strategy after **Save Changes**.

![The open Preset menu](/img/strategy/20261223152500.png)

| Preset | Split | Fake |
| --- | --- | --- |
| **Combo (b4 default)** | **Combo** | **Preset: Google (classic)**, **Past Sequence** |
| **Combo, TCP Check** | **Combo** | **Preset: Google (classic)**, **TCP Check** |
| **Combo, name in pieces** | **Combo** with **SNI Label Split** | **Preset: Google (classic)**, **TCP Check** |
| **Combo, name in pieces, small window** | **Combo** with **SNI Label Split**. The first packets carry a TCP window of 1 byte. | **Preset: Google (classic)**, **TCP Check** |
| **Reversed segments** | **TCP Segmentation**, second piece first | **Preset: Google (classic)**, **TCP Check** |
| **Disorder** | **Disorder** | **Preset: Google (classic)**, **TCP Check** |
| **One-byte fake** | None | **One byte (0x16)**, **TCP Check** |
| **One-byte fake, small window** | None. The first packets carry a TCP window of 1 byte. | **One byte (0x16)**, **TCP Check** |
| **Reversed segments, no fake** | **TCP Segmentation**, second piece first | None |
| **OOB, no fake** | **OOB (Out-of-Band)**, with the byte in the middle of the site name | None |

[Splitting](./tcp/splitting.md) describes the split methods, and [Faking](./tcp/faking.md) the payloads and fake strategies.

A preset returns the other TCP settings, such as **Packet Duplication** and **SYN Fake Packets**, to their defaults. These stay as they are:

- on **General**: **Port Filter**, **RST Injection Protection**, **IP Block Detection**, **MSS Clamping** and **Reuse WSSIZE connection**, and with reuse on, the whole [Real TCP window](./tcp/general.md#wssize) section;
- on **Faking**: **Fake TTL**, which UDP fakes use too;
- the set's UDP settings, targets, DNS and routing.

After a preset is picked, every setting can still be changed. Once the TCP strategy matches no preset, the menu shows **Own settings**. When a preset replaces such settings, **Own settings** brings them back until the editor is closed or, for a new set, until the set is created.

The two presets with a small window are meant for a separate set with video servers such as `googlevideo.com`. The connections of that set carry at most 64 KB per round trip in each direction, see [Real TCP window](./tcp/general.md#wssize). These presets cannot be picked while the set has traffic routing or **Reuse WSSIZE connection** on.

b4 does not check whether a site opens with the picked preset. [Discovery](../discovery.md) tests strategies on a site.

## Reading the drawing {#drawing}

b4 applies the set's settings, unsaved changes included, to a sample connection and draws the first packets that would leave the router. Nothing is sent. Each row is one packet, or several identical ones with a count such as `×6`. The rows are in the order the packets are sent, grouped into stages such as **Handshake** and **ClientHello**.

| Part | What it shows |
| --- | --- |
| Time on the left | When the packet leaves, counted from the first packet of its stage. A line such as `+32.0 ms` between two rows is a pause. |
| First row under **ClientHello** or **QUIC Initial** | The original packet with its fields, the site name and the split points, where b4 cuts it. |
| Filled block | Real data, at its place in the original packet. |
| Dashed outline | A fake packet. |
| Hatched block | Fake bytes that overlap real data, see [Sequence Overlap](./tcp/splitting.md#sequence-overlap). |
| **Server receives** | The pieces the server puts together into the packet, numbered in the order they were sent. Fake packets are not included. |

When the set leaves the packets alone, for example because its traffic goes through a proxy, a note gives the reason.

| Control | What it does |
| --- | --- |
| **Host name** | The site for the sample connection. An empty field takes the first domain under **Manual Domains**, or `www.example.com` if there is none. A note says so when the set does not handle the site. |
| **IP address already known** | Shown for a set that matches by domain and changes the SYN, the first packet of a TCP connection. A SYN carries no site name, so b4 recognises the site only by an IP address it already knows. With the switch off, the SYN goes out as is. |
| **Game datagram** / **STUN request** / **Discord call** | Shown on **UDP** for a set with a **Port Filter**, a [set for calls](./udp.md#protocol-selection) included. The buttons choose the datagram to draw. |
| **Draw again** | Draws another sample, with new random lengths, positions and delays. |

![The drawing of a QUIC connection with fake packets and two fragments](/img/strategy/20261222001700.png)

## Changing settings from the drawing {#panels}

A click on a packet opens a panel with the settings behind it. So does a click on a split point of a TCP connection, or on the name **ClientHello** or **QUIC Initial** next to the original packet. A coloured note is a link to the setting it is about. **+** next to a stage adds something the set does not use yet, such as a fake SYN. **All settings** in the panel leads to the same place in the form.

The drawing updates with every change. The router uses the new settings after **Save Changes**.

![The drawing with the settings of a fake ClientHello open](/img/strategy/20261222001600.png)

These settings do not appear in the drawing. They are under **All settings**:

- on **General**: **Port Filter**, **Empty line before HTTP method**, **IP Block Detection**, **RST Injection Protection**, **MSS Clamping**, and **Segment 2 Delay** when the method is **Combo** or **Disabled**;
- on **Faking**: **Incoming Response Bypass**;
- on **UDP**: **Port Filter** and **Calls**, unless the set has a **Port Filter** or handles only calls.

## Limits of the drawing {#limits}

- The sample connection uses IPv4.
- The sample ClientHello fits into one packet. A browser's ClientHello can be longer and take two.
- Replies from the server and later packets of the connection are not drawn.
- On a router with NAT, Linux puts IP fragments back together, then sends the packet whole or splits it again by its own rules. See [IP fragments and connection tracking](../internals/capture.md#ip-fragments).
- A set that is turned off is drawn as if it were on.
- The drawing does not show whether a site opens. [Discovery](../discovery.md) tests that.
