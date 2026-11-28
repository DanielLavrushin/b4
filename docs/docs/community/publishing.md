---
sidebar_position: 4
title: Publishing a set or a group
description: Offering a set or a group of sets to other b4 users through the Community Hub.
---

A set that works can be published to the Community Hub, and so can a [group of sets](../sets/index.md#groups). Other b4 users find it on their **Community** page once a moderator approves it. b4 publishes every set as a [shared set](../sets/sharing.md): the strategy and the targets, without anything tied to this router.

## Requirements

- The Community Hub is on, see [Switching it on](./index.md#switching-it-on).
- The set is saved. Unsaved changes are not published.
- The set was tested on the targets it lists. A domain it was never tried on collects **Broken** reports. A set that handles only calls has no targets and is tested with a call through it.

## Setup

1. On the **Sets** page, click the **Share with other b4 users** icon in the top corner of the set's card, or **Share** in the card's menu.
2. Optionally, write a **Description**. It appears on the set's card on the **Community** page.
3. Click **Publish to hub**.

![The Share with other b4 users dialog of a set, with the description field and the shared set below it](/img/community/20261128190200.png)

The dialog, **Share with other b4 users**, publishes the saved version of the set under this router's [author key](#author-identity). The published title is the set's name. When a set linked to a hub set has changed since it was linked, the description field starts with the description of that hub set in the catalogue.

## Preparing {#preparing}

**Prepare shared set** in the lower part of the dialog shows what is sent, without publishing anything. **Check before sharing** lists what deserves a second look, such as domains that look private to this network or pins everyone importing the set will use. **Left out of the shared set** lists every dropped setting with the reason. Routing to a proxy or an interface, device filters, escalation and every resolver of the set except a DoH URL in first place are always dropped, see [What leaves the router](../sets/sharing.md#what-leaves-the-router). The JSON, with **Copy** and **Download**, hands the set over [directly](../sets/sharing.md).

The hub refuses a set without targets, except one that [handles only calls](../sets/udp.md#protocol-selection). Such a set is published with its **Which calls** choice and its UDP ports.

## Checking the result

The dialog shows the id the hub gave the set and its status, **pending moderation**. The set appears in the catalogue, for other users and for this router, once a moderator approves it and the router syncs. There is no notification of the decision. Until then, **Open in Community** opens **Set details** with a note that the set is not in the catalogue.

The published set is now linked to the hub set, like an applied one. The top corner of its card on the **Sets** page shows **Works** and **Broken** in place of the share icon, and the card's menu has **Open in Community**, see [Set card](../sets/index.md#set-card). A version that a moderator hides later leaves the catalogue, and routers that applied it keep it.

## Versions {#versions}

After the strategy of a published set changes, the dialog's button reads **Publish as new version**. Publishing then adds the next version to the same hub set, and routers that applied the previous one see **Update to version N**. When the original set was published by someone else, the hub creates a new set instead.

A publication whose strategy and targets match a version the hub already holds is not stored. The hub names that set, and the upload counts as a **Works** report for it.

For a set that handles only calls, the **Which calls** choice and the UDP ports count as its targets, both for new versions and for duplicates.

## Groups {#groups}

A group is published as one hub group, and the **Community** page shows it as one card with its own score, see [Group card](./index.md#group-card).

1. On the **Sets** page, click the **Share with other b4 users** icon on the group's header, or **Share** in the group's menu.
2. Optionally, write a **Description** for the group's card on the **Community** page.
3. Click **Publish to hub**.

![The Share with other b4 users dialog of a group, with the description field and the group's sets in list order](/img/community/20261128190100.png)

The group's name is the published title, and its sets go in list order. A group is published with at most 10 sets. Every set goes as a shared set, with the same settings left out as for a single set. An escalation from one set of the group to another is kept, and an escalation to a set outside the group is left out. The group's dialog has no **Prepare shared set**. The **Share** dialog of each set shows what that set sends.

After publishing, every set in the dialog shows what the group does with it:

| Result | Meaning |
| --- | --- |
| **New hub set ...** | The set is new to the hub and arrives with the group. |
| **New version N of hub set ...** | The set was published from this router before and has changed since. The group brings its next version. |
| **Linked to the published set ... (version N)** | The hub already holds this set unchanged. The group uses that set as it is. |

A moderator approves the group together with the set versions it brings. A set version that arrives with a group, as a new set or as the next version of an earlier one, is applied and updated only with its group, see [Applying a group](./applying.md#groups). This also holds for a set first published on its own: once a group brings its next version, the set is offered only as part of the group.

Publishing the group again from this router adds the next version of the same hub group, once its name, description, sets, their order or the escalations between them changed. A copy of a group that another router published becomes a new hub group. A group equal to its last published version is not published.

## Author identity {#author-identity}

Every record the router sends to the hub is signed with its author key. The hub knows the router by this key: new versions of a set or a group can be published only under the key that published it, and the moderators can trust or ban the key. The catalogue shows an author label derived from the key, never the key itself.

The key is created on first use and kept in `.hub/` in the configuration directory. A backup made under **Settings > System > Backup** does not include it. A router restored from a backup starts with a new key, and the hub gives a key it first saw less than a week ago less weight in the scores.

**Settings > Integrations > Community Hub > Author identity** shows the key and two actions:

- **Show recovery code** shows the code the key is rebuilt from. Anyone with the code can publish and report as this author, so the code is kept private.
- **Restore from code** replaces this router's key with the one the code describes. The sets and groups published under it can then get new versions from this router.

## When it does not work

| Message | Meaning |
| --- | --- |
| **Linked to community set ..., nothing to publish.** | The set is linked to a hub set, and its strategy has not changed since. |
| **The hub refused the set: ...** | The message names the reason, such as a set without targets that does not handle only calls, or the daily limit, see [Limits](./feedback.md#limits). |
| **No hub answered, so the set was not published. Try again later.** | No hub address answered. Nothing was sent. |
| **The hub already has this group unchanged as ..., so nothing was published.** | Nothing changed since the group's last version. |
| **Set ... cannot be published: ...** | The hub or this router refused one set of the group, so the group was not published. The message names the set and the reason. |
| **The group was not published: ...** | The message names the reason, such as more than 10 sets, a group too large to send at once, or the daily limit, see [Limits](./feedback.md#limits). |
| **The group was not published: The hub does not accept set groups yet.** | The hub runs a version without set groups. |
