---
title: b4 Companion browser extension
description: Connect the b4 Companion extension to b4, then add the sites that fail on a page to a set or apply a community set from the browser, check the result and undo it.
---

b4 Companion is a browser extension for b4. It lists the sites whose requests failed on the open page, adds them to a b4 set, [applies a community set](./companion-community.md) and [runs Discovery](./companion-discovery.md) for them. The sets it creates live in b4, so they apply to every device behind the router.

## Requirements

- A device on the network b4 serves, where b4's web interface opens.
- A b4 version later than 1.94.1.
- One of these browsers:
  - Google Chrome or another Chromium-based browser, with the extension from the [Chrome Web Store](https://chromewebstore.google.com/detail/kjbongobknnnepbmahpllnaikijlmplb);
  - Firefox, with the extension from [addons.mozilla.org](https://addons.mozilla.org/firefox/addon/b4companion/).

## Connecting to b4

1. Install the extension and pin its icon to the browser's toolbar. Its settings page opens after the install.
2. Enter the address of b4's web interface in **b4 address**, for example `http://192.168.1.1:7000`, and click **Connect**.
3. When b4's web login is on, enter its **Username** and **Password** and click **Log in**.

The settings page then reads **Connected to b4** with b4's version. An https address of a reverse proxy in front of b4 works the same way. The gear button in the extension's window opens the settings page again.

With a b4 version later than 1.95.3, the login ends after 30 days without use, and restarts and updates of b4 keep it.

While no address is saved and the open tab shows b4's web interface, the extension's window offers that address, such as **b4 found at 192.168.1.1:7000.** **Use** saves it, and the window asks for the username and password when the web login is on.

The extension keeps the address of each saved b4 and its login token, never the password. The [privacy policy](../advanced/companion-privacy.md) lists what it stores and what it sends to b4.

## Using several b4s {#several-b4s}

The extension can keep several b4s. The top of the settings page, from **b4 address** to **Log out**, always acts on the active one.

1. Once a b4 is connected, click **Add b4** on the settings page.
2. Enter a **Name**, which is optional, and the **b4 address**, then click **Add**. The new b4 becomes the active one, and the top of the page asks for its login when its web login is on.

With two or more saved, the settings page lists them under **Saved b4**, with **Rename** and **Remove**. A click on a row makes that b4 active. A b4 without a name is labelled by its host and port, such as `192.168.1.1:7000`. **Add**, **Save** and **Connect** stay disabled while a label would repeat another saved b4's, and the line under the field names that label.

In the extension's window, with two or more saved, the active b4's label at the top opens a menu with the saved b4s and **Open in b4**. Picking another b4 loads the window from that one.

![The top of the b4 Companion window with the menu of saved b4s open: Home with a check mark, Office, and Open in b4](/img/companion/20261218150100.png)

Each b4 keeps its own login. Switching to another b4 clears the blocked hosts the extension learned and the set picked last under **Add to**.

## Finding the sites that fail

The extension follows the requests of every tab. The number on its icon counts the sites of the open page whose requests failed, and its window lists them with the failed hosts under each site. b4's own address and local addresses are left out.

![b4 Companion listing three sites with failed requests, the open page's site under This site with No set covers it, and a line of blocked hosts, above the Add to field and the Add and Discovery buttons](/img/companion/20261218150000.png)

- The red label is the browser's error, such as **Connection reset**, **Timed out** or **Name not resolved**.
- **No answer yet** marks a site whose requests got no answer for 10 seconds. The browser can wait minutes before it reports a timeout.
- **1 of 3 requests failed** appears when part of the requests to the site loaded. The count covers the requests to every host of the site, while the hosts listed under the site are only those that failed or have no answer yet.
- The line under the site names the set that covers it, or reads **No set covers it**.
- **Set "Video" handles it for selected devices only** marks a set limited to [some devices](./devices.md#applying-one-set-to-some-devices) or [source addresses](../sets/targets.md#source-ips). The device with the browser may not be among them.
- **Set "Video" handles it by address** names the set that handled the site's latest connection through its [IP addresses](../sets/targets.md#ip-addresses). It appears when no set handles the site by name, and for a site another set lists when the set with the address has [IP priority](../internals/matching.md#ip-priority) on. The line may be missing until the site's next connection, such as a reload of the page.
- **Set "VPN" routes it** marks a site whose set sends its traffic through [an interface or a proxy](../sets/routing.md#traffic-routing).
- **IP and AS** lists the addresses b4 saw for the site's hosts, with their network (AS) and address range. The city and country appear when b4 has an [IPinfo token](../settings/integrations.md#ipinfo).

**This site** lists the site of the open page when none of its requests failed. Its line names the set that covers the site, if any, as plain text. Ticked, the site can be added to a set or sent to Discovery with the buttons at the bottom, like any other site.

Only the sites the page needs are worth ticking. A failed ad or statistics host does not stop a page from loading. **Hide** takes such a site off the list and off the number on the icon, on every page, and **Hidden sites** on the settings page brings it back.

A host that a set [blocks](../sets/blocking.md) fails on purpose. Such hosts are named on one line under the list, such as **Blocked by set "Ads": ads.example.net**, and are no longer counted on the icon once the window has shown them.

## Adding a site to a set

1. Tick the sites.
2. Pick the set under **Add to** and click **Add**.

The extension adds the site's domain, such as `example.net`, which covers its subdomains. When the domain moved out of another set, the result names that set. When the chosen set has a **Port Filter**, the domain can stay in the other set too, see [Moving a domain between sets](../sets/index.md#moving-domains).

A site that a set already handles can be ticked too. The field then reads **Move to** and the button **Move**, and the site's domain goes from the set that listed it to the chosen one. When another set still handles the site, for example through a geosite category, the result names that set. [Set order](../sets/index.md#set-order) describes which of several matching sets handles a site.

## Turning on a set

A site can be listed in a set that is turned off. The line under it then reads **Listed in set "News", which is turned off**. For a site with failed requests, **Turn on** on that line turns the set on in b4, for all of its sites. A set that blocks its sites has no **Turn on**. When another set handles the site by address, the line names that set instead and has no **Turn on**.

## Applying a community set

When no set covers a site with failed requests and b4's community catalogue has a set or a group of sets for it, the line under the site offers it with **Apply**, see [Applying community sets from b4 Companion](./companion-community.md).

## Running Discovery

When no set has a working strategy for a site, **Discovery** searches for one, see [Running Discovery from b4 Companion](./companion-discovery.md).

## Checking the result

After **Add**, **Move**, **Turn on** or **Apply**, and after a set is created or changed from a [Discovery result](./companion-discovery.md), **Reload and check** reloads the tab past the browser's cache. For each site it shows the failed requests before and after the reload and the requests that loaded, such as `6 → 0 failed, 40 loaded`. The line under the site then names the set that handles it. While the page is still loading, the card shows a bar, and its counts are not final.

When the server of the page itself answers with an error, the site's line reads **answers 403**, with the code the server sent: the connection works, and the page still did not load.

The card is kept while the tab stays on the same site, also when the extension's window closes. After a community set it can also have [**Try another**](./companion-community.md#try-another).

## Undoing a change

The result of **Apply**, **Turn on** and Discovery's **Create set** has an **Undo** button, and so does the **Reload and check** card that follows it. **Undo** deletes the set just created and returns the domains it took from other sets, or turns the set off again. After a [group](./companion-community.md#groups), it deletes every set the group created. A new set that was changed in b4 in the meantime is not deleted, and the result says so. When one set of a group was changed, none of its sets is deleted.

**Add** and **Move** have no **Undo**, and neither have **Add to** and **Apply to** on a Discovery result. They are reversed in b4.

## Keeping the window open

The extension's window closes on a click outside it. **Keep open**, the button next to the gear, moves it into a window of its own. That window belongs to the tab: it follows the tab from page to page, stays through a Discovery run and closes with the tab. **Open in b4** and the other links open in the tab's browser window.

## When it does not work

| Message | Cause and fix |
| --- | --- |
| **b4 does not answer at this address.** | The address is wrong, or the device is outside the network b4 serves. The address is the one b4's web interface opens at. **Retry** asks b4 again. With several saved b4s, another one can be picked in the [menu of saved b4s](#several-b4s) at the top. |
| **This b4 version does not accept changes from the extension. Update b4.** | b4 1.94.1 or earlier with the web login off. Updating b4, or [setting a login](../settings/security.md#authentication), fixes it. |
| **Log in to b4 in the settings.** | The web login was turned on, or the login was not used for 30 days. With a b4 version later than 1.95.3, a change of the username or password also ends the login. With b4 1.95.3 and earlier, a day without use or a restart ends it. An extension window opened afterwards shows its login form instead of this message. **Log in** there or on the settings page connects again. When another saved b4 at the same address is active, picking the right one in the [menu of saved b4s](#several-b4s) connects without a login. |
| **The extension did not see this page load.** | The page was open before the extension was installed, updated or turned on, or the site showed a copy it keeps in the browser. **Reload** on that line loads the page from the network. |
| **The extension's access to sites is limited.** | The browser's settings for the extension limit it to chosen sites or to a click on its icon. It sees a page's requests only with access to all sites. |
| **The NFQUEUE engine did not start.** or **The TUN engine did not start.** | b4's packet engine is not running, and no set is applied, see [When the engine does not start](../settings/core.md#when-the-engine-does-not-start). |
| **IPv6 traffic skips all sets.** | The router has IPv6, but in b4 **Enable IPv6 Support** is off or the firewall rules in place do not cover IPv6. A site that also answers over IPv6 is then reached past its set, see [IPv4 / IPv6](../settings/core.md#protocols). |
| **This strategy belongs to a community set group and is applied only with the whole group.** | The hub offers the set only inside a group, which b4's **Community** page applies, see [Applying a group](../community/applying.md#groups). |

When the site still fails after its set exists, the checks under [Unblocking a site](./unblock.md#when-it-does-not-work) apply.
