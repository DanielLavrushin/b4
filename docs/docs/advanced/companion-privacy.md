---
title: b4 Companion privacy policy
description: What the b4 Companion browser extension records, where it keeps it and where it sends it.
---

b4 Companion is the browser extension for b4, published in the Chrome Web Store, Microsoft Edge Add-ons and addons.mozilla.org. It talks only to the b4 address entered on its options page, which is a router or server of the person who installs it. The b4 developers receive nothing from it.

## What the extension records

For each open tab, the extension records the address of the page and the host names of the requests the page made, with the number of failed and successful requests per host and the type of the last error, such as a timeout or a refused connection.

These records stay in the browser's session storage. They are deleted when the tab closes, when the tab opens another page, and when the browser closes.

## What the extension stores

- The b4 address entered on the options page.
- After a sign-in to b4, the login token b4 returns. The username and password go to b4 once, at sign-in, and are not stored.

Both stay in the extension's local storage until the extension is removed. The token is also deleted when the address changes, on a sign-out, and when b4 no longer accepts it.

## What the extension sends

Every request goes to the b4 address on the options page, and nowhere else:

| When | What is sent |
| --- | --- |
| The extension's window opens | The host names that failed on the open page, to show which b4 sets cover them. Requests for the list of sets, the b4 version, the sign-in state and a running **Discovery**. |
| A site is added to a set | The site's domain names and the chosen set. |
| **Discovery** runs for a site | The site's host names as `https://<host>/` addresses, and the chosen set. Full page addresses are never sent. |
| Sign-in | The username and password, in exchange for a login token. |

The extension has no analytics, no advertising and no tracking, shares data with no third party and loads no code from the network.

## Permissions

| Permission | Used for |
| --- | --- |
| `webRequest` | Seeing which requests in a tab failed and with which error. |
| Access to all sites | Receiving those request events for every site, and reaching the b4 address on the options page. |
| `storage` | Keeping the b4 address, the login token and the per-tab records. |

Firefox lists two data types when the extension is installed: browsing activity, which is the host names above, and authentication information, which is the b4 sign-in. Both go only to the b4 address on the options page.

## Contact

Questions about this policy go to the [b4 issue tracker](https://github.com/DanielLavrushin/b4/issues).
