---
name: b4-lab
description: >-
  Test a b4 change on another kernel or userland in a QEMU guest from toolkit/labs - which rung a question belongs on (namespace tests, a lab guest, a test box), starting a guest, running the netns tests there against main (lab test, lab ab), running the real binary, reading the results, adding a guest, and what a lab cannot prove. Use when a change adds, deletes or reorders ip rules, routes or firewall rules and has to hold on old kernels or an old iptables, when asked for a smoke test without a real router, when a report names a kernel or an iptables version the development machine does not have, when a question is about b4 in a MikroTik RouterOS container (the routeros guest: RouterOS CHR with the community b4 container; routeros-arm32 for a 32-bit ARM MikroTik, whose kernel has no ipset, nftables, NFQUEUE or TPROXY), when a question is about b4's TUN engine on a router without NFQUEUE or with a vendor userland such as the Xiaomi BE7000 (the be7000 guests: that firmware's root filesystem on an arm64 5.4 kernel), and before saying that a kernel-version case cannot be tested.
argument-hint: "<guest> [test pattern]"
---

# Labs

`toolkit/labs` boots real kernels under QEMU. `toolkit/labs/README.md` is the reference for
the `lab` script; this file is how to use it for a b4 change.

## Pick the rung

Start on the lowest rung that can show the thing. A result from one rung does not stand for
another.

| Rung | Shows | Cannot show |
| --- | --- | --- |
| `make test-netns` | Rules and traffic on the development machine's kernel, in seconds | Another kernel, iptables or iproute2 |
| A lab guest | A real old kernel and userland, the real binary | Vendor firmware, a real DPI, hardware offload |
| A test box (`b4-deploy`) | The firmware's own quirks, real traffic | Anything quick or repeatable |
| A censored network (`b4-field-test`) | Whether a strategy gets through | Rule logic |

## Guests

| Guest | Kernel | Userland | What differs there, measured |
| --- | --- | --- | --- |
| `debian8` | 3.16 | iptables 1.4.21, iproute2 3.16, ipset 6.23 | `ip rule add` takes an identical rule a second time. No `/proc/thread-self` |
| `debian9` | 4.9 | iptables 1.6.0, iproute2 4.9, ipset 6.30 | `ip rule add` refuses a duplicate with `File exists` |
| `routeros` | 5.6.3, RouterOS 7.25.1 CHR | The MikroTik community b4 container, iptables 1.8.13 legacy, iproute2 | Every new netns starts with `local` at 200; no `dummy`, `macvlan`, `vlan`, `gre` links; no iptables `socket` match or `TPROXY` target; no `/proc/net/nf_conntrack` |
| `be7000` | 5.4 arm64 (emulated) | Xiaomi BE7000 stock firmware 1.1.16 root filesystem as a chroot: iptables 1.6.2 legacy, BusyBox 1.25.1, iproute2 5.11, musl | Only the firmware's netfilter modules, so no `xt_NFQUEUE`, `xt_hashlimit`, `ip6table_raw`; the vendor MARK target (`--set-mark-return`, 16-byte rules) through a matching `xt_mark`; no `/proc/net/nf_conntrack` in the guest kernel, unlike the router |
| `be7000-noconnbytes` | as `be7000` | as `be7000` | No `xt_connbytes`, so the TUN engine takes the whole default route |
| `routeros-arm32` | 5.4 arm64 (emulated) | The community MikroTik container for `linux/arm/v7` as a chroot: iptables 1.8.13 legacy, ipset 7.24, 32-bit ARM programs | Only RouterOS 7.25.3 ARM's netfilter modules: no `ip_set`, `xt_set`, `TPROXY`, `socket`, `nf_tables`, NFQUEUE, NFLOG, so `ipset create` fails with `Kernel error received: Invalid argument` and no routing set installs |
| `routeros-arm32-full` | as `routeros-arm32` | as `routeros-arm32` | Every module kept: the control |

On `debian8` and `debian9`, `ip rule del fwmark V lookup T` without a mask deletes a rule stored as `V/<mask>`,
`nft` is not installed (tests of the nftables backend skip or fail), and `iptables-legacy` is
a wrapper around the only iptables.

## Run the tests

```sh
toolkit/labs/lab up debian8
toolkit/labs/lab ab debian8 'TestNetnsAPolicyRule|TestNetnsARebuilt'
toolkit/labs/lab ab debian9 'TestNetnsAPolicyRule|TestNetnsARebuilt'
toolkit/labs/lab down debian8
```

- **Use `ab`, not `test`.** About twenty netns tests fail on `debian8` and ten on `debian9`
  on main as well. `ab` builds the checkout's tests twice, as they are and with every changed
  non-test Go file under `src/` taken from `origin/main`, runs both in the guest and lists
  what fails only on one side. A new test that fails only on the base there is the proof a fix
  needs.
- **Exit status 2 is not a result.** It means a run did not finish (a crash, a lost
  connection), so the counts are partial and `ab` compared nothing. Read the log it names.
- **Give it a pattern.** A traffic test run inside the whole suite on these kernels loses a
  few connections with nothing changing, from state earlier tests leave in the namespace. A
  traffic test has to measure a quiet phase first and skip when it is not clean; run it on its
  own pattern for the number.
