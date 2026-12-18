---
title: b4 Companion privacy policy
description: What the b4 Companion browser extension records, where it keeps it and where it sends it.
---

b4 Companion is the browser extension for b4, published in the Chrome Web Store, Microsoft Edge Add-ons and addons.mozilla.org. It talks to the b4 address saved in it, which is a router or server of the person who installs it. With several b4s saved, it talks only to the address of the active one. Before an address is saved, it can also ask the page in the open tab whether it is b4, see [What the extension sends](#what-the-extension-sends). The b4 developers receive nothing from it. How the extension is set up and used is described in [b4 Companion browser extension](../guides/companion.md).

## What the extension records

For each open tab, the extension records the address of the page and the host names of the requests the page made, with the number of failed and successful requests per host, the type of the last error, such as a timeout or a refused connection, and the start time of each request that has no answer yet. For requests that loaded, it also records the server's IP address, up to four per host, and for the page itself the status code of the server's answer, such as 403.

These records stay in the browser's session storage. They are deleted when the tab closes, when the tab opens another page, and when the browser closes.

The extension's window keeps more records of a tab in session storage:

- the id of a **Discovery** run started from the tab, with the names of the sets made from its result;
- the result card that offers **Undo**, or the **Reload and check** card: the site, the saved b4 it was made with, the names and ids of the sets, the domains moved between sets and the request counts. After **Apply** on a community set or group, also its id and the ids and titles of the other community sets and groups found for the site;
- the id of the tab's **Keep open** window.

They are deleted when the tab or the browser closes. A card is also deleted when it is closed, and when the extension's window next shows another site in the tab. While another saved b4 is active, the card is kept but not shown. Another successful action in the tab, or a **Discovery** run started there, deletes it. Otherwise it shows again once the b4 it was made with is active and the tab is still on the same site.

While **IP and AS** is open under a site, the extension reads b4's connection log, which lists the connections of every device b4 handles. It also reads the log while a site in its window, the open page's site included, is not handled by a set that lists it, and while a turned-on set in b4 has **IP priority** on. When b4 reports that its packet engine did not start, only **IP and AS** opens the log. It takes from the log the addresses b4 saw for the page's hosts and the set that handled a host's latest connection by address. The host names, addresses and set names taken from the log stay in the memory of the extension's window and are dropped when the window closes. A **Keep open** window can stay open as long as its tab. Only the lines of the page's hosts are shown. The network, address range and location found for each address stay in session storage until the browser closes.

## What the extension stores

- The saved b4s, each with its address and its name, if one is given. An address is entered on the options page or taken from the open tab with **Use**.
- Which saved b4 is active.
- After a sign-in, the login token b4 returns, one for each saved b4. The username and password go to b4 once, at sign-in, and are not stored.
- The sites hidden with **Hide**.
- The host names a set of the active b4 blocks, found on the pages where the extension's window was open, each with that set, up to 500.
- The set chosen last under **Add to**.

All of it stays in the extension's local storage until the extension is removed. **Remove** on the options page deletes a saved b4 with its address, name and token. **Log out** deletes the token of the active b4 only. A token is also deleted when the address of its b4 changes. A token that b4 no longer accepts is deleted too, unless another saved b4 has the same address. The blocked hosts and the last set are deleted when the address changes and when another saved b4 becomes active. A blocked host is also deleted when its set no longer blocks it. A hidden site is deleted under **Hidden sites** on the options page.

## What the extension sends

Every request goes to the address of the active b4. The first row of the table is the one exception:

| When | What is sent |
| --- | --- |
| No b4 address is saved, and the extension's window opens on a tab titled like b4's web interface | Two requests to the address of that tab, for its version and sign-in state, to check that the tab shows b4. They carry no login token, no cookies and nothing about other tabs. |
| The extension's window opens | The host names that failed or got no answer on the open page, and the host name of the page itself, to show which b4 sets cover them. For a failing site no set covers, one of its host names, to search b4's copy of the community catalogue. Requests for the list of sets, the b4 version, the sign-in state, the state of b4's packet engine and a running **Discovery**. While a site in the window, the open page's site included, is not handled by a set that lists it, or a turned-on set in b4 has **IP priority** on, an open request for b4's connection log, unless b4 reports that its packet engine did not start. |
| The extension's window stays open | The same host names for the hosts that fail later. In a **Keep open** window this covers every page the tab opens while the window is open, and the requests repeat each time the window gets the focus. |
| A site is added or moved to a set | The site's domain names and the chosen set. |
| **Turn on** on a turned-off set | The id of the set. |
| **Apply** on a community set or group | The id of the community set or group. |
| **Undo** | The id of the set to turn off, or the ids of the sets to delete: one set, or every set of a group. For deleted sets, the domains to return and the sets they came from. |
| **Try another** | What **Undo** sends for the set or group applied last, then the id of the next community set or group. |
| **Discovery** or **Run again** starts a run | The site's host names as `https://<host>/` addresses, and the chosen set. Full page addresses are never sent. |
| A **Discovery** run ends | The host names the run found on the sites' pages, to show which b4 sets cover them, and the strategy it found, to find the sets that use it. b4 produced both. |
| **Create set**, **Add to** or **Apply to** on a Discovery result | The strategy, the sites and the page hosts of the run's result, and the set to add to or change. |
| **IP and AS** opens under a site | The site's host names, to get the addresses from the DNS answers b4 kept for them. A request for b4's connection log, open while the section is open. Each address, to get its network (AS) and address range, and its city, country and host name when b4 has an **IPinfo** token. |
| Sign-in | The username and password, with a request for a session that ends after 30 days without use, in exchange for a login token. |

**Reload and check** and **Reload** reload the tab past the browser's cache, and **Try another** can reload it the same way after its requests. The reload sends nothing to b4.

The extension has no analytics, no advertising and no tracking, shares data with no third party and loads no code from the network.

For **IP and AS**, b4 itself contacts two services: RIPEstat for the network and address range of an address, and IPinfo for its location and host name when an IPinfo token is set in b4. They receive the address, never the page or its host names, and b4 sends them no private or reserved address. b4 keeps the addresses from the DNS answers it handles for 30 minutes, in memory.

b4 searches for a community set in its own copy of the catalogue, so the host name is not sent to the Community Hub. While the Community Hub is on in b4, b4 itself contacts the hub in two cases. **Apply** or **Try another** on a community set that needs a payload file, alone or in a group, requests that file. A **Discovery** run can sync the catalogue and request the payload files of the community sets it tests. The default hub, `hub.b4core.app`, is run by the b4 developers. The hub or a mirror sees the router's public address and b4 version in these requests, see [What leaves the router](../community/index.md#what-leaves-the-router).

**Open in b4** and the number of other community sets open a page of b4 in a new tab. The address of the **Community** page carries the site's host name.

## Permissions

| Permission | Used for |
| --- | --- |
| `webRequest` | Seeing which requests in a tab failed and with which error, which have no answer yet, the server address of those that loaded and the status code of the page's own answer. |
| Access to all sites | Receiving those request events for every site, reading the address and title of the open tab, and reaching the addresses of the saved b4s or, before one is saved, the tab that shows b4. |
| `storage` | Keeping the saved b4s with their addresses, names and login tokens, the hidden sites, the blocked hosts, the set chosen last, the per-tab records and the **IP and AS** results. |

Firefox lists two data types when the extension is installed: browsing activity, which is the host names and server addresses above, and authentication information, which is the sign-in to each saved b4. Both go only to the address of the active b4.

## Contact

Questions about this policy go to the [b4 issue tracker](https://github.com/DanielLavrushin/b4/issues).
