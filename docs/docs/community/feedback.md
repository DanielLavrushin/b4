---
sidebar_position: 3
title: Reports and complaints
description: Telling the hub whether an applied set or group works, and telling the moderators what is wrong with a published set.
---

A **Works** or **Broken** report tells the hub whether an applied set does its job on this network, and it feeds the set's score. A group of sets gets reports of its own, see [Groups](#groups). A complaint tells the moderators about a problem with the set as published, and does not change the score.

## Requirements

- For a report: the set is applied, and its strategy is unchanged since. A set applied as part of a listed group is rated through its group.
- For a complaint: nothing. A set can be reported without being applied.

## Steps

1. Apply the set and use the sites it covers for a while.
2. When a site does not open, click **Test** on the card, see [Testing an applied set](./applying.md#testing-an-applied-set). A site that fails both through b4 and around it is down or blocked outright, which says nothing about the set.
3. Click **Works** or **Broken** on the set's card on the **Community** page, or in the top corner of its card on the **Sets** page.

The pressed button stays marked, and its tooltip shows the date of the report. Clicking the other button replaces the report.

## Works and broken {#works-and-broken}

The hub keeps one current report per router, strategy and network each week. A report counts for the network the hub sees the router on, so it shapes the score that routers on the same ISP and in the same country see first, see [Reading the score](./browsing.md#reading-the-score). A report by the author of the strategy counts only worldwide.

On an edited set the buttons are disabled, because a report would not describe the published strategy. **Reapply** restores the published strategy and enables them again, see [Updating and reapplying](./applying.md#updating-and-reapplying).

A report made while no hub answers is saved and goes out with the next sync. The status line on the **Community** page shows how many reports are waiting. They are kept for 30 days.

## Groups {#groups}

**Works** and **Broken** on a [group card](./index.md#group-card) on the **Community** page, and on the group's header on the **Sets** page, rate the group as a whole. Such a report feeds the group's score, and the scores of its sets do not change. The sets listed on a group card have **Details**, and **Test** once applied, but no report buttons of their own. A set applied as part of a listed group shows no **Works** and **Broken** on its own card, on the **Sets** page or on the **Community** page.

A report on a group is accepted only while this router runs the listed version of the group as published: every set unchanged, with the escalations between them. On a copy that was edited or runs another version, the buttons on the group card are disabled, and their tooltip gives the reason. **Reapply group** restores an edited copy, and **Update group** brings an older copy to the listed version, see [Applying a group](./applying.md#groups). The group's header on the **Sets** page shows the buttons only while a report is accepted.

Reports on a group follow the rules of reports on a set: one current report per router and network each week, the same weighting by network, and a queue when no hub answers. A complaint is always about one set. **Report** in the **Details** of a set listed on the group card sends it.

## Complaints {#complaints}

**Report** on a card or in **Details** opens a complaint, with a reason of up to 500 characters. Complaints are for:

- a strategy that does not do what the title says;
- targets the set has no reason to cover, such as a `regexp:` pattern under a narrow title;
- a pin that points at an address that does not belong to the site;
- a duplicate, or spam.

A set that does not work on this network gets a **Broken** report, not a complaint. Three complaints about one version, from routers on different networks, take it out of the catalogue without waiting for a moderator. A complaint made while no hub answers waits for the next sync, like a report.

## Limits {#limits}

The hub accepts a limited number of shared sets, groups, reports and complaints from one router a day. Reports on groups and on sets count toward one limit. Some limits count per network, so a router new to the hub can be refused because other new routers on the same network came first that day. The hub operator sets the limits.

A record over a limit is refused with a message that names the limit and when it resets. Reports and complaints are saved and go out with a later sync. A shared set or a group is not saved, and has to be published again once the limit resets.

## When it does not work

| Message | Meaning |
| --- | --- |
| **Apply the set first; reports are accepted only for sets in use.** | The set is not applied on this router. |
| **Apply the group first; reports are accepted only for groups in use.** | The group is not applied on this router. |
| **A set of the local copy was edited after the group was applied, so a report would not describe the published group.** | A set of the group was edited on this router. **Reapply group** restores the published group. |
| **This router runs another version of the group, or of one of its sets, than the listed one, so a report would not describe it.** | The local copy is older or newer than the listed group. |
| **Report saved; it goes out with the next sync.** | No hub answered, or a limit was reached. The report waits in the queue. |
| **Could not send the report: ...** | The report was not sent. The message names the reason, such as a key the moderators banned, or a hub that does not accept reports on set groups yet. |
