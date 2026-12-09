# b4 Companion changelog

All notable changes to the b4 Companion browser extension are recorded in this file. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). The router changelog is `changelog.md` at the repository root.

## [Unreleased]

### Added

- A failing site that a set already handles has a checkbox too: **Move to** and **Move** put it into the chosen set and take it out of the old one. The result names a set that still handles the site.

### Changed

- In a failing site's row, **IP and AS** and **Discovery** are text buttons at the right, and a long list of hosts is cut to one line with the count of the rest.

### Fixed

- b4's own web interface and other local addresses, such as `192.168.1.1` or `localhost`, were listed as failing sites when one of their requests failed.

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