- From a worktree, run that worktree's `toolkit/labs/lab`, or point any copy at it with
  `B4_LAB_REPO=<path>`. `LAB_BASE` changes the base, `LAB_PKG` the package (`./nfq/`,
  `./ctnl/`).
- The first `lab up` of a guest downloads its image (about 700 MB) into `~/.cache/b4-lab`;
  later starts reuse it. A running guest is given 2 GB of memory: `lab down` it when done.
- In a worktree session every command has to be one plain call. `lab run <name> <script>`
  pipes a local script into the guest as root, so a scenario goes into a script file.

## The RouterOS guest

For MikroTik questions: b4 in the community container on RouterOS, as users run it, where the
TUN engine runs when the router has no NFQUEUE. `lab up routeros` builds it from RouterOS CHR in about two
minutes with KVM (`toolkit/labs/README.md`, "The RouterOS guest").

- `lab ssh`, `run`, `push`, `pull`, `test` and `ab` reach root inside the container.
  `lab ros routeros '<RouterOS command>'` reaches RouterOS itself, for the firewall, a
  sniffer or `/log print`; the REST API answers on the instance's port plus two.
- `lab test` and `lab ab` run there like on the Debian guests: `LAB_PKG=./tun/ toolkit/labs/lab
  test routeros`. About 85 tables tests fail there on main as well, so use `ab` for tables.
- b4 is the image's OpenRC service with `/etc/b4/b4.json`. Push a build, `cp` it over
  `/bin/b4`, `rc-service b4 restart`; the web UI and API are on the instance's port plus three.
- A content rule in RouterOS's forward chain plays the DPI for the container (README), so
  Discovery and the watchdog can run end to end there, slowly, through the internet.
- It is CHR on x86 and the container image is a third-party build: a result there is about
  RouterOS's kernel and the image, not about an ARM router's hardware.

## The BE7000 guest

For a question about b4 on a TUN-only router with a vendor userland: the Xiaomi BE7000 stock
firmware's root filesystem in a chroot on an arm64 5.4 kernel (`toolkit/labs/README.md`, "The
BE7000 guest"). `lab test` and `lab ab` run the tests inside the chroot, so they call the
firmware's iptables 1.6.2 and BusyBox; `LAB_PKG=./tun/` is the package that matters there.
Run b4 with `scripts/b4-netns.sh --root /xiaomi`, built with `GOARCH=arm64`.

- The CPU is emulated: the first `lab up` takes a long while, and a run is slow.
- `be7000-noconnbytes` is the same guest without `xt_connbytes`, where the TUN engine takes the
  whole default route.
- It cannot show Qualcomm's other kernel patches, the NSS/ECM offload or Xiaomi's own services
  and their firewall reloads. A result that depends on those needs a real box.

## The RouterOS ARM32 guest

For a question about b4 on a 32-bit ARM MikroTik (the community container's `linux/arm/v7`
build), where RouterOS ships no `ip_set`, `xt_set`, `nf_tables`, NFQUEUE or NFLOG and, on every
architecture, no iptables `TPROXY` or `socket` match (`toolkit/labs/README.md`, "The RouterOS
ARM32 guest"). MikroTik has no 32-bit ARM CHR, so this is a stand-in: the `be7000` guest's
arm64 kernel with RouterOS ARM's module list, and the image's root filesystem at `/mikrotik`.

- Run a scenario on `routeros-arm32` and on `routeros-arm32-full`; only the difference is a result.
- `lab test` and `lab ab` build 32-bit ARM test binaries (`GUEST_TEST_GOARCH=arm`) and run them
  in the chroot. Build b4 with `GOARCH=arm GOARM=7` and run it with
  `scripts/b4-netns.sh --root /mikrotik --uplink`.
- It cannot show MikroTik's kernel patches; the `routeros` guest shows those on x86.

## Run the real binary

When the question is what the service does over time (the monitor, a rebuild, a restart), run
the binary: `scripts/b4-netns.sh` starts it in a namespace of its own inside the guest. Give
it a config with its own `system.logging.directory` and a short
`system.tables.monitor_interval`, and drive it from a script through `lab run`: build the
interfaces, start b4 in the background, read rule counts, delete a rule by hand and wait for
it, save a set through the API to force a rebuild, count again.

- Start a second instance for a long run, `lab up debian8 d8long`, so the first stays free
  for tests.
- Count what leaks after routing: a capture on the fake uplink's peer interface, or a counter
  in mangle `POSTROUTING`. An `-o` match in filter `OUTPUT` still shows the interface chosen
  before mangle rerouted the packet.
- A connection loop from the router side stays under 200 connections a second, the rate guard
  of a proxy set's `_out` chain; above it the excess leaves unmarked by design.
- Run the same scenario with a binary built from main. A scenario that cannot tell the two
  apart proves nothing.

## What a lab cannot show

Merlin's and KeeneticOS's own firewall rewrites, Broadcom's flow cache, a firmware `ip` that
differs from iproute2, ARM MikroTik hardware, and anything about a real DPI. Say which rung a result comes from, and take
the question to a test box when it is about those.

## Adding a guest

Add one when a real question needs it, not ahead of time: a cloud image with a pinned
checksum, the seed kind it reads, a provision script, or `GUEST_KIND=routeros` for another
RouterOS version, which needs one full `lab up` because RouterOS's REST paths change between
versions (`toolkit/labs/README.md`, "Adding a guest"). Put what was measured on it in the README's guest table and in the table above.
