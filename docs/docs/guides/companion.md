---
title: b4 Companion browser extension
description: Connect the b4 Companion extension to b4, then add the sites that fail on a page to a set, apply a community set or run Discovery for them from the browser.
---

b4 Companion is a browser extension for b4. It lists the sites whose requests failed on the open page, adds them to a b4 set, applies a community set and runs [Discovery](../discovery.md) for them. The sets it creates live in b4, so they apply to every device behind the router.

## Requirements

- A device on the network b4 serves, where b4's web interface opens.
- A b4 version later than 1.94.1. Version 1.94.1 and earlier accept changes from the extension only while the [web login](../settings/security.md#authentication) is on.
- One of these browsers:
  - Google Chrome or another Chromium-based browser, with the extension from the [Chrome Web Store](https://chromewebstore.google.com/detail/kjbongobknnnepbmahpllnaikijlmplb);
  - Firefox, with the extension from [addons.mozilla.org](https://addons.mozilla.org/firefox/addon/b4companion/).

## Connecting to b4

1. Install the extension and pin its icon to the browser's toolbar.
2. Click the icon, then **Open settings**. The gear button in the extension's window opens the same page.
3. Enter the address of b4's web interface in **b4 address**, for example `http://192.168.1.1:7000`, and click **Connect**.
4. When b4's web login is on, enter its **Username** and **Password** and click **Log in**.

The settings page then reads **Connected to b4** with b4's version. An https address of a reverse proxy in front of b4 works the same way. The extension keeps the address and a login token, never the password. The [privacy policy](../advanced/companion-privacy.md) lists what it stores and what it sends to b4.

## Finding the sites that fail

The extension follows the requests of every tab. The number on its icon counts the sites of the open page whose requests failed, and its window lists them with the failed hosts under each site. b4's own address and local addresses are left out.

![b4 Companion listing three sites with failed requests, the open page's site under This site and a line of blocked hosts, above the Add to field and the Add and Discovery buttons](/img/companion/20261207180000.png)

- The red label is the browser's error, such as **Connection reset**, **Timed out** or **Name not resolved**.
- **No answer yet** marks a site whose requests got no answer for 10 seconds. The browser can wait minutes before it reports a timeout.
- **1 of 3 failed** appears when part of the site's requests loaded.
- The line under the site names the set that covers it, or reads **No set covers it**.
- **IP and AS** lists the addresses b4 saw for the site's hosts, with their network (AS) and address range. The city and country appear when b4 has an [IPinfo token](../settings/integrations.md#ipinfo).

**This site** lists the site of the open page when none of its requests failed. It can be added to a set or sent to Discovery as well.

Only the sites the page needs are worth ticking. A failed ad or statistics host does not stop a page from loading. **Hide** takes such a site off the list and off the number on the icon, on every page, and **Hidden sites** on the settings page brings it back.

A host that a set [blocks](../sets/blocking.md) fails on purpose. Such hosts are named on one line under the list, such as **Blocked by set "Ads": ads.example.net**, and are no longer counted on the icon once the window has shown them.

## Adding a site to a set

1. Tick the sites.
2. Pick the set under **Add to** and click **Add**.

The extension adds the site's domain, such as `example.net`, which covers its subdomains. When another set listed that domain, the result names the set it moved from.

A site that a set already handles can be ticked too. The field then reads **Move to** and the button **Move**, and the site's domain goes from the set that listed it to the chosen one. When another set still handles the site, for example through a geosite category, the result names that set. [Set order](../sets/index.md#set-order) describes which of several matching sets handles a site.

## Turning on a set

A site can be listed in a set that is turned off. The line under it then reads **Listed in set "News", which is turned off**. **Turn on** on that line turns the set on in b4, for all of its sites. A set that blocks its sites has no **Turn on**.

## Applying a community set

When no set covers a site, the extension looks for it in b4's copy of the community catalogue. This needs the [Community Hub](../community/index.md#switching-it-on) on in b4. A match adds a line under the site, such as **Community set "Example CDN" covers it**.

**Apply** on that line creates the set in b4, see [What applying does](../community/applying.md#what-applying-does). The result names the new set, the domains moved out of other sets and the [other sets affected](../community/applying.md#other-sets-affected). Those sets stay as they are: disabling one of them, or deleting the new set, is done in b4.

The number next to **Apply**, such as **2 more**, counts the other community sets that cover the site and opens the list on the **Community** page.

## Running Discovery for a site

When no set has a working strategy for a site, Discovery searches for one.

1. Tick the sites and click **Discovery**. One run tests all of them, each through the host that failed most.
2. Wait for the result. The panel at the top shows the progress and, for each site, the strategy found or why none was found. Closing the extension's window does not stop the run.
3. Click **Create set** under the strategy. The new set takes the name of the first site and is turned on at once.

![The Discovery panel with a strategy found for example.net and the Create set button](/img/companion/20261207180100.png)

**Stop** ends the search early. Once a strategy is found, the button reads **Stop and confirm**: b4 confirms the strategies found so far, and they can still become a set. While b4 confirms them, **Stop now** ends the run at once, without a set. **Open in b4** opens b4's **Discovery** page with the run.

The reasons for a site without a strategy, such as **address blocked** or **nothing found**, mean the same as on b4's Discovery page, see [Unblocking a site](./unblock.md#when-it-does-not-work).

## A site that a set handles but still fails

When the line under a failed site names the set that handles it, that set's strategy does not work for the site. The **Discovery** button on that line runs Discovery for the set. It tests the page's failed hosts that the set handles, then the set's own [Discovery addresses](../sets/discovery.md#discovery-addresses). When one strategy works for all of them, **Apply to** with the set's name replaces the set's strategy and keeps its sites. Any other result is described in the panel, and **Open in b4** shows the rest.

Ticking the site moves it to another set instead, see [Adding a site to a set](#adding-a-site-to-a-set).

## Checking the result

After **Add**, **Move**, **Turn on**, **Apply**, **Create set** or **Apply to**, **Reload and check** reloads the tab. For each site it shows the failed requests before and after the reload and the requests that loaded, such as `6 → 0 failed, 40 loaded`. The line under the site then names the set that handles it.

## When it does not work

| Message | Cause and fix |
| --- | --- |
| **b4 does not answer at this address.** | The address is wrong, or the device is outside the network b4 serves. The address is the one b4's web interface opens at. |
| **This b4 version does not accept changes from the extension. Update b4.** | b4 1.94.1 or earlier with the web login off. Updating b4, or [setting a login](../settings/security.md#authentication), fixes it. |
| **Log in to b4 in the settings.** | The web login was turned on, or its password changed. **Log in** on the settings page connects again. |
| **No request failed on this page since it loaded.** while the page does not open | The page loaded before the extension was installed or connected. Reloading the page fills the list. |
| A Discovery result without **Create set** | The panel says why: the firewall rules changed during the search, or the run kept no set. A new run is needed in both cases. |
| **b4 could not fetch the set from the Community Hub.** | The set needs a payload file that b4 did not get from the hub or a mirror. The [status line](../community/index.md#status-line) of b4's **Community** page shows the last sync and its error. |
| **This strategy belongs to a community set group and is applied only with the whole group.** | The hub offers the set only inside a group, which b4's **Community** page applies, see [Applying a group](../community/applying.md#groups). |

When the site still fails after its set exists, the checks under [Unblocking a site](./unblock.md#when-it-does-not-work) apply.
