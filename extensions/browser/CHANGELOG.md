# b4 Companion changelog

All notable changes to the b4 Companion browser extension are recorded in this file.

## [Unreleased]

### Added

- The popup and the settings page are in Turkish when the browser's language is Turkish.

## [1.4.0] - 2026-12-19

### Added

- The settings page keeps several b4 addresses under **Saved b4**, each with its own name and login, and the b4 chip in the popup's header switches between them.

### Changed

- With b4 later than 1.95.3, a login stays valid for 30 days without use and across restarts of b4.
- The **This site** row of a site that loads names only the set that covers it, if any, without a community set offer or **Turn on**.

### Fixed

- A site that a set took by its address could read as handled by, or listed in, another set, with **Turn on** when that set was turned off.

## [1.3.1] - 2026-12-14

### Added

- A **Discovery** result that uses the strategy of one of the router's sets is labelled **Strategy of set** with that set's name.
- When a set in b4 already uses the strategy **Discovery** found, the card offers **Add to** with that set's name next to **Create set**.
- **Create set**, **Add to** and **Apply to** on a **Discovery** result also add the page hosts the run found to need the strategy. The card shows their count.
- **Run again** on a **Discovery** result that kept no set, or that a change of firewall rules interrupted, starts the run again with the same addresses.
- The popup shows a notice when b4's engine did not start, and when IPv6 traffic skips all sets while a set handles a failing site. **Open in b4** on the notice opens the engine settings.
- The row of a failing site says when its set handles it for selected devices only, and names the set that handled its latest connection by address when no set lists the site.
- **Keep open** in the popup's header opens the popup in a window of its own for the tab. The window stays open across a reload of the page and a **Discovery** run, and closes with the tab.
- **Undo** on the result card of **Apply**, **Create set** and **Turn on** deletes the set just created, or turns the set off again, and returns the sites it took from other sets. The card is shown again when the popup is reopened.
- With no address saved and b4's web interface open in the tab, the popup offers that address with **Use**. The settings page opens when the extension is installed.
- When a failing site has no set and the **Community Hub** is off in b4, the popup says so, with **Open in b4** to the hub's switch.
- When a set group from b4's **Community Hub** covers a site that no set covers, the popup names the group ahead of a single set: **Apply** creates all its sets in b4, and **Undo** deletes them.
- **Try another** on the **Reload and check** card of a community set that left the site failing deletes that set, applies the next community set or group that covers the site, and reloads the page again.

### Changed

- The **Reload and check** card stays when the popup is closed: reopening the popup on the same site shows its counts again.

### Fixed

- **Reload and check** counted answers taken from the browser's cache as loaded, and read a page as loaded when its server answered with an error such as 403.
- The popup said no request had failed on a page whose load the extension had not seen, such as a page opened before the extension was installed, and when the extension's site access was limited in the browser.
- While b4 did not answer, the popup showed only a spinner until the browser gave up on the connection.
- A failing site whose set routes its traffic had no **Discovery** in its row and a disabled **Discovery** at the bottom, with no reason given.
- The **Reload and check** card turned red after 10 seconds without an answer, and green on the first answers, while the page was still loading.
- When **Discovery** for a set found that the set's own strategy works once the DNS answer is corrected, its result read **one strategy covers every address** with no **Apply to**.

## [1.2.0] - 2026-12-09

### Added

- A failing site that a set already handles has a checkbox too: **Move to** and **Move** put it into the chosen set and take it out of the old one. The result names a set that still handles the site.
- **This site** lists the site of the open page when none of its requests failed, so it can be added to a set or sent to **Discovery** as well.
- For a site that no set covers, the popup names a set from b4's **Community Hub** that covers it, and **Apply** creates that set in b4. When other sets cover it too, their count opens the list in b4.
- **Turn on** in the row of a site listed in a turned-off set turns that set on in b4.
- A host that a b4 set blocks on purpose is shown on one line with the name of the set, outside the failing sites. The toolbar badge leaves such a host out once the popup has listed it.
- **Hide** in a failing site's row takes the site off the list and the toolbar badge on every page. The settings page lists the hidden sites and can bring each one back.

### Changed

- In a failing site's row, **IP and AS** and **Discovery** are text buttons at the right, and a long list of hosts is cut to one line with the count of the rest.
- **Add to** opens on the set chosen last time, and otherwise on the first set that does not block.

### Fixed

- b4's own web interface and other local addresses, such as `192.168.1.1` or `localhost`, were listed as failing sites when one of their requests failed.
- After **Stop and confirm**, the **Discovery** card stood still at the last count while b4 confirmed the strategy and checked the page's other hosts.

## [1.1.0] - 2026-12-07

### Added

- **IP and AS** under a failing site lists the addresses b4 saw for its hosts, with their network (AS) and address range, and their country and city when b4 has an **IPinfo** token.
- A site whose requests get no answer for 10 seconds is listed and counted on the toolbar badge with **No answer yet**, without waiting for the browser's own timeout.

### Changed

- **Stop and confirm** in a **Discovery** run that has found a strategy ends the search and confirms what it found, so it can still become a set; **Stop now** ends the run at once.
- The toolbar and store icon is the b4 mark without the square background, as in b4's web interface.

### Fixed

- A **Discovery** run that b4 dropped because the firewall rules changed during the search showed only **Open in b4**, with no reason why no set was offered.

## [1.0.0] - 2026-12-06

### Added

- The extension lists the sites that failed to load on the open page, adds them to a b4 set and runs **Discovery** for them. [#758](https://github.com/DanielLavrushin/b4/issues/758)
