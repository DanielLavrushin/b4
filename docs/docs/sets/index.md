---
sidebar_position: 6
title: Sets
description: The list of sets and set groups, the set card, the table view, export and the tabs of the set editor.
---

A set ties a list of targets, such as domains, addresses or networks, to what b4 does with their traffic: a DPI bypass strategy, a route through another interface or a proxy, or a block. The **Sets** page lists the sets, keeps related sets together in groups and opens the set editor.

Guides that start here: [Unblocking a site](../guides/unblock.md), [Adding sites to a set](../guides/add-sites.md), [Blocking ads and sites](./blocking.md), [Importing sets](./import.md), [Sharing a set](./sharing.md) and [Publishing a set or a group](../community/publishing.md).

![The Sets page with a set group, standalone sets and a community set](/img/index/20261222003800.png)

## Toolbar

| Control | What it does |
| --- | --- |
| **Enable All** / **Disable All** | Turns every set on or off at once. |
| **Search sets...** | Shows only the sets whose name, group, domains, GeoSite categories or ASNs contain the text. |
| **Cards** / **Table** | Shows the list as cards or as a table, see [Table view](#table-view). The browser remembers the choice. |
| **Select** | Selects several sets. **Select All** marks every set shown, and **Deselect All** clears the marks. **Group** puts the selected sets into a group, see [Groups](#groups). **Delete** removes the selected sets after a confirmation, and **Cancel** leaves the selection. |
| **Import** | Adds sets from one field: a set, several sets, a group or a shared set from b4, or a zapret or byedpi command line, see [Importing sets](./import.md). |
| **Create Set** | Opens the editor for a new set. The set starts with b4's defaults, or with the values under [Settings > Core > Other](../settings/core.md#new-sets). |

## Set order

The handle at the top left of a card, or at the start of a row in the [table view](#table-view), drags the set to another position, and the handle on a group's header drags the whole group. When several sets could match the same traffic, b4 picks the most specific match, not the first set in the list. The order decides between matches that are equally specific, and between a domain and a `regexp:` entry. For a match by domain, a set whose **Port Filter** leaves out the port of the connection is passed over. A set with [**Match any domain**](./targets.md#domains) on gets only the domains that no other set takes. Among sets with the same domain entry, a set limited to source devices or source IP addresses comes first. Among sets that cover the same address, it comes first too, whatever the length of the range.

Between a set with the domain and a set with the address, neither the order nor source devices or source IP addresses give priority. The packet with the server name goes to the set with the domain. The rest of a TCP connection follows it, unless that set has [Domain-only matching](./targets.md#domains) on. QUIC packets without a server name go to the set with the address. A set with the address keeps its TCP connections when it has [Packet Duplication](./tcp/general.md#packet-duplication) on and b4 has not learned the address for the set with the domain.

The order also matters for a set with [IP priority](./targets.md#ip-addresses) on. Connections to its addresses stay with it even when a set lower in the list matches the domain.

Routing is the exception: it goes by address alone, before the domain is known. A set with [Traffic Routing](./routing.md) takes the connections to its addresses even when a set without routing has the domain, wherever the two stand in the list. Between routing sets, the length of the range plays no part: sets limited to source devices, source IP addresses or source interfaces come first, and among sets of the same kind the one higher in the list wins.

[How sets match traffic](../internals/matching.md) describes the full order of checks.

### Moving a domain between sets {#moving-domains}

When **Discovery**, the **DPI Detector** or the [browser extension](../guides/companion.md) adds a site to a set, b4 removes its domain from the other enabled sets that list it. An [imported command line](./import.md) does the same with the domains of its sets.

When the set that gets the domain has a **Port Filter**, the domain can stay in the other sets too, and the [set order](#set-order) decides which set takes a connection. The domain leaves another set only when that set is higher in the list and the filter covers every port b4 captures for it. A set with [Traffic Routing](./routing.md) handles every port, so it keeps the domain.

## Groups {#groups}

A group keeps related sets together, such as the sets for one service. The sets of a group stand next to each other on one band under the group's header. Each of them keeps its own number, targets and strategy, and the [set order](#set-order) applies to them as to any set.

A set joins a group:

- **Select**, then the sets, then **Group**. The dialog takes the name of an existing group or of a new one. **Remove from group** there takes the selected sets out of their groups.
- **Add to group** or **Move to group** with the group's name, or **New group...**, in the set's menu.
- Dragging the set into a group's band. Dragging it out of the band takes it out of the group.

Grouping moves the sets to the place of the group's first set and keeps their order. **Apply group** on the **Community** page adds a published group, see [Applying a group](../community/applying.md#groups).

| Part of the header | What it does |
| --- | --- |
| Handle | Drags the whole group to another position. |
| Arrow | Collapses the group and expands it again. A collapsed group takes one cell that lists its sets, or one line in the [table view](#table-view). A set dragged next to a collapsed group stays outside it. Search and **Select** show every group expanded. The browser remembers which groups are collapsed. |
| Switch | Turns every set of the group on or off. It is on while at least one set of the group is on. |
| Community slot | Shown with the Community Hub on. A group linked to a group listed in the catalogue shows **Works** and **Broken** while it is unchanged and up to date. They rate the group as a whole, see [Rating a group](../community/feedback.md#groups). Other groups show the share icon, which opens **Share with other b4 users**. |
| **Group actions** | **Rename** gives the group a new name. A name that another group already has merges the two groups. **Export group** opens [Export](#export) with all its sets. **Share**, with the Community Hub on, publishes the group as one entry, see [Publishing a group](../community/publishing.md#groups). **Ungroup** dissolves the group and leaves its sets in place. **Delete group** deletes the group together with all its sets, after a confirmation that lists them. |

## Set card {#set-card}

A click on a card opens the set in the editor.

| Part | Shows |
| --- | --- |
| Switch and number | The switch turns the set on or off. The number is the set's position in the list. |
| Name and targets | The set's name and a summary of its targets. |
| Route line | What the set does with the traffic it matches: **Default route** for a set that only applies a bypass strategy, the interface or `socks5` proxy it routes through, **Telegram bridge**, or `block` with the block action. |
| Marks | Along the top of the card: **Target**, **Split**, **Fake**, **Route**, **DNS** and **Escalate**. A mark opens a summary of that part of the set, with a link to its tab in the editor. **Compare across sets** above the list opens the same part on every card at once. |
| Community slot | At the top right, next to the menu, with the Community Hub on. A set linked to a published set shows **Works** and **Broken** while its strategy is unedited. They tell the hub whether the set works on this network, see [Reports and complaints](../community/feedback.md). An unedited set of a community group leaves the slot empty. The group's header carries the rating while the group is unchanged and up to date. Other sets show the share icon, which opens **Share with other b4 users**. |
| Badges | A badge with the name of another set opens that set. Its tooltip starts with **escalates to** for the [backup set](./escalation.md) and with **fallback for** when the other set uses this one as its backup. **N ASN unresolved** means an [ASN](./targets.md#asn) has no prefixes yet. **Watchdog** appears while **Keep this set working with the watchdog** is on for the set, and opens the [watchdog](../watchdog.md) page. **Telegram set** marks the [Telegram set](../telegram/upstream.md#telegram-set) and opens its settings; while that set does not apply, the badge names the reason instead. |

The menu at the top right of a card holds:

| Item | What it does |
| --- | --- |
| **Edit** | Opens the set in the editor. |
| **Duplicate** | Creates a copy of the set right after it, in the same group. The copy starts with **IP priority** and the watchdog off. |
| **Compare** | Opens **Compare Sets** with this set and another side by side. **Differences only** hides the fields that match. |
| **Use for new sets** | Shows the values of the set that differ from b4's defaults and, after a confirmation, makes them the starting values of sets created with **Create Set**, see [New set defaults](../settings/core.md#new-sets). The name, the targets, the proxy username and password and the **Discovery** URLs are not copied. |
| **Find a strategy** | Opens [Discovery](../discovery.md) for the set. Not shown for a set that routes its traffic. |
| **Export** | Opens [Export](#export) with the set's JSON. |
| **Open in Community** | Shown for a set linked to a published set. Opens that set on the **Community** page. |
| **Share** | Shown with the Community Hub on. Opens **Share with other b4 users**. [**Publish to hub**](../community/publishing.md) sends the set to the Community Hub, and other users see it after moderation. **Prepare shared set** makes a [shared set](./sharing.md) to hand over directly. |
| **Add to group**, **Move to group** | Puts the set into the named group. |
| **New group...** | Opens the group dialog for this set alone. |
| **Remove from group** | Shown for a set in a group. Takes the set out of it. |
| **Delete** | Deletes the set after a confirmation. |

## Table view {#table-view}

**Table** in the toolbar shows the same list with one row per set. The switches, the menu, **Select**, the search and the handles work as on the cards, and a click on a row opens the set in the editor.

![The Sets page in the table view with a set group](/img/index/20261128210000.png)

| Column | Shows |
| --- | --- |
| Handle, number and switch | The handle drags the set, the number is the set's position in the list, and the switch turns the set on or off. |
| **Set** | The set's name. Under it, an icon for each of these that the set has: a [DNS redirect or pinned addresses](../dns.md), a [backup set](./escalation.md) or the sets it backs up, an [ASN](./targets.md#asn) without prefixes, the [watchdog](../watchdog.md), the [Telegram set](../telegram/upstream.md#telegram-set). |
| **Target** | A summary of the set's targets. |
| **Split** | The splitting strategy, or a dash for a set without one. |
| **Fake** | The payload and the strategy of the fake packets, or a dash for a set that sends none. |
| **Route** | The interface or `socks5` proxy the set routes through, **Telegram bridge**, or `block` with the block action. A set that keeps the default route shows a dash, or **Default route** with `dns pin` for [pinned addresses](../dns.md#pinned-addresses) and `DSCP` with its value for a DSCP mark. A greyed `DSCP` value means b4 does not apply the mark, and the hover details give the reason. |
| Community slot and menu | The same as on the [set card](#set-card). |

A click on a **Target**, **Split**, **Fake** or **Route** cell opens the matching tab of the editor. On hover the cell shows the details of that part; a cell with a dash has none. The table has neither the marks nor **Compare across sets**.

A group's header stands above the group's first row, and the rows of the group have a coloured left edge. A row dragged between the rows of a group joins it, and a row dragged past the group's first or last row leaves it.

A narrow window shows fewer columns. On a phone a row keeps the handle, the switch, the name with the targets under it, and the menu.

## Export {#export}

**Export** in a set's menu opens **Export set** with the set's JSON. **Export group** in a group's menu opens **Export group** with the group's name and all its sets in list order. On another router, [**Import**](./import.md) on the **Sets** page takes the JSON or the file, and a group arrives as one group.

![The Export set dialog with the JSON of a set](/img/index/20261128190400.png)

| Button | What it does |
| --- | --- |
| **Copy** | Copies the JSON as one line. |
| **Download** | Saves the JSON as a file. |

The JSON is for moving sets between one's own routers, and it keeps routing. It leaves out what only makes sense on this router:

- the source devices and [source IP addresses](./targets.md#source-ips), and with them the set's own [DSCP value](./routing.md#dscp);
- the [Escalation](./escalation.md) settings, which point to other sets, including the links between the sets of a group;
- the [IP priority](./targets.md#ip-addresses) switch;
- the watchdog switch. The [Discovery addresses](./discovery.md) are carried.

These are set again on the other router. A set for someone else is a [shared set](./sharing.md), which leaves out everything tied to this router.

## Set editor

The top bar holds the set's name. **Save Changes**, or **Create Set** for a new set, saves it, and so does the round button at the bottom right. **Discard Changes** drops the unsaved changes after a confirmation and keeps the editor open. **Back** returns to the list, and asks first when there are unsaved changes.

![The set editor on the Targets tab](/img/index/20261222000100.png)

| Tab | What it holds |
| --- | --- |
| [Targets](./targets.md) | Which traffic the set applies to: domains, GeoSite categories, addresses, GeoIP categories, ASNs, source devices and source IP addresses. |
| [Strategy](./strategy.md) | The DPI bypass for [TCP](./tcp/index.md) and [UDP](./udp.md): a drawing of the packets the set sends, and all the settings behind it. |
| [DNS & Routing](./routing.md) | The DNS redirect, routing through an interface or a proxy, blocking, and the set's DSCP value. |
| [Escalation](./escalation.md) | A backup set for the sites this set keeps failing on. |
| [Discovery](./discovery.md) | The addresses Discovery tests for the set, the last search for it, and the watchdog switch. |
| [Import/Export](#import-and-export) | The set as JSON, to copy or to load over the set. |

## Import/Export {#import-and-export}

The tab shows the set as JSON under **Set Configuration JSON**, the same JSON as [Export](#export). **Copy JSON** copies it as one line, and **Format JSON** lays it out with line breaks and indents. A JSON pasted into the field and loaded with **Import** replaces the content of the editor, and it takes effect after **Save Changes**. With the JSON of a set, the set keeps its group, its source IP addresses, its **IP priority** switch and its watchdog switch. The field takes a [shared set](./sharing.md) as well.

A set can use a payload file that this router does not have. A warning after the import then names the file, and the fake packets use a built-in payload until it is uploaded under **Settings > Payloads**.

A shared set for other b4 users comes from **Share** in the set's menu or the share icon on its card, see [Sharing a set](./sharing.md).
