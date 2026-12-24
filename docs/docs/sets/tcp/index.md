---
sidebar_position: 2
title: TCP
description: The TCP settings of a set's strategy, on the General, Splitting and Faking sub-tabs.
---

With **TCP** and **All settings** chosen, the [Strategy](../strategy.md) tab shows the set's bypass settings for TCP connections, such as HTTPS. They are on three sub-tabs:

| Sub-tab | What it holds |
| --- | --- |
| [General](./general.md) | The segment delay and port filter, the [real TCP window](./general.md#wssize), packet duplication, IP block detection, [RST injection protection](./rst-protection.md) and MSS clamping. |
| [Splitting](./splitting.md) | How b4 splits the first data packet of a connection, the TLS ClientHello. |
| [Faking](./faking.md) | Fake packets that DPI reads and the server discards, and changes to the real ClientHello. |

[Discovery](../../discovery.md) tests strategies against a blocked site and writes the values that work into a set. The strategy it suggests is the first one to try, and manual changes on these sub-tabs are for tuning it. The [**Preset**](../strategy.md#presets) menu fills in the sub-tabs with a ready strategy.

On the [DNS & Routing](../routing.md) tab, a set's traffic can be sent through a proxy, or through a tunnel interface that is up. Splitting, faking, packet duplication and IP block detection then do not apply.
