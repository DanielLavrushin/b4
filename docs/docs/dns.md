---
sidebar_position: 15
title: DNS for sets
description: How a set answers DNS for its domains - another resolver, DNS over HTTPS, pinned addresses, the IPv4 fallback and ECH keys.
---

A set can answer DNS for the domains it targets: send them to another resolver, answer them with fixed addresses, or remove parts of the answers. Names that no set targets go to the resolver the device chose, unchanged.

The options are under **DNS Redirect** on the set's [DNS & Routing](sets/routing.md#dns-redirect) tab.

## What b4 sees {#what-b4-intercepts}

b4 sees DNS that goes to port 53, from the devices on the network and from the router itself. Encrypted DNS that a device sends by itself (DoH, DoT or DoQ) passes b4 unseen, and the sets do not apply to it. The usual sources are secure DNS in a browser such as Chrome or Firefox, Android Private DNS, and a DoH resolver set up on the device. The sets apply to such a device once encrypted DNS is turned off on it.

An encrypted forwarder on the router is not a problem, since devices still ask the router on port 53. The interception itself is described in [How b4 handles DNS](internals/dns.md#what-b4-intercepts).

## How a set handles a query

A query name matches a set the way a server name does: a domain covers its subdomains, and between a domain in one set and a `regexp:` entry in another the [set order](sets/index.md#set-order) decides. A [block set](sets/blocking.md) answers first, then the set's [pins](#pinned-addresses), then the [set's resolvers](#resolver-types) while **Enable DNS Redirect** is on. Otherwise the query goes to the device's resolver unchanged. b4 can then remove [ECH keys](#removing-ech-keys) and [IPv6 addresses](#the-ipv4-fallback) from the answer (see [the full sequence](internals/dns.md#how-a-set-handles-a-query)).

## Sending a set's domains to another resolver {#resolver-types}

A set's resolver helps when the provider's DNS answers the set's domains with wrong addresses.

1. Open **Sets** and open the set.
2. On the **DNS & Routing** tab, under **DNS Redirect**, turn on **Enable DNS Redirect**.
3. In **Resolvers**, enter the resolver's IP address or its `https://` URL, or pick a server under **Recommended DNS Servers**.
4. Click **Save Changes**.

| Entry | When it fits |
| --- | --- |
| An IP address | b4 asks the resolver over plain DNS. It fits when plain DNS to other servers arrives intact. **Fragment DNS Queries** splits each query to such a resolver into IP fragments, for DPI that reads the names in DNS queries. |
| An `https://` URL | b4 asks the resolver over DNS over HTTPS (DoH), and the queries leave encrypted. It fits when the provider tampers with plain DNS to other servers too, or the resolver serves only DoH. A URL entered without a path gets `/dns-query` added. |

Queries that come from the address of one of the set's resolvers go on unchanged, so a resolver on the local network can serve a set. A resolver on the router itself has one more condition (see [When it does not work](#when-it-does-not-work)).

A service that checks the address a connection comes from needs another exit rather than another resolver (see [Routing sites through a VPN](guides/vpn.md)).

### A set with more than one resolver {#more-resolvers}

A set can ask more than one resolver, for the case when one of them does not answer. **Resolvers** holds every resolver of the set, up to eight. Each entry is an IP address or an `https://` URL.

b4 asks the resolvers in the order of the field. It moves on to the next one when a resolver has not answered within 300 ms, and at once when a resolver answers with an error. The first answer without an error ends the lookup, also when it says that the name does not exist or carries no address. A later resolver never corrects the answer of an earlier one. The most trusted resolver belongs first.

Dragging an entry changes the order. A click on a server under **Recommended DNS Servers** adds it at the end, and a click on a server that is already in the field removes it. The details of the order are in [How b4 handles DNS](internals/dns.md#resolver-order).

### Lookups b4 makes itself {#lookups-b4-makes-itself}

When b4 looks up a set's names itself, for routing, a [DSCP value](sets/routing.md#dscp) or a proxy upstream, it asks the set's resolvers in the same order while **Enable DNS Redirect** is on, and the router's resolver otherwise (see [How b4 handles DNS](internals/dns.md#lookups-b4-makes-itself)).

## When no resolver answers {#when-the-resolver-fails}

When no resolver of the set answers, b4 answers from the last good reply it holds for the name, or else asks the resolver the device was addressing. **Query timeout** under [Settings > Core > DNS](settings/core.md#dns) sets how long b4 waits for each resolver.

**Fail closed when no resolver is reachable** turns the fallback off. The device then gets an error (SERVFAIL), and the set's names resolve through its resolvers or not at all. The host name of the set's own DoH resolver is the exception (see [How b4 handles DNS](internals/dns.md#doh-host-names)).

:::warning
With fail closed on, every name of the set stops resolving while none of its resolvers is reachable, even while the bypass strategy works. On a censored connection, a DoH server itself can get blocked.
:::

## Pinned addresses

A pin answers a name with fixed addresses, with no hosts file to edit on every device. It helps when DNS keeps handing out an address that does not answer.

**Domain and addresses** under **Pinned addresses** takes hosts file lines, one per address: the address first, then the names it answers for.

```text
157.240.0.174 www.instagram.com
157.240.205.63 scontent.cdninstagram.com scontent-a.cdninstagram.com
```

- A pin covers each name and its subdomains. The longest matching entry wins.
- A pin applies only to a name the set targets. For other names the editor offers **Add to this set's domains**.
- Pins work with **Enable DNS Redirect** off too, and win over the set's resolvers.
- The pins are the whole address answer: a name pinned to IPv4 addresses only gets no IPv6 addresses.
- The resolver's answers for a pinned name lose the name's alias (CNAME) and keep the records of the type asked under that name, so that a resolver on the network does not keep the alias and follow it past the pins.
- An alias of a pinned name gets the pinned addresses as well when the set also targets the alias, so a resolver on the network that asks for the alias directly still gets the pins. In a set with `instagram.com`, that covers `z-p42-instagram.c10r.instagram.com`, an alias of `www.instagram.com`.
- To find the aliases, b4 looks up the pinned names itself: through the set's resolvers, and over DoH through public resolvers such as 8.8.8.8. A name pinned only in sets whose **Resolvers** are all DoH goes to those resolvers alone ([details](internals/dns.md#pin-aliases)).
- In a set without routing, b4 leaves out pinned addresses that do not answer on TCP port 443, checked at start, on save and at the **Retest interval (seconds)** of [IP Block Detection](settings/core.md#ip-block-detection). When none answers, the pins are used anyway.

## The IPv4 fallback

While **Enable IPv6 Support** is off, b4 processes IPv4 only, and a site with IPv6 addresses would be reached over IPv6, past every set. b4 therefore removes the IPv6 addresses (AAAA records) from the answers for names a set matches, and the device connects over IPv4. Other names keep their full answers. The same applies while **Enable IPv6 Support** is on but the firewall rules b4 has in place do not cover IPv6.

- The switch is **Force IPv4 for matched domains** on the **IPv4 / IPv6** card under [Settings > Core > Packet Engine](settings/core.md#protocols). It is on by default and, apart from that case, unused while **Enable IPv6 Support** is on.
- Each set has **Remove AAAA records for this set's domains** under **DNS Redirect** on its [DNS & Routing](sets/routing.md#dns-redirect) tab. The switch removes the IPv6 addresses for the set's domains also while **Enable IPv6 Support** is on or **Force IPv4 for matched domains** is off. Pinned addresses stay. A site with addresses only over IPv6 stops loading.
- A set limited to **IPv6** by its **IP Version Filter** keeps its IPv6 answers.
- An address the device already has from its cache, a hosts file or its own encrypted DNS still leads over IPv6. **Enable IPv6 Support** closes that path.

## Removing ECH keys

Sites behind some CDNs publish an Encrypted ClientHello (ECH) key in DNS. A browser that gets the key, such as Chrome, sends a ClientHello that names the CDN's shared name instead of the site: `cloudflare-ech.com` for every Cloudflare site. Where DPI drops such ClientHellos, all these sites stop loading at once.

**Remove ECH keys from DNS answers**, under **Encrypted ClientHello (ECH)**, takes the key out, and the browser sends an ordinary ClientHello naming the site. It works with **Enable DNS Redirect** off too. The key is removed when:

- the name asked matches the set, such as `steamdb.info` listed in the set;
- the key's public name is a domain the set matches. A set listing `cloudflare-ech.com` removes the key from every Cloudflare site's answers.

While **Enable IPv6 Support** is off, b4 in NFQUEUE mode also removes the key from answers that arrive over IPv6. A set limited to source devices leaves such answers alone, since b4 cannot tell which device they go to. A device [added by hand](settings/core.md#manual-devices) by its IPv6 address is the exception.

[Discovery](discovery.md#sites-with-an-ech-key) proposes such a set, with no packet changes, for a site that loads without ECH but not with it. A key already in a browser's cache is used until it expires.

## Sending every DNS query to DoH

A set that targets every name sends the DNS of the whole network and of the router to one DoH resolver.

1. Open **Sets** and click **Create Set**.
2. On the **Import/Export** tab, paste the configuration below into **Set Configuration JSON** and click **Import**.
3. To use another resolver, replace the entry in **Resolvers** on the **DNS & Routing** tab.
4. Click **Create Set**.

```json
{
  "b4_version": "dev",
  "name": "all DOH",
  "tcp": { "dport_filter": "53" },
  "udp": { "dport_filter": "53" },
  "fragmentation": { "strategy": "none" },
  "faking": { "sni": false },
  "targets": { "sni_domains": ["regexp:.*"] },
  "enabled": true,
  "dns": {
    "enabled": true,
    "doh_url": "https://wikimedia-dns.org/dns-query"
  }
}
```

The set changes no packets, and its port filters of 53 keep it off TLS and QUIC connections. It affects the whole network:

| Names | What happens |
| --- | --- |
| Domains listed in other sets | They stay with those sets. A set with resolvers of its own asks them. The domains of a set without any go to the device's resolver unchanged, not over DoH, until the set gets an entry in **Resolvers**. |
| Router host names and `.lan` names | They stop resolving, since the public resolver does not know them. [Pins](#pinned-addresses) keep the ones that matter working. |
| Every name with IPv6 addresses | While **Enable IPv6 Support** is off or the firewall rules do not cover IPv6, [the IPv4 fallback](#the-ipv4-fallback) applies to all of them, and devices connect over IPv4. |
| The host name of the DoH resolver | The router's resolver looks it up, outside the set. A URL with the server's IP address in place of the name needs no lookup, where the server accepts it. |
| Every name while the resolver is unreachable | It [falls back](#when-the-resolver-fails), so a resolver reachable from the connection matters more than its features. |

## Global DNS settings

[Settings > Core > DNS](settings/core.md#dns) holds **Trusted DNS interfaces**, the interception of DNS over TCP and the timeouts for all sets. Without **Intercept DNS over TCP**, a device that retries a query over TCP reaches its own resolver, past the set.

## Checking the result {#reading-the-result}

1. Open **Traffic**.
2. Enter `flags:dns` in the filter to keep only DNS queries.
3. Open a site of the set on a device.

Each query shows the set that matched it and a label:

| Label | Meaning |
| --- | --- |
| `doh <server>`, `forward <address>` | Sent to the set's resolvers. The label names the first of them that b4 is not [leaving out](internals/dns.md#resolver-failures) after repeated failures. When another resolver answered, a second line names it |
| `pin`, `pin empty` | Answered from the pins, empty when they hold no address of the type asked |
| `no alias` | The pinned name's alias removed from the resolver's answer |
| `ipv4 only`, `no ech` | IPv6 addresses or the ECH key removed from the answer |
| `heal`, `heal + ipv4 only` | Unreachable addresses removed or replaced by **Heal DNS answers**, or [banned addresses](sets/tcp/general.md#banned-addresses) removed or replaced |
| `sinkhole`, `block` | A block set answered "does not exist" or dropped the query |
| `fallback-cache`, `fallback-upstream` | No resolver of the set answered: the last good reply was used, or the device's resolver answered |
| `servfail` | No resolver of the set answered and nothing else could, or the set fails closed |
| `passthrough`, `bad target`, `from target`, `doh host`, `ipv6 off` | Passed on unchanged: the set has no resolver, its first resolver is not a valid address or URL and it has no other, the query came from one of the set's own resolvers, it asks for the host name the set's own DoH resolver is reached by, or it came over IPv6 while IPv6 support is off |
| `escalate <set>` | Lookups for the name kept failing, and the backup set of [Escalation](sets/escalation.md) answered |

The [log](logs.md) records the same decisions, as `dns-doh->`, `dns-pin` and so on. Both show DNS decisions while **Log Level** is **Info**, the default, or more detailed.

## When it does not work {#when-it-does-not-work}

| What happens | Cause and fix |
| --- | --- |
| A device's lookups never show on the Traffic page | The device uses encrypted DNS. Turning off secure DNS in its browser, or Android Private DNS, sends its lookups to the router. |
| The site still goes to the old address | The device keeps an answer it already has until the answer expires. |
| A pinned site opens on the router, but devices behind a resolver on the network still get the old address | The resolver keeps the name's earlier answer, often an alias valid for up to an hour, until it expires. Clearing that resolver's cache brings in the pins at once. An alias outside the set's domains, such as a `c10r.facebook.com` name behind an Instagram name, keeps its real address until the set targets its domain too. |
| `servfail`, `fallback-cache` or `fallback-upstream` | None of the set's resolvers is reachable from this connection. Another resolver, or DoH in place of plain DNS, is the next try. A DoH resolver given by host name also fails when the router's resolver has no address or a wrong one for that name; a URL with the server's IP address needs no lookup. |
| The set's names resolve slowly or not at all, with a resolver on the router among the set's resolvers | A resolver on the router has to reach its own upstream over DoH or DoT, which b4 does not intercept. This holds wherever it stands in **Resolvers**, and also for the router's resolver when a resolver on the network uses it as its upstream. The router's own resolver does not need a place in **Resolvers**: a set without **Fail closed when no resolver is reachable** falls back to the resolver the device asked. |
| A browser still uses ECH, with a resolver on the network that checks DNSSEC, such as BIND or Unbound | The resolver gets the original answer on a path b4 does not see: DoT or DoH to its upstream, an interface left out of **Capture Interfaces**, or TCP while **Intercept DNS over TCP** is off. With **Intercept DNS over TCP** on, plain DNS through a captured interface closes these paths, as long as **Trusted DNS interfaces** is empty or lists that interface (see [ECH keys](internals/dns.md#ech-keys)). |

### On KeeneticOS and older kernels {#copied-requests}

On KeeneticOS and some other routers with an older kernel, b4 works on copies of DNS requests and replaces the resolver's reply with the set's answer. The row **DNS queries copied, not held (NFLOG)** in [System Info](settings/system.md#system-info) shows when. The resolver the device asked then still receives every request, and a resolver outside the router has to reply before the device gets the set's answer. Requests that a `nat` rule moves to another port, or that NAT sends from another source port, get no set handling (see [Copied requests](internals/dns.md#copied-requests)).
