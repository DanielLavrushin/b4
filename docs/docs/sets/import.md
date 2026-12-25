---
sidebar_position: 6
title: Importing sets
description: Adding sets on the Sets page from a set, a group or a shared set exported by b4, or from a zapret or byedpi command line or configuration file.
---

**Import** on the **Sets** page adds sets from one field, **What to import**. It takes a set, several sets, a group or a shared set exported by b4, and translates a byedpi or zapret command line or configuration file into sets. The line under the field says what b4 recognised.

![The Import sets dialog with the What to import field](/img/index/20261128190500.png)

## Importing b4 sets {#from-b4}

| Pasted | Comes from | Result |
| --- | --- | --- |
| One set | **Export** in the set's menu, see [Export](./index.md#export) | One set |
| Several sets | Exported sets one after another, or a JSON list of them | The sets in the same order, outside any group |
| A group | **Export group** in the group's menu | A new [group](./index.md#groups) with the same sets |
| A shared set | **Prepare shared set**, see [Sharing a set](./sharing.md) | One set, after the [import checks](./sharing.md#what-the-import-checks) |

1. Open **Sets** and click **Import**.
2. Paste the JSON into **What to import**, or click **Open file** and choose the exported file.
3. Check the line under the field. It names the sets b4 found, and their group when there is one.
4. Click **Import N sets**.

b4 saves the sets at once, at the top of the list. A set or group name already in use gets a number, such as `youtube 2`. The watchdog switch and [IP priority](./targets.md#ip-addresses) of an imported set start off. Links on the [Escalation](./escalation.md) tab are not exported and are set again after the import.

A warning names any payload file the sets use that this router does not have. Their fake packets use a built-in payload until the file is uploaded under the same name in [Settings > Payloads](../settings/payloads.md). A shared set brings its payload files with it.

An imported group is not linked to a community group, even when it was exported from one. A community group is added with **Apply group** on the **Community** page, see [Applying a group](../community/applying.md#groups).

## Importing from zapret or byedpi {#from-zapret-or-byedpi}

b4 reads a byedpi or zapret command line, or a whole configuration file, and turns it into sets. b4 is implemented independently of both tools, so the import translates each option: some land exactly, some approximately, and some have no counterpart. The report lists what became of each option.

### Requirements

- The command line or configuration file of byedpi (`ciadpi` 0.13 or 0.15 to 0.17) or zapret (`nfqws`). Any other tool is refused with a message that names it. zapret2 is refused too: it keeps its strategies in Lua scripts, not in options.
- The domains the source tool works on. A host list is a file on the other machine, and the import cannot read it.

### Setup

1. Open **Sets** and click **Import**.
2. Paste the source into **What to import**, or click **Open file** and choose the configuration file. The field accepts:
   - an option list, such as `-Ku -a1 -An -s1+s`, with or without the program name;
   - the `ExecStart=` and `Environment=` lines of a systemd unit;
   - a variable such as `NFQWS_OPT="..."`;
   - a whole configuration file, unedited, such as `/opt/zapret/config`, `/opt/etc/nfqws/nfqws.conf` or the Windows `.bat` that starts `winws`.
3. Leave **Source tool** and **Version** on **Detect automatically**. When the report says **Version guessed** and the result looks wrong, click **Edit**, pick the source tool and then its version by hand, and click **Analyze** again: byedpi changed the meaning of several options between 0.13 and 0.15.
4. Click **Analyze**. Nothing is saved yet.
5. Read the report, see [The report](#the-report).
6. Enter the domains, see [Domains](#domains). Each set has its own **Domains (optional)** field. **Shared domains**, shown with **Source tool** and **Version**, go to the first set that takes targets, has no host list of its own and does not come from a skipped profile (`--skip`). After the analysis, **Edit** shows that field again. The report warns when no set takes the shared domains.
7. Click **Create N sets**.

:::warning Importing a command line moves domains away from existing sets
When a set imported from a command line claims a domain that an enabled set already targets, the domain is removed from that set. The message after the import names the sets that lost domains. An imported set with a **Port Filter**, such as one from a profile with `--filter-tcp=443`, removes nothing: the older set keeps the domain for the other ports. The imported sets are placed ahead of the existing ones.
:::

## Profiles become sets

byedpi and zapret split a configuration into profiles, and each profile becomes a set, in the same order. Only a UDP profile can share the set of a TCP one.

- **byedpi** starts a profile with `-A/--auto`: "try this when the previous attempt failed". The sets are linked with [Escalation](./escalation.md), and only the first one needs domains. byedpi's triggers on an HTTP redirect or a TLS error are reported as approximated.
- **zapret** starts a profile with `--new`, an alternative chosen by its own filters. These sets are independent.
- A profile limited to UDP joins the set of a TCP profile with the same host and address lists, since one b4 set covers both protocols. The joint set takes the earlier of the two places. A TCP profile takes in one UDP profile. The next one with the same lists joins the next such TCP profile, or becomes a separate set when none is left.
- A UDP profile without lists joins the TCP profile when the command line has only one of each.
- A set whose profile does nothing to UDP still sends the fake UDP packets of a new b4 set. Its report row says so. With **Action Mode** set to **Off** under [Strategy > UDP](./udp.md#how-to-handle-matched-traffic), the set leaves UDP unchanged.
- zapret's `--wssize` turns on [Real TCP window (wssize)](./tcp/general.md#wssize) with the same window and scale. Without a scale, or with scale `0`, **Window Scale option** becomes **Remove the option**. In a profile that also has `--dup`, the window is not carried over.

A configuration file is read the way its launch script reads it, so the sets follow the profiles the source machine runs. Commented-out alternatives, variables of another daemon such as tpws, and host list placeholders such as `<HOSTLIST>` are reported, not converted. An alternative is imported by uncommenting it and analyzing again.

## Domains {#domains}

A b4 set acts only on its [targets](./targets.md). A byedpi command line usually has no host list, and a zapret one points at a file on its machine, so the import asks for domains per set. A set left without targets is created disabled, unless another set escalates to it or it handles only calls.

- A fallback set gets no domain field. It is reached through escalation from the set before it, and the same domains would make it compete with that set. For the same reason, the host and address lists of its own profile are left out when the first set of the chain has a list too and a set before this one has a strategy and targets.
- A set for calls gets no domain field either. Such a set comes from a zapret profile with `--filter-l7` naming `discord` or `stun`. The profile covers UDP only and has no host list or ipset of its own. The set gets **(auto: STUN request)** as its fake payload. With a `--filter-udp` port list, it [handles only calls](./udp.md#protocol-selection) and is created enabled when the profile sends fakes. Without a UDP port list, it is created disabled, with **Calls** on **Pass call setup**. Its report row says to add the ports, choose **Handle only calls** in **Calls** and enable the set. The Discord line `--filter-udp=19294-19344,50000-50100 --filter-l7=discord,stun --dpi-desync=fake` becomes the voice set of [Discord voice calls](../guides/discord-voice.md).
- Profiles that share a host list and differ by TCP port become sets that work side by side, each on its own ports. A subdomain that only one of them lists is added to the sets that list its parent domain.
- A set is created disabled when the sets before it already take all of its domains on every port its strategy is for, and it has no address of its own. The report shows such sets. One case is a TCP and a UDP profile that stayed separate, with different lists or with none, and share domains, including those entered during the import: a b4 set covers both protocols, so the earlier set takes the shared domains for both. The disabled set needs domains of its own, or its strategy can be carried over to the earlier set.
- **A host list file** (`--hostlist=...`, `-H ...`) is named next to the domain field of its set. Its contents are copied from the other machine and pasted there.
- **A fake payload file** (`--dpi-desync-fake-tls=/opt/.../tls_clienthello.bin`) is replaced by a built-in payload. The original can be uploaded under [Settings > Payloads](../settings/payloads.md). An all-zero hex pattern becomes b4's all-zero payload over TCP and the default [**Fake Packet Payload**](./udp.md#fake-settings) over UDP: a STUN request before QUIC and zeros before other UDP.
- **Fake data written out in the command line**, as a hex pattern (`--dpi-desync-fake-tls=0x...`, `--dpi-desync-fake-quic=0x...`) or byedpi text (`-l :...`), is saved byte for byte under [Settings > Payloads](../settings/payloads.md) as a TLS or QUIC payload, and the set's fakes carry it. A zapret profile that also names a fake SNI (`--dpi-desync-fake-tls-mod=sni=...`) gets a ClientHello for that name instead of its TLS pattern.

## The report {#the-report}

Every option gets one row that says what became of it. The percentage above the report weighs mapped options fully and approximated ones partially, and leaves out the options that do not apply.

| Result | Meaning |
| --- | --- |
| **Mapped** | b4 has the same thing. The b4 fields it set are listed under the explanation. |
| **Approximated** | The closest b4 behaviour was used. The row says how it differs. |
| **No equivalent** | b4 cannot express this. |
| **Not applicable** | The option configures the other tool's own process, such as its listening port or daemon mode, and means nothing for b4. |
| **No effect** | The option was read but changes nothing, in the source tool as well, or a later copy of it overrides it. |
| **Not recognized** | Not a known option for this tool and version. |
| **Invalid** | The value could not be read. |

These do not carry over:

- **Automatic TTL** (`--dpi-desync-autottl`, byedpi's hop count probing). b4 sends fakes with a fixed TTL, taken from `--dpi-desync-ttl` when the source has one.
- **Changes to plain HTTP** (`--hostcase`, `--domcase`, byedpi's `--mod-http`).
- **Exclusion lists** (`--hostlist-exclude`, `--ipset-exclude`). b4 has no exclusion list, so those entries are kept out of the set targets by hand.
- **Packet ranges** (`--dpi-desync-start`, `--dpi-desync-cutoff`, byedpi's `--round`). b4 has the same packet limits for every set, **TCP Connection Packets Limit** and **UDP Connection Packets Limit** under [Settings > Core](../settings/core.md#queue-and-packet-processing).
- **Negated port filters** (`--filter-tcp=~80`). A b4 port filter lists the ports to act on.
- **Proxy settings** of byedpi, which is a SOCKS5 proxy: its listening address, buffers and connection limits.

## Checking the result

The new sets appear at the top of the **Sets** page. A set imported from another tool has not been tested on this network: the provider, the route and the blocking differ between the source machine and this one. A [Discovery](../discovery.md) run on the imported domains shows whether the strategy works here, and can look for another one when it does not.

## Importing through an AI assistant

An AI assistant connected over [MCP](../settings/mcp.md) converts the same byedpi and zapret text when **Allow configuration changes** is on. It gets the report before anything is saved, creates the sets on request, and undoes the import when asked. [API and MCP tools](../advanced/api.md#b4-import-strategy) describes its tool.

## When it does not work

**This is a whole b4 configuration, not sets, and Import does not take it.** The file holds the whole configuration, such as one from **Download Configuration**. Sets move with **Export** and **Export group**.

**Not recognised: this JSON is not a set, a group or a shared set.** or **This starts like JSON but is not valid JSON.** The text is not a complete b4 export, for example when only part of it was copied. A shared set that cannot be imported, such as one in the format of a newer b4, gets a message with the reason.

**No set carries a strategy.** The report says that none of the options that do the bypass were recognized. This happens with a variant of the tool with a different option syntax. Such a configuration is worth sending to the [b4 issue tracker](https://github.com/DanielLavrushin/b4/issues).

**A set passes traffic unchanged.** The report warns when sets got no bypass options at all. Such a set changes nothing until a strategy is set on its [Strategy](./strategy.md) tab or found by Discovery.

**The sites do not open.** The imported strategy does not work on this network. [Unblocking a site](../guides/unblock.md) shows the next steps.
