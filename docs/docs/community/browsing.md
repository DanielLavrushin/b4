---
sidebar_position: 1
title: Finding a community set
description: Searching the Community catalogue for a site and judging a set or a group of sets by its score.
---

The search on the **Community** page finds sets by domain or by name, and the score shows how they do on networks near this one.

## Requirements

- The Community Hub is on, see [Switching it on](./index.md#switching-it-on).
- The catalogue has synced at least once. The status line at the top of the **Community** page shows its date.

## Steps

1. Open **Community**.
2. Type a domain or a part of a set's name, or paste a URL, into **Domain or name**.
3. Compare the groups and sets in the list. [Groups](#groups) come first, then the sets, with the closest match with reports from the nearest network at the top.
4. Click **Details** on a set to see all its targets and the full strategy.
5. Click **Apply** on the set chosen, or **Apply group** on a group, see [Applying a community set](./applying.md).

The fields of the page are described under [Community](./index.md).

## Reading the score {#reading-the-score}

**Reports** on a card shows the share of reports that say the set works, such as **75% works**. The card uses the nearest network with enough reports:

1. **on the router's ISP**: routers on the same ASN as this one;
2. **in the router's country**: routers in the same country;
3. **worldwide**: all routers.

A set without enough reports in any of them shows **no reports yet**. Until the router knows its own network, only worldwide reports are shown. The hub tells the router its network at the first sync, and before that the last [DPI Detector](../detector.md) run supplies it.

Under the percentage, the card shows the weight of the reports, written as a number of reports, the number of devices that sent them and the date of the last one. Older reports count for less, so that number shrinks as they age, and the score follows recent reports. A set that stopped working falls within a couple of weeks of the first **Broken** reports, whatever it collected before. Few reports give a cautious figure: two **Works** reports and nothing else show 75%.

The score describes other networks. DPI differs between regions of one ISP and changes without notice. A high score makes a set worth trying, and **Test** on an applied set checks it on this connection, see [Testing an applied set](./applying.md#testing-an-applied-set).

## Groups {#groups}

A group of sets published as a whole shows as one [group card](./index.md#group-card), above the set cards. The search lists a group when any of its sets covers the domain or when a name in the group matches, and the line above the list counts the groups separately, such as **1 group for youtube.com**.

The score of a group counts reports on the group as a whole, picked from the nearest network with enough reports, as for a set. Under the percentage, the card shows only the number of reports. Reports on a group do not change the scores of its sets. A new version of the group that keeps the strategies of its sets, their order and their escalation settings keeps the score. How a group is rated is described under [Rating a group](./feedback.md#groups).

A set published only as part of a group is listed only on its group's card, and **Details** on its row offer the group instead of **Apply**, see [Group card](./index.md#group-card).

## When it does not work

| What happens | Cause and next step |
| --- | --- |
| **No published sets for ...** | No published set matches this domain or name. For a domain, [Discovery](../discovery.md) searches for a strategy on this connection. |
| **Community** is missing from the menu | The Community Hub is off, see [Switching it on](./index.md#switching-it-on). |
| A warning takes the place of the list | See the messages under [Status line](./index.md#status-line). |
| A link opens **Set details** with a note that the set is not in the catalogue | The set is still waiting for a moderator, or the catalogue has not synced since it was approved. **Sync now** fetches the newest catalogue. |
| **Details** say that the strategy belongs to a community set group that the hub does not list right now | The set was published only inside a group, and no group that holds it is listed. A copy already on the router keeps working. |
