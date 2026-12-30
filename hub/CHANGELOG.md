# b4hub changelog

All notable changes to the b4hub community hub service are recorded in this file. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Releases are published from the `b4hub` repository; the router changelog is `changelog.md` at the repository root.

## [Unreleased]

## [1.14.0] - 2026-12-30

### Added

- Sets with **SNI Label Split**, which b4 1.97.0 can share, keep `fragmentation.combo.label_split` through the hub and are marked as needing b4 1.97.0. The console lists it as a split inside every part of the SNI.

### Changed

- A set whose fake packet is the single byte 0x16 is listed with the payload **one byte (0x16)** and no server name, not as a custom payload whose server name cannot be read.

### Removed

- **SNI mutation**, which b4 1.97.0 no longer has: `faking.sni_mutation` is left out of newly shared sets, and the console does not list the technique or its extra server names. Votes from b4 1.97.0 count for listed sets that still carry it. [#852](https://github.com/DanielLavrushin/b4/issues/852)

### Fixed

- In the comparison of two versions, a custom payload made of control bytes, such as the single byte 0x16, could not be read.

## [1.13.0] - 2026-12-22

### Added

- Sets with the switch that removes AAAA records from DNS answers, which b4 1.95.4 can share, keep `dns.strip_aaaa` through the hub and are marked as needing b4 1.95.4. ([#805](https://github.com/DanielLavrushin/b4/pull/805), thanks [@dps123](https://github.com/dps123))
- Sets with a separate QUIC or DNS query fragment order, which b4 1.95.4 can share, keep `udp.fragment_order` and `dns.fragment_order` through the hub and are marked as needing b4 1.95.4.

### Changed

- An approved mirror whose catalogue is more than two days older than the hub's leaves the list routers get with the next build, and returns once it has caught up.
- A shared set, alone or in a group, with an invalid target is refused, and the catalogue leaves such entries out of sets already on the hub.

### Security

- A mirror that relayed a shared set or a group could add content its author had not signed, and the hub stored it in the **Queue** as the author's.
- Password guesses sent to the console's API with HTTP Basic authentication were not limited. They share the sign-in form's limit of 10 attempts in 15 minutes, which counts a /24 or /48 network as one address.
- The container image shipped with outdated Alpine packages that have known vulnerabilities, among them OpenSSL, BusyBox and musl.

## [1.12.0] - 2026-12-07

### Added

- Telegram notifications can go to one topic of a forum group, set with the new **Topic id** field next to **Chat id**.

### Changed

- Routers from the next b4 release pick a network's provider from a Team Cymru answer by the hub's rule, the most specific prefix and then the lowest ASN, so the hub and a router's **DPI Detector** name the same provider; the hub's own choice is unchanged. ([#727](https://github.com/DanielLavrushin/b4/pull/727), thanks [@RyoKusnadi](https://github.com/RyoKusnadi))

### Fixed

- The console saved a Telegram chat id or bot token that Telegram rejects, and the hub then retried the failing digest every 30 minutes without end.

## [1.11.0] - 2026-11-28

### Added

- Set groups: a router running the next b4 release can publish a group of up to 10 sets as one record, and the catalogue lists the group while every one of its sets is listed. Each set is filed as an ordinary set or linked to a set already published; **Groups per key** under **Settings, Limits** allows 3 groups a day. A set a group brought is published with the catalogue status `grouped`, so routers before b4 1.94 neither list it nor offer it in **Discovery** on its own, while a set the group only links stays listed for everyone; the status appears with the next catalogue build, at once with **Build now** on the **Catalogue** page.
- Group votes: routers rate a listed group as a whole, and the catalogue carries the group's own score next to it, while the scores of its sets stay as they are. Group votes count against **Votes per key**, are kept for a year like set votes, wait on a mirror while the hub is down, and show in a key's counts and activity but not on **Feedback** or **Statistics**.
- The **Queue** shows a pending group as one item whose **Approve group** and **Reject group** also decide the sets this or an earlier version of the group brought, keeping on reject a set that a newer version or another group still uses, while sets it only links and **Hide group** leave set states alone. Each group has a page at `/admin/groups/<id>` with its score, a set's panel lists its groups, the sets of a group sit together on **Sets** in one band under the group's name, with an **In a group** filter and search by group title, and audit entries and the `b4hub moderate approve-group`, `reject-group`, `hide-group` and `restore-group` commands cover groups.
- **New sets in the queue** notifications announce a new group in one line, and webhook events of kind `group` carry the group id and its sets.

### Changed

- The pending count on the menu badge and the **Overview** counts a group once, not once per set it brought.
- The set list's tab is `?tab=` in the console address instead of `?group=`, so an older link opens the default tab.
- Votes are deleted a year after they arrive, so the device counts in the catalogue and the console's vote lists cover the last year.
- An author's votes on their own strategy count only in its worldwide score, not per provider or country. The console shows them as author votes in every set with that strategy.
- The ids of new sets no longer contain the time of the upload.
- **Last network** on the **Keys** page is the network of the newest vote, publication or complaint.
- The console's **Check** tells when a set's DNS redirect is on but has no resolver.

### Fixed

- A router on a network that two providers announce could count for either of them, because the lookup took whichever answer came first.
- A router behind a 6to4 or Teredo tunnel counted for the operator of the tunnel's relay.
- Hiding and restoring a set without counted votes removed its **stale** mark in the console for 60 days.
- A share whose `derived_from` named a version above 2147483647 made the whole catalogue unreadable to b4 on 32-bit routers once the set was approved.
- Deleted rows stayed readable in the database file until their space was used again. Rows deleted before the update still do.

### Security

- The lookup of a router's provider sends Team Cymru only the /24 or /48 network instead of the full address.
- A set's resolver address with a personal path, a query or a login in it was stored and published whole. A version stored before this one with such an address is never listed and cannot be approved: run **Check** on a pending one and save; a rejected one, or one hidden from the catalogue, has to be published again by its author.
- The address of a custom geodata source in a set that b4 1.93.0 or earlier shared, with any login or token in it, was stored and published whole.
- The public catalogue listed provider and country scores that came from a single device, though no router shows a score below two devices. These scores and the addresses above leave it with the next build, within a day or at once with **Build now** on the **Catalogue** page, and the older files kept next to it go with the two builds after that.

## [1.10.0] - 2026-11-20

### Changed

- The console's **Check** treats `targets.use_collected_ips` and `tcp.wssize_reuse`, b4's new **Use collected IPs** and **Reuse WSSIZE connection** set options, as private fields that are never shared, and lists them under **Stripped fields** when the **Full set JSON** changes one from its default.
- Set cards name the built-in fake payload 3 `vk`, after b4 replaced its DuckDuckGo ClientHello with one for `vk.com`. [b4#648](https://github.com/DanielLavrushin/b4/issues/648)
- Links in the console are yellow everywhere, including the set, key and mirror names that open their details.

## [1.9.0] - 2026-11-15

### Added

- Sets whose **Real TCP window (wssize)** removes the Window Scale option, the choice b4 1.91.1 adds, keep `tcp.wssize.strip_scale` through the hub and are marked as needing b4 1.91.1. The console lists it with the technique.

## [1.8.0] - 2026-11-14

### Added

- Sets with a Disorder **Split Position** or the **In Order** shuffle mode, the set options b4 1.91.0 adds, keep them through the hub and are marked as needing b4 1.91.0. Set cards show the position.

### Fixed

- Set cards named the Google and DuckDuckGo fake payloads `default` and `default2`, unlike b4 and its AI tools. [b4#538](https://github.com/DanielLavrushin/b4/issues/538)

## [1.7.0] - 2026-11-13

### Added

- Sets with **Real TCP window (wssize)**, the set option b4 1.91.0 adds, keep `tcp.wssize` through the hub and are marked as needing b4 1.91.0. The console lists the technique with its window, scale and cutoff, and a search for `wssize` finds these sets.

### Changed

- The console's **Check** treats `dns.upstreams`, the resolver list b4 1.91.0 adds, as a private field that is never shared, and lists it under **Stripped fields** when the **Full set JSON** carries one.

## [1.6.0] - 2026-11-06

### Changed

- The console's **Check** treats `targets.ip_priority`, the set switch b4 1.90.0 adds, as a private field that is never shared, and lists it under **Stripped fields** when the **Full set JSON** turns it on.

### Fixed

- Telegram notifications repeated `Bad Request: chat not found`, because the chat id field did not explain the ids of supergroups, forums and channels, and the new id Telegram names after a group becomes a supergroup was discarded.

## [1.5.0] - 2026-10-21

### Added

- Sets without targets that handle only calls, which b4 1.88.0 can share, are accepted and marked as needing b4 1.88.0, unless they also filter TCP ports. Set cards show their calls, such as `Calls: Discord app, Browsers`, and search finds them by `discord` or `stun`.

## [1.4.0] - 2026-10-12

### Added

- Sets with the switch that removes ECH keys from DNS answers, which b4 1.87.0 can share, keep `dns.strip_ech` through the hub and are marked as needing b4 1.87.0.

## [1.3.0] - 2026-09-27

### Added

- Whole-set, bulk and report moderation: a set can be withdrawn and reinstated, a listed version's title and description edited, up to 200 versions decided at once, and reports go through an inbox as open, dismissed or handled.
- A console built for reviewing, with sets shown as cards like the router's, sortable paged lists, a linkable panel for every set and key, and a test tag that keeps a key's votes out of published scores.
- **Statistics**, **Audit log** and a **Health** card on **Overview** show daily activity, the spread of scores, where votes come from, every moderation action and what needs attention.
- Notifications to Telegram or a webhook with a digest of new sets, reports, automatic hides, failed builds and new mirrors, set up in the console or with `B4HUB_TELEGRAM_TOKEN`, `B4HUB_TELEGRAM_CHAT`, `B4HUB_WEBHOOK_URL` and `B4HUB_WEBHOOK_SECRET`.
- A restart after an outage or a database restore refuses to publish a catalogue that drops the mirrors, goes backwards or replaces the published one from a new database. `--new-database` on `serve` and `build` confirms an intended new database.

### Changed

- Moderation actions return at once, and a background build starts 1.5 seconds after the last change and no later than 10 seconds after the first, with failed builds and a build history on **Overview** and **Catalogue**. `b4hub moderate` covers sets, keys, reports, mirrors, builds and the audit log.
- A ban is a reversible quarantine: a banned key's sets leave the catalogue and its votes and reports stop counting until the ban is lifted.
- A mirror answers routers within their wait while the hub is down, and checks, limits and signs what it passes on, with its queue capped by `--queue-limit` (5000 by default, 0 for none). A vote relayed by an approved mirror counts only in the overall score, and its complaint never counts toward the automatic hide.

### Fixed

- A signed vote or complaint could be counted twice under a re-encoded signature.

## [1.2.0] - 2026-09-26

### Added

- Sets with ASN targets, which b4 1.83.0 can share, count as targets in the duplicate and no-targets checks and show as `AS15169` in the console and its search. A set with more than 50 ASNs is flagged `too_many_asns`.

## [1.1.0] - 2026-09-19

### Added

- The **Mirrors** page and `b4hub moderate mirrors` show the b4hub version each mirror reported, refreshed when the mirror starts and once a day.

## [1.0.0] - 2026-09-18

### Added

- A pending set can be edited in the moderation console before approval, with the same checks as a fresh share and the received version kept for comparison. The domain check flags entries that can never match, entries covered by a shorter one, duplicates and a `www.` entry without its apex, with a one-click tidied list.

### Changed

- b4hub is versioned and released on its own from the `b4hub` repository, and the binary reports the b4 source tree it was built from.

[unreleased]: https://github.com/DanielLavrushin/b4hub/compare/v1.14.0...HEAD
[1.14.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.13.0...v1.14.0
[1.13.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.12.0...v1.13.0
[1.12.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.11.0...v1.12.0
[1.11.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.10.0...v1.11.0
[1.10.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.9.0...v1.10.0
[1.9.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.8.0...v1.9.0
[1.8.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.7.0...v1.8.0
[1.7.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.6.0...v1.7.0
[1.6.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.5.0...v1.6.0
[1.5.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.4.0...v1.5.0
[1.4.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.3.0...v1.4.0
[1.3.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/DanielLavrushin/b4hub/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/DanielLavrushin/b4hub/releases/tag/v1.0.0
