---
title: b4 Companion privacy policy
description: What the b4 Companion browser extension records, where it keeps it and where it sends it.
---

b4 Companion is the browser extension for b4, published in the Chrome Web Store, Microsoft Edge Add-ons and addons.mozilla.org. It talks only to the b4 address entered on its options page, which is a router or server of the person who installs it. The b4 developers receive nothing from it. How the extension is set up and used is described in [b4 Companion browser extension](../guides/companion.md).

## What the extension records

For each open tab, the extension records the address of the page and the host names of the requests the page made, with the number of failed and successful requests per host, the type of the last error, such as a timeout or a refused connection, and the start time of each request that has no answer yet. For requests that loaded, it also records the server's IP address, up to four per host.

These records stay in the browser's session storage. They are deleted when the tab closes, when the tab opens another page, and when the browser closes.

When **IP and AS** is open under a site, the extension reads b4's connection log, which lists the connections of every device b4 handles, to find the addresses b4 saw for the page's hosts. The host names and addresses taken from the log stay in the memory of the extension's window and are dropped when the window closes. Only the addresses of the page's hosts are shown. The network, address range and location found for each address stay in session storage until the browser closes.

## What the extension stores

- The b4 address entered on the options page.
- After a sign-in to b4, the login token b4 returns. The username and password go to b4 once, at sign-in, and are not stored.
- The sites hidden with **Hide**.
- The host names a b4 set blocks, found on the pages where the extension's window was open, each with that set, up to 500.
- The set chosen last under **Add to**.

All of it stays in the extension's local storage until the extension is removed. The token is also deleted when the address changes, on a sign-out, and when b4 no longer accepts it. The blocked hosts and the last set are deleted when the address changes, and a blocked host when its set no longer blocks it. A hidden site is deleted under **Hidden sites** on the options page.

## What the extension sends

Every request goes to the b4 address on the options page, and nowhere else:

| When | What is sent |
| --- | --- |
| The extension's window opens | The host names that failed or got no answer on the open page, and the host name of the page itself, to show which b4 sets cover them. For a site no set covers, one of its host names, to search b4's copy of the community catalogue. Requests for the list of sets, the b4 version, the sign-in state and a running **Discovery**. |
| A site is added or moved to a set | The site's domain names and the chosen set. |
| **Turn on** on a turned-off set | The id of the set. |
| **Apply** on a community set | The id of the community set. |
| **Discovery** runs for a site | The site's host names as `https://<host>/` addresses, and the chosen set. Full page addresses are never sent. |
| **IP and AS** opens under a site | The site's host names, to get the addresses from the DNS answers b4 kept for them. A request for b4's connection log, open while the section is open. Each address, to get its network (AS) and address range, and its city, country and host name when b4 has an **IPinfo** token. |
| Sign-in | The username and password, in exchange for a login token. |

The extension has no analytics, no advertising and no tracking, shares data with no third party and loads no code from the network.

For **IP and AS**, b4 itself contacts two services: RIPEstat for the network and address range of an address, and IPinfo for its location and host name when an IPinfo token is set in b4. They receive the address, never the page or its host names, and b4 sends them no private or reserved address. b4 keeps the addresses from the DNS answers it handles for 30 minutes, in memory.

b4 searches for a community set in its own copy of the catalogue, so the host name is not sent to the Community Hub. While the Community Hub is on in b4, b4 itself contacts the hub in two cases. **Apply** on a set marked **needs payload** requests the payload file. A **Discovery** run can sync the catalogue and request the payload files of the community sets it tests. The default hub, `hub.b4core.app`, is run by the b4 developers. The hub or a mirror sees the router's public address and b4 version in these requests, see [What leaves the router](../community/index.md#what-leaves-the-router).

**Open in b4** and the number of other community sets open a page of b4 in a new tab. The address of the **Community** page carries the site's host name.

## Permissions

| Permission | Used for |
| --- | --- |
| `webRequest` | Seeing which requests in a tab failed and with which error, which have no answer yet, and the server address of those that loaded. |
| Access to all sites | Receiving those request events for every site, and reaching the b4 address on the options page. |
| `storage` | Keeping the b4 address, the login token, the hidden sites, the blocked hosts, the set chosen last, the per-tab records and the **IP and AS** results. |

Firefox lists two data types when the extension is installed: browsing activity, which is the host names and server addresses above, and authentication information, which is the b4 sign-in. Both go only to the b4 address on the options page.

## Contact

Questions about this policy go to the [b4 issue tracker](https://github.com/DanielLavrushin/b4/issues).
