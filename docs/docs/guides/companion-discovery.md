---
title: Running Discovery from b4 Companion
description: Run Discovery from the b4 Companion extension for the sites that fail on the open page, then create a set from the result or replace the strategy of the set that handles them.
---

The [b4 Companion](./companion.md) browser extension starts [Discovery](../discovery.md) for the sites that fail on the open page and turns the result into a set. The search itself runs in b4.

## Requirements

- The extension [connected to b4](./companion.md#connecting-to-b4).

## Running Discovery for a site

When no set has a working strategy for a site, Discovery searches for one.

1. Tick the sites and click **Discovery**. One run tests all of them, each through the host that failed most.
2. Wait for the result. The panel at the top shows the progress and, for each site, the strategy found or why none was found. Closing the extension's window does not stop the run.
3. Click **Create set** under the strategy. The new set takes the name of the first site and is turned on at once.

![The Discovery panel with a strategy found for example.net, the count of page hosts it also adds, and the Add to Video and Create set buttons](/img/companion/20261207180100.png)

**Stop** ends the search early. Once a strategy is found, the button reads **Stop and confirm**: b4 confirms the strategies found so far, and they can still become a set. While b4 confirms them, **Stop now** ends the run at once, without a set. **Open in b4** opens b4's **Discovery** page with the run.

## Adding to a set with the same strategy

When a set in b4 already uses the strategy the run found, **Add to** with that set's name is next to **Create set**. It adds the sites to that set, and no set is created.

**Strategy of set** with a set's name, in place of a strategy's name, marks a strategy taken from that set.

## Page hosts

The run also tests the other hosts the site's page loads its files from, see [Page hosts](../discovery.md#page-hosts). When some of them need the strategy too, the panel reads **Also adds page hosts** with their number, and **Create set** or **Add to** adds them with the site. They are the hosts b4's **Discovery** page ticks by default, without those another set already handles. The result names the hosts added.

## The DNS check {#dns-check}

A run started from the extension includes Discovery's DNS check: b4 compares each site's address with a trusted resolver's answer, see **Check DNS for tampering** under [Options](../discovery.md#options). The set made from the result gets a DNS redirect only for a site that needed one, see [Creating a set](../discovery.md#creating-a-set).

**Discovery also checks the DNS answer** under a failed site means that the browser did not resolve the name of the host the run would test, and that no set covers the site. When the trusted resolver has no address for the name either, the site's result is **does not resolve**.

A site that a set already handles has no such line. The **Discovery** button on its line runs the same check, see [A site that a set handles but still fails](#a-site-that-a-set-handles-but-still-fails). A browser with its own secure DNS resolves names past b4, see [What b4 sees](../dns.md#what-b4-intercepts).

## A site that a set handles but still fails

When the line under a failed site names the set that handles it, that set's strategy does not work for the site. The **Discovery** button on that line runs Discovery for the set. It tests the page's failed hosts that the set handles, then the set's own [Discovery addresses](../sets/discovery.md#discovery-addresses). When one strategy works for all of them, **Apply to** with the set's name replaces the set's strategy and keeps its sites. When the set's own strategy works once the DNS answer is corrected, the panel reads **Current strategy with a DNS fix**, and **Apply to** adds only that fix to the set: a [DNS redirect](../sets/routing.md#dns-redirect) or [alternative addresses](../discovery.md#alternative-addresses). It also adds the page hosts the panel counts, which **Apply to** on b4's **Discovery** page leaves out. Any other result is described in the panel, and **Open in b4** shows the rest.

A site whose set [routes its traffic](../sets/routing.md#traffic-routing) has no **Discovery** on its line, which reads **Set "VPN" routes it**. Ticking such a site alone leaves the bottom **Discovery** off, with the note **Discovery does not run for a routed site.**

Ticking the site moves it to another set instead, see [Adding a site to a set](./companion.md#adding-a-site-to-a-set).

## Checking the result

**Reload and check** on the result reloads the tab and compares the failed requests, see [Checking the result](./companion.md#checking-the-result). [**Undo**](./companion.md#undoing-a-change) on the result of **Create set** deletes the new set.

## When it does not work

| Result | Cause and fix |
| --- | --- |
| A site without a strategy | The reason next to the site, such as **address blocked** or **nothing found**, means the same as on b4's **Discovery** page, see [Unblocking a site](./unblock.md#when-it-does-not-work). |
| **Firewall rules changed during the search.** | The strategy was tested under rules that are no longer in place, and the panel has no **Create set**. **Run again** starts the run again with the same addresses. |
| **The run did not keep a set for this strategy.** | b4 has no set to create from the result. **Run again** starts the run again with the same addresses. |
| **The set no longer uses this strategy.** | The set on **Add to** was changed in b4 after the run. **Create set** makes a set of its own from the result. |

The extension's other messages are listed under [When it does not work](./companion.md#when-it-does-not-work) in its guide.
