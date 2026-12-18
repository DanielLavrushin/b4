---
title: Applying community sets from b4 Companion
description: Apply a community set or a group of sets to a site that fails on the open page from the b4 Companion extension, check the result and try the next one that covers the site.
---

The [b4 Companion](./companion.md) browser extension looks up the sites that fail on the open page in b4's copy of the [community catalogue](../community/index.md) and applies a set from it. The set itself is created in b4.

## Requirements

- The extension [connected to b4](./companion.md#connecting-to-b4).
- The [Community Hub](../community/index.md#switching-it-on) on in b4. While it is off, a line under the list of sites says so, and **Open in b4** opens the settings tab with its switch.

## Applying a set

When no set covers a site with failed requests, the extension looks for it in b4's copy of the community catalogue. A match adds a line under the site, such as **Community set "Example CDN" covers it**.

**Apply** on that line creates the set in b4, see [What applying does](../community/applying.md#what-applying-does). The result names the new set, the domains moved out of other sets and the [other sets affected](../community/applying.md#other-sets-affected). Those sets stay as they are, and disabling one of them is done in b4.

The number next to **Apply**, such as **2 more**, counts the other community sets and groups that cover the site and opens the list on the **Community** page.

## Applying a group {#groups}

A [group of sets](../community/applying.md#groups) that covers the site is named ahead of a single set: **Community set group "Example streaming" covers it**. A group with a set that b4 already has, or with a set that routes traffic, is offered only on b4's **Community** page.

**Apply** creates all of the group's sets, and the result names them. When b4 cannot apply one of them, none is created, and the result names that set.

## Checking the result

[**Reload and check**](./companion.md#checking-the-result) on the result reloads the tab and compares the failed requests. [**Undo**](./companion.md#undoing-a-change) deletes the new set, and after a group every set it created.

## Trying another set {#try-another}

When a site still has failed requests or no answer after **Reload and check**, and another community set or group covers it, the card has **Try another**. It deletes the set or group applied last, returns the domains it took and applies the next one. The tab is then reloaded again, unless the new result names other sets affected or warnings from b4: that result is shown first, with **Reload and check**. A set changed in b4 in the meantime is not deleted, and nothing else is applied. When b4 cannot apply the next one, the first stays deleted.

## When it does not work

| Message | Cause and fix |
| --- | --- |
| **b4 could not fetch the set from the Community Hub.** | The set needs a payload file that b4 did not get from the hub or a mirror. The [status line](../community/index.md#status-line) of b4's **Community** page shows the last sync and its error. |
| **Group not applied, set Example video:** followed by b4's reason | b4 could not apply that set of the group and created none of its sets. When the reason starts with **b4 answered 400**, the line under the site then offers the next community set or group that covers it. |

The extension's other messages are listed under [When it does not work](./companion.md#when-it-does-not-work) in its guide.
