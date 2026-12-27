---
sidebar_position: 2
title: Applying a community set
description: Turning a published set or group into local sets, keeping them up to date and checking that they work.
---

**Apply** creates a local set from a published one, and **Apply group** the sets of a published [group](#groups). The hub is not changed: the sets are created on this router and start working at once, without a restart. The b4 Companion browser extension [applies a community set](../guides/companion-community.md) to a site that fails on the open page.

## Requirements

- The Community Hub is on, and the set is listed on the **Community** page, see [Finding a community set](./browsing.md).
- A hub answers, when the set has the **needs payload** badge: applying fetches the payload file from it.

## Setup

1. Click **Apply** on the set's card, or in **Details**.
2. Read the message that follows. It names the domains moved out of other sets, if any.
3. When the **Other sets affected** window opens, decide what happens to the sets it lists, see [Other sets affected](#other-sets-affected).
4. Click **Open set** to review the new set in the editor, or **Undo** to delete it.
5. Open the sites the set covers. When one does not open, run the [test](#testing-an-applied-set).

## What applying does {#what-applying-does}

- The set goes through the checks of a [shared set](../sets/sharing.md#what-the-import-checks) pasted into **Import**. Unknown settings are dropped, values this b4 does not accept are replaced by defaults, and unsafe pins and DNS redirects are dropped.
- Payload files are installed and appear under **Settings > Payloads**.
- Geosite and geoip categories missing from this router's databases are named. Without a database, the categories are removed. A set left with no targets is refused, unless it [handles only calls](../sets/udp.md#protocol-selection).
- The set is created enabled, at the top of the **Sets** page, named after the published title.
- Domains the set lists are removed from every other enabled set that listed them. When the set has a **Port Filter**, they stay in those sets too, which keep handling them on the other ports.
- Geosite categories, geoip categories and ASNs stay in the other sets that list them. The new set is first in the list and handles those targets, see [Other sets affected](#other-sets-affected).

**Undo** deletes the new set and returns the domains to the sets they were taken from.

## Other sets affected {#other-sets-affected}

Between sets that list the same target, the one higher in the list handles it, see [Set order](../sets/index.md#set-order). The applied set is first, so it handles every domain, geosite category, geoip category and ASN it shares with an enabled set below it. The **Other sets affected** window opens after applying and names each such set with the targets it lost.

A set that has other targets keeps handling them. When the applied set has a **Port Filter**, a set below it also keeps the shared domains and geosite categories on the other ports b4 captures: 443 and the ports any set lists. DNS queries for them go to the applied set whatever its **Port Filter**, so the DNS settings of the set below no longer apply to them. A set whose every target is also in the applied set, and that is not in use in another way, handles nothing, and the window offers two actions for it:

| Action | Result |
| --- | --- |
| **Disable** | Both sets stay. The local set is switched off and keeps its settings. |
| **Replace** | The applied set takes the local set's place in the list, as in [Updating and reapplying](#updating-and-reapplying). The copy added at the top is deleted. Not offered when an enabled set above the local one could take some of the applied set's targets back, for example because it lists the same geosite category. |

**Close** keeps the sets as they are. **Undo** deletes the applied set and enables the sets disabled in this window again.

A set limited to [source devices](../sets/targets.md#source-devices) or [source IP addresses](../sets/targets.md#source-ips) keeps the traffic of its clients and is not listed. A set that another enabled set uses as its [escalation](../sets/escalation.md) backup stays in use. A set that [routes](../sets/routing.md) its addresses, clamps their MSS or writes a [DSCP value](../sets/routing.md#dscp) stays in use as well: these work by address. The same goes for a set with [**Use collected IPs**](../sets/targets.md#collected-ips) or **Reuse WSSIZE connection** on and for the set chosen as [**Telegram set**](../settings/mtproto.md#telegram-upstream) or for the [**AI Assistant**](../settings/integrations.md#ai-assistant). The window offers no action for such sets.

## Applied and edited {#applied-and-edited}

The local set stays linked to the published one, which allows reports and updates. The card on the Community page shows **Applied**, and the set's card on the **Sets** page shows **Works** and **Broken**, see [Applied sets on the Sets page](./index.md#applied-sets-on-the-sets-page).

Editing the strategy changes the badge to **Applied, edited** and disables **Works** and **Broken**. The set's card on the **Sets** page shows the share icon in their place. The strategy here means the TCP, UDP, fragmentation, fake packet, MSS clamp and DNS redirect settings.

Targets, port filters, pins, the name, routing and device filters are not part of the strategy. A community set can be narrowed to a few domains or sent through a proxy and stays linked and unedited. **Calls** and **Which calls** in the UDP settings are part of the strategy, see [Sets for calls](../sets/udp.md#protocol-selection): changing either changes the badge to **Applied, edited**.

## Updating and reapplying {#updating-and-reapplying}

When the author publishes a new version, the card of an applied set shows **Update to version N**. An edited set on the newest version shows **Reapply**. Both replace the local set with the published version, after a confirmation.

The set keeps its place in the list, its enabled state, its [Discovery addresses](../sets/discovery.md), the watchdog switch, its own [DSCP value](../sets/routing.md#dscp) and its [escalation](../sets/escalation.md) backup. Every other setting comes from the published version, and local edits are lost. The [IP priority](../sets/targets.md#ip-addresses) switch is turned off. A published set carries no source devices or source IP addresses, so a set limited by them loses that limit after the update.

:::warning
Routing to a proxy or an interface and device filters are not part of a publication. **Update to version N** and **Reapply** return them to their defaults, so the set has to be routed again afterwards.
:::

When the published version lists targets the local set did not have, or takes its domains on more ports, the [Other sets affected](#other-sets-affected) window opens for the sets below it, with **Disable** as its only action.

A router keeps running the version it applied until **Update to version N** is clicked. The score on the card belongs to the newest version.

## Applying a group {#groups}

**Apply group** on a [group card](./index.md#group-card) applies every set of a published group at once, each as described under [What applying does](#what-applying-does). The sets go to the top of the **Sets** page as one [group](../sets/index.md#groups) named after the published title, in the published order, with the published escalation links between them. When one set cannot be applied, none of the sets is applied, and the message names that set.

An enabled copy of one of the group's sets that is outside any group is taken over: the published version replaces it inside the group, and local edits to it are lost. The **Apply the group** window names such copies first. A copy that is switched off or in another group stays as it is, and the group gets its own copy.

**Undo**, offered when the apply created every set of the group, deletes them and returns the domains. Sets below that lose targets to the group appear in [Other sets affected](#other-sets-affected), with **Disable** as the only action.

A new version of the group or of one of its sets shows **Update group** on the card, and a local copy with edited sets or escalation links shows **Reapply group**. After a confirmation, both replace each set of the local copy in place, as in [Updating and reapplying](#updating-and-reapplying). The group keeps its local name and place, gains the sets added to it, and lets go of a set it no longer holds, which stays in the list.

A set published only as part of a group is applied and updated only with its group, see [Group card](./index.md#group-card). A copy of it applied earlier on its own keeps working at its version.

## Testing an applied set {#testing-an-applied-set}

**Test** on the card of an applied set fetches one domain twice: through b4 with the set active, and with b4 bypassed. The domain defaults to the one the list was filtered by when the set covers it. For a set found through a subdomain it is that subdomain, otherwise the first domain of the set. Any domain the set covers can be entered. The test sends nothing to the hub.

| Through b4 | Bypassing b4 | Verdict |
| --- | --- | --- |
| OK | OK | Nothing blocks the domain right now, so the set is not needed for it. |
| OK | FAIL | The set does its job. |
| FAIL | OK | The set breaks the domain. |
| FAIL | FAIL | The address may be blocked outright, or the site is down. |

Both fetches use only the IP versions b4 handles. A domain whose only public addresses are of another version is not fetched, and the test reports that instead of a verdict.

## Discovery and the catalogue {#discovery-and-the-catalogue}

[Discovery](../discovery.md) has the option **Try community sets first**, shown while the Community Hub is on and enabled by default. A run with it first syncs the catalogue when the router's copy is older than ten minutes. It then takes up to three sets per site, best rated first, including sets published only inside a listed group. It tests them after the strategies remembered from earlier runs and before the built-in presets.

Community strategies appear in the run as `community-<title>-v<version>`. One that wins is applied like any other Discovery result. The set it creates stays linked to the hub set: it shows as **Applied** on the Community page and accepts reports.

A winning set of a published group also offers **Apply group &lt;group&gt;, N sets**. Its window names the sets of the group the run did not test, which are applied as published.

## When it does not work

When applying fails, the message names the reason. When the set applies but a site does not open, the [test](#testing-an-applied-set) shows whether the set or the site is at fault. A set that breaks the domain gets a **Broken** report, see [Reports and complaints](./feedback.md), and [Discovery](../discovery.md) searches for a strategy on this connection.
