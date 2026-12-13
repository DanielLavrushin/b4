---
title: b4 Companion browser extension
description: Connect the b4 Companion extension to b4, then add the sites that fail on a page to a set or apply a community set from the browser, check the result and undo it.
---

b4 Companion is a browser extension for b4. It lists the sites whose requests failed on the open page, adds them to a b4 set, applies a community set and [runs Discovery](./companion-discovery.md) for them. The sets it creates live in b4, so they apply to every device behind the router.

## Requirements

- A device on the network b4 serves, where b4's web interface opens.
- A b4 version later than 1.94.1. Version 1.94.1 and earlier accept changes from the extension only while the [web login](../settings/security.md#authentication) is on.
- One of these browsers:
  - Google Chrome or another Chromium-based browser, with the extension from the [Chrome Web Store](https://chromewebstore.google.com/detail/kjbongobknnnepbmahpllnaikijlmplb);
  - Firefox, with the extension from [addons.mozilla.org](https://addons.mozilla.org/firefox/addon/b4companion/).

## Connecting to b4

1. Install the extension and pin its icon to the browser's toolbar. Its settings page opens after the install.
2. Enter the address of b4's web interface in **b4 address**, for example `http://192.168.1.1:7000`, and click **Connect**.
3. When b4's web login is on, enter its **Username** and **Password** and click **Log in**.

The settings page then reads **Connected to b4** with b4's version. An https address of a reverse proxy in front of b4 works the same way. The gear button in the extension's window opens the settings page again.

While no address is saved and the open tab shows b4's web interface, the extension's window offers that address, such as **b4 found at 192.168.1.1:7000.** **Use** saves it, and the window asks for the username and password when the web login is on.

The extension keeps the address and a login token, never the password. The [privacy policy](../advanced/companion-privacy.md) lists what it stores and what it sends to b4.

## Finding the sites that fail

The extension follows the requests of every tab. The number on its icon counts the sites of the open page whose requests failed, and its window lists them with the failed hosts under each site. b4's own address and local addresses are left out.

![b4 Companion listing three sites with failed requests, the open page's site under This site and a line of blocked hosts, above the Add to field and the Add and Discovery buttons](/img/companion/20261207180000.png)

- The red label is the browser's error, such as **Connection reset**, **Timed out** or **Name not resolved**.
- **No answer yet** marks a site whose requests got no answer for 10 seconds. The browser can wait minutes before it reports a timeout.
- **1 of 3 requests failed** appears when part of the requests to the site loaded. The count covers the requests to every host of the site, while the hosts listed under the site are only those that failed or have no answer yet.
- The line under the site names the set that covers it, or reads **No set covers it**.
- **Set "Video" handles it for selected devices only** marks a set limited to [some devices](./devices.md#applying-one-set-to-some-devices) or [source addresses](../sets/targets.md#source-ips). The device with the browser may not be among them.
- **Set "Video" handles it by address** appears when no set lists the site by name. It names the set that handled the site's latest connection through its [IP addresses](../sets/targets.md#ip-addresses).
- **Set "VPN" routes it** marks a site whose set sends its traffic through [an interface or a proxy](../sets/routing.md#traffic-routing).
- **Discovery also checks the DNS answer** appears under a site that no set covers when the name of its host with the most failed requests did not resolve, see [The DNS check](./companion-discovery.md#dns-check).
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

When no set covers a site, the extension looks for it in b4's copy of the community catalogue. This needs the [Community Hub](../community/index.md#switching-it-on) on in b4. While it is off, a line under the list says so, and **Open in b4** opens the settings tab with its switch. A match adds a line under the site, such as **Community set "Example CDN" covers it**. A [group of sets](../community/applying.md#groups) that covers the site is named ahead of a single set: **Community set group "Example streaming" covers it**. A group with a set that b4 already has, or with a set that routes traffic, is offered only on b4's **Community** page.

**Apply** on that line creates the set in b4, see [What applying does](../community/applying.md#what-applying-does). The result names the new set, the domains moved out of other sets and the [other sets affected](../community/applying.md#other-sets-affected). Those sets stay as they are, and disabling one of them is done in b4. [**Undo**](#undoing-a-change) deletes the new set.

For a group, **Apply** creates all of its sets, and the result names them. When b4 cannot apply one of them, none is created, and the result names that set.

The number next to **Apply**, such as **2 more**, counts the other community sets and groups that cover the site and opens the list on the **Community** page.

When a site still has failed requests or no answer after [**Reload and check**](#checking-the-result), and another community set or group covers it, the card has **Try another**. It deletes the set or group applied last, returns the domains it took and applies the next one. The tab is then reloaded again, unless the new result names other sets affected or warnings from b4: that result is shown first, with **Reload and check**. A set changed in b4 in the meantime is not deleted, and nothing else is applied. When b4 cannot apply the next one, the first stays deleted.

## Running Discovery

When no set has a working strategy for a site, **Discovery** searches for one, see [Running Discovery from b4 Companion](./companion-discovery.md).

## Checking the result

After **Add**, **Move**, **Turn on** or **Apply**, and after a set is created or changed from a [Discovery result](./companion-discovery.md), **Reload and check** reloads the tab past the browser's cache. For each site it shows the failed requests before and after the reload and the requests that loaded, such as `6 → 0 failed, 40 loaded`. The line under the site then names the set that handles it. While the page is still loading, the card shows a bar, and its counts are not final.

When the server of the page itself answers with an error, the site's line reads **answers 403**, with the code the server sent: the connection works, and the page still did not load.

The card is kept while the tab stays on the same site, also when the extension's window closes.

## Undoing a change

The result of **Apply**, **Turn on** and Discovery's **Create set** has an **Undo** button, and so does the **Reload and check** card that follows it. **Undo** deletes the set just created and returns the domains it took from other sets, or turns the set off again. After a group, it deletes every set the group created. A new set that was changed in b4 in the meantime is not deleted, and the result says so. When one set of a group was changed, none of its sets is deleted.

**Add** and **Move** have no **Undo**, and neither have **Add to** and **Apply to** on a Discovery result. They are reversed in b4.

## Keeping the window open

The extension's window closes on a click outside it. **Keep open**, the button next to the gear, moves it into a window of its own. That window belongs to the tab: it follows the tab from page to page, stays through a Discovery run and closes with the tab. **Open in b4** and the other links open in the tab's browser window.

## When it does not work

| Message | Cause and fix |
| --- | --- |
| **b4 does not answer at this address.** | The address is wrong, or the device is outside the network b4 serves. The address is the one b4's web interface opens at. **Retry** asks b4 again. |
| **This b4 version does not accept changes from the extension. Update b4.** | b4 1.94.1 or earlier with the web login off. Updating b4, or [setting a login](../settings/security.md#authentication), fixes it. |
| **Log in to b4 in the settings.** | The web login was turned on, or its password changed. **Log in** on the settings page connects again. |
| **The extension did not see this page load.** | The page was open before the extension was installed, updated or turned on, or the site showed a copy it keeps in the browser. **Reload** on that line loads the page from the network. |
| **The extension's access to sites is limited.** | The browser's settings for the extension limit it to chosen sites or to a click on its icon. It sees a page's requests only with access to all sites. |
| **The NFQUEUE engine did not start.** or **The TUN engine did not start.** | b4's packet engine is not running, and no set is applied, see [When the engine does not start](../settings/core.md#when-the-engine-does-not-start). |
| **IPv6 traffic skips all sets.** | The router has IPv6 while **Enable IPv6 Support** is off in b4. A site that also answers over IPv6 is then reached past its set, see [IPv4 / IPv6](../settings/core.md#protocols). |
| **b4 could not fetch the set from the Community Hub.** | The set needs a payload file that b4 did not get from the hub or a mirror. The [status line](../community/index.md#status-line) of b4's **Community** page shows the last sync and its error. |
| **Group not applied, set Example video:** followed by b4's reason | b4 could not apply that set of the group and created none of its sets. When the reason starts with **b4 answered 400**, the line under the site then offers the next community set or group that covers it. |
| **This strategy belongs to a community set group and is applied only with the whole group.** | The hub offers the set only inside a group, which b4's **Community** page applies, see [Applying a group](../community/applying.md#groups). |

When the site still fails after its set exists, the checks under [Unblocking a site](./unblock.md#when-it-does-not-work) apply.
