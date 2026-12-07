# b4 Companion changelog

All notable changes to the b4 Companion browser extension are recorded in this file. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). The router changelog is `changelog.md` at the repository root.

## [Unreleased]

### Added

- **IP and AS** under a failing site lists the addresses b4 saw for its hosts, with their network (AS) and address range, and their country and city when b4 has an **IPinfo** token.
- A site whose requests get no answer for 10 seconds is listed and counted on the toolbar badge with **No answer yet**, without waiting for the browser's own timeout.

## [1.0.0] - 2026-12-06

### Added

- The extension lists the sites that failed to load on the open page, adds them to a b4 set and runs **Discovery** for them. [#758](https://github.com/DanielLavrushin/b4/issues/758)
