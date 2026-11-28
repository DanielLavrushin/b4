---
sidebar_position: 7
title: Sharing a set
description: Handing a set to another b4 user as a shared set, and what the import on the other router checks.
---

A shared set is a set in a form that can be handed to another b4 user. It is one JSON document with the strategy, the targets and the payload files the set uses, and nothing tied to the router it came from. The same form is what b4 sends to the [Community Hub](../community/publishing.md) when a set is published.

**Export** in a set's menu copies a set with its routing, see [Export](./index.md#export). It suits moving a set between one's own routers. **Import** on the **Sets** page takes both forms and tells them apart.

## Requirements

- On the router the set comes from, the Community Hub is on, see [Switching it on](../community/index.md#switching-it-on). Without it, a set has no **Share**.
- The set is saved. A shared set is built from the saved version.
- The router that imports the set needs no hub.

## Setup

On the router the set comes from:

1. On the **Sets** page, click the share icon **Share with other b4 users** at the top of the set's card, or **Share** in the set's menu. A dialog of the same name opens.
2. Click **Prepare shared set**.
3. Read **Check before sharing** and **Left out of the shared set**, and correct the set where needed.
4. Click **Copy** or **Download**, and pass the JSON on.

![The Share with other b4 users dialog of a set, with publishing above and the shared set below](/img/community/20261128190200.png)

The upper part of the dialog publishes the set to the Community Hub with an optional **Description**, see [Publishing a set](../community/publishing.md). A moderator approves a published set before other users see it. For an unchanged community set, the upper part shows **Linked to community set ..., nothing to publish.** instead, and the set's card has no share icon: **Share** is in its menu only.

A group has no shared set of its own. **Share** on a group's header publishes the whole group to the hub, see [Publishing a group](../community/publishing.md#groups). **Export group** in the group's menu exports the group with its routing, for one's own routers.

On the router that receives the shared set:

1. Open **Sets** and click **Import**.
2. Paste the JSON into **What to import**, or click **Open file** and choose the downloaded file. The line under the field names the shared set.
3. Click **Import 1 set**.
4. Read the warning that lists the changes the import made, if there is one, and check the set's tabs.

The set is saved and enabled at once, at the top of the list, see [Importing sets](./import.md#from-b4).

## What leaves the router {#what-leaves-the-router}

A shared set is built from a list of allowed settings. **Left out of the shared set** names each dropped setting the set had changed, with the reason.

Carried:

- the TCP, UDP, fragmentation and fake packet settings, with port filters;
- the targets: domains, addresses, geosite and geoip category names, ASNs, the TLS and IP version filters;
- the DNS redirect, with its first resolver when that is a DoH URL without a personal path, a query or a login, and pins for the set's own domains;
- the MSS clamp;
- block mode, since a block set carries nothing private.

Left out:

- routing to an interface, a proxy or the Telegram bridge, with the proxy's address and credentials;
- device filters and escalation;
- every resolver of the set except a DoH URL in first place, and IP block detection;
- [Reuse WSSIZE connection](./tcp/general.md#warm-connection) and its warm validity;
- the [Discovery addresses](./discovery.md), the watchdog switch, the [IP priority](./targets.md#ip-addresses) and [Use collected IPs](./targets.md#collected-ips) switches and the set's own [DSCP value](./routing.md#dscp);
- the set's id, its group and its enabled state, which the list does not mention.

ASNs travel as numbers. The router that imports the set fetches their address ranges itself.

Entries that look private to the sharing network are reported under **Check before sharing**, not removed: a domain with a single label such as `nas`, an IP address in the domain list, a name ending in a local suffix such as `.lan`, `.local` or `.home`, and a private address among the IP targets. They mean nothing on another network and are worth deleting before the set is passed on.

## Payload files {#payload-files}

A set whose fake packets use a payload file from **Settings > Payloads** carries that file inside the shared set, so the importing router sends the same fake packets. A file is carried only when it parses as a TLS ClientHello with a server name, or as a QUIC Initial with a readable ClientHello, and only up to 16 KB. When the file is missing on the sharing router, the set is shared without it, and both sides use the built-in payload.

On import, the payload appears in [Settings > Payloads](../settings/payloads.md), named after its server name and marked **Imported with a set**. An existing payload with the same name and other contents is never overwritten: the new one gets a short hash suffix after the name.

## What the import checks {#what-the-import-checks}

The import runs on the router. **Import** on the **Sets** page lists every change in a warning after the import. The **Import/Export** tab of the set editor, which loads a shared set into an open set, lists them under **Notes from the import**.

- A shared set in a newer format is refused. Settings this b4 does not know are dropped, and values it does not accept are replaced by defaults.
- The b4 version the set needs is compared with the running one.
- A shared set edited after it was prepared is reported.
- Each payload file must match its hash.
- Geosite and geoip categories missing from this router's databases are named. A category name means what the local database says, which can differ between the sources under **Settings > Geodat Settings**.
- ASNs whose address ranges this router has not fetched yet are named. They match nothing until b4 fetches them, which starts once the set is saved.
- A pin for a domain the set does not target, or for a private address, is dropped. The remaining pins are listed, to be checked on the **DNS & Routing** tab.
- A DNS redirect to a DoH resolver outside the known public list is dropped, and so is a resolver whose address holds a personal path, a query or a login. A DNS redirect left with no resolver is reported.

Settings a shared set leaves out are removed even when the JSON was edited by hand to include them. A shared set loaded into an existing set in the editor keeps that set's own DSCP value, and turns its **IP priority**, **Use collected IPs** and **Reuse WSSIZE connection** switches off. A DSCP value that was not applied to the set before the import is switched off, and the notes say so.

## Checking the result

The imported set appears at the top of the **Sets** page, under the name of the shared set. A shared set made from a community set stays linked to it. With the Community Hub on, **Open in Community** in the set's menu opens that set on the **Community** page.

## When it does not work

**This starts like JSON but is not valid JSON** under **What to import** means the pasted text is incomplete or changed. A shared set that cannot be imported, such as one in the format of a newer b4, gets a message with the reason.

Command lines from byedpi and zapret are imported through the same field, see [Importing from zapret or byedpi](./import.md#from-zapret-or-byedpi).
