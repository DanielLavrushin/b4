---
sidebar_position: 50
title: How b4 handles DNS
description: What b4 intercepts and how, which clients it serves, the steps of a matched query, copied requests on KeeneticOS and older kernels, and the log lines about them.
---

b4 intercepts DNS on port 53 and answers the names its sets target. The options and how to check them are in [DNS for sets](../dns.md).

## What b4 intercepts {#what-b4-intercepts}

| Transport | How it reaches b4 | When |
| --- | --- | --- |
| UDP port 53 | Queue rules in `PREROUTING` and `OUTPUT`: requests (`dport 53`) from the raw table, ahead of conntrack (priority -300 on nftables), and replies (`sport 53`) from the mangle table. The exceptions are under [Requests and conntrack](#requests-and-conntrack) | Always, while b4 is running |
| TCP port 53 | A `nat` `REDIRECT` to a local listener, **Listener port** 5453 by default. With interfaces selected in **Trusted DNS interfaces**, only TCP arriving on them and the router's own queries are redirected. TCP to a link-local IPv6 address (`fe80::/10`) is left alone | While an enabled set has **Enable DNS Redirect** on with at least one resolver, or **Remove ECH keys from DNS answers** on, and **Intercept DNS over TCP** is on |

Both cover traffic forwarded from the network and the queries the router makes for itself. The queries b4 sends on a client's behalf, and its lookups through a set's resolver, carry the [queue mark](../guides/marks.md#the-queue-mark). The rules skip packets that carry it, so such a query never re-enters the queue. Lookups b4 makes through the router's own resolver carry no mark.

With **Enable IPv6 Support** off, these rules cover IPv4 only. The exception is NFQUEUE mode while an enabled set has **Remove ECH keys from DNS answers** on. DNS replies over IPv6 are then queued as well, and IPv6 DNS over TCP is redirected too. b4 only removes ECH keys from them, see [ECH keys](#ech-keys). In TUN mode UDP queries are captured over IPv4 only, while DNS over TCP is redirected over IPv6 as well when **Enable IPv6 Support** is on.

TCP interception needs `REDIRECT` in the `nat` table. Where the kernel does not provide it, b4 logs a warning, and DNS over TCP stays with the client's resolver for that address family.

b4 handles each query on an intercepted TCP connection on its own. A query it passes on unchanged goes to the resolver the client asked, up to 16 queries of one connection at a time, so their answers can come back in a different order. When that resolver does not answer within **Read/write timeout**, the client gets SERVFAIL. A zone transfer (AXFR or IXFR), or a message other than a standard query, hands the rest of the connection to that resolver.

```mermaid
flowchart TB
    C["Device or router"] -->|"UDP 53"| Q["Packet queue"]
    C -->|"TCP 53"| R["DNS over TCP listener"]
    Q --> M{"Name matches<br/>an enabled set?"}
    R --> M
    M -->|"No"| U["Client's resolver,<br/>unchanged"]
    M -->|"Yes"| S["Set's DNS handling"]
    S --> P["Set's resolvers:<br/>plain DNS or DoH"]

    style C fill:#4a9eff,color:#fff,stroke:none
    style Q fill:#e91e63,color:#fff,stroke:none
    style R fill:#e91e63,color:#fff,stroke:none
    style M fill:#ff9800,color:#fff,stroke:none
    style U fill:#9c27b0,color:#fff,stroke:none
    style S fill:#4caf50,color:#fff,stroke:none
    style P fill:#4caf50,color:#fff,stroke:none
```

In TUN mode, requests to port 53 are captured, but replies are seen only when b4 carries the whole default route. Redirects and pins work either way, since b4 produces those answers itself. When b4 cannot install its NOTRACK rule, TUN captures only the device's own traffic, and the DNS of other hosts reaches b4 only when a resolver on this device handles it, see [Forwarded traffic and the raw table](./capture.md#tun-forwarded). DNS over TCP is redirected to the listener in TUN mode as in NFQUEUE mode; while TUN captures only the device's own traffic, only the device's own queries over TCP are redirected.

### Requests and conntrack {#requests-and-conntrack}

A device usually asks for a name's IPv4 and IPv6 addresses at the same moment from one socket. A request held in the queue after conntrack has seen it carries a connection entry the kernel has not confirmed yet, so the second request gets an entry of its own. Kernels before 4.18, and 4.14 before 4.14.173, drop it when the two entries clash; the table below calls them older kernels. Queued from the raw table, the requests reach conntrack one after the other, once b4 has released them. KeeneticOS runs its raw table after conntrack, and b4 does not use it there.

Where b4 takes the requests therefore depends on the firewall, the kernel and the firmware:

| Firewall and system | DNS requests |
| --- | --- |
| nftables | Queued at raw priority. Where that chain cannot be created, queued in `prerouting` and `output` with a warning |
| iptables elsewhere, newer kernel | Queued from the raw table. Where the raw table cannot queue packets, queued in mangle with a warning, and System Info shows **DNS queries queued before conntrack (raw)** as unavailable |
| iptables elsewhere, older kernel | Queued from the raw table. Where it cannot queue packets, [copied](#copied-requests) with NFLOG, and held in mangle with a warning where neither works |
| iptables on KeeneticOS, newer kernel | Queued in mangle |
| iptables on KeeneticOS, older kernel | Copied with NFLOG. Where NFLOG is missing, held in mangle with a warning |

Wherever requests are held in mangle on an older kernel, the second of two simultaneous requests can be lost as described above.

## Which clients b4 serves {#which-clients-b4-serves}

b4 checks each DNS query, each DNS answer over UDP and each DNS over TCP connection against **Trusted DNS interfaces** before any set handling. It always serves the router's own queries, queries from one of the router's addresses and queries that arrive on loopback.

| Trusted DNS interfaces | Clients b4 serves |
| --- | --- |
| None selected | Clients the main routing table reaches through a route of `/8` or longer for IPv4, or `/16` or longer for IPv6: connected subnets, static routes and routes from a routing daemon such as bird |
| One or more selected | Clients whose queries arrive on a selected interface |

With none selected, b4 does not serve a client the router reaches only through the default route, or through no route. Routes shorter than `/8` for IPv4, or `/16` for IPv6, count as default routes: the halves a VPN client installs in place of its default route, such as `0.0.0.0/1` and `128.0.0.0/1`, do not make internet hosts local. Unreachable, blackhole and prohibit routes do not count. b4 reads only the main table. A client the router reaches through another routing table, such as a Tailscale client, is not served either. Where b4 runs behind another router, as in a MikroTik container, the clients on subnets it reaches only through its default route are not served. Selecting the interface such clients arrive on serves them. When b4 cannot read the routes, or the table has no routes for the client's address family, it serves every client. Hosts on the provider's own subnet, and networks the provider routes to the router, count as local until the LAN interfaces are selected.

With interfaces selected, b4 takes the interface of a UDP answer from the router's route to its client. Where b4 cannot tell the interface, it applies the routing table rule even with interfaces selected. This is the case for UDP queries that reach b4 through the TUN engine, for a UDP answer whose route b4 cannot look up, and for a redirected TCP connection to an address that several interfaces carry.

A UDP query from a client b4 does not serve, and a UDP answer to one, go on unchanged: the query to the resolver it was sent to, the answer to the client, with no set handling and no ECH key removal. A redirected TCP connection from such a client is closed without an answer, and b4 opens no connection to a resolver for it. With interfaces selected, a connection to the listener port that b4 did not redirect is closed as well, unless it comes from the router. On an open connection b4 checks the client at every query, so after a change to the list the connection closes at its next query once its client no longer qualifies. A connection b4 passes through unchanged, such as a zone transfer, is not checked again. With interfaces selected, b4 redirects TCP port 53 only on them. The router's own queries over TCP are redirected either way.

## How a set handles a query {#how-a-set-handles-a-query}

The query name is matched against the set targets exactly like an SNI is, so a domain entry covers its subdomains and `regexp:` entries are supported. When several sets match the name, b4 chooses between them as described in [Choosing between sets](./matching.md#choosing-between-sets).

For a matched query, b4 works through these steps in order:

1. **Blocking.** In a [block set](../sets/blocking.md), the query is answered with NXDOMAIN or dropped, according to the block action.
2. **Pinned addresses.** If the name has a pin, b4 answers from the pin and stops, whether or not the redirect is enabled.
3. **Resolvers.** If the redirect is enabled and the set has at least one resolver, b4 resolves the name itself through [the set's resolvers](#the-sets-resolver) and answers the client directly. Otherwise the query is forwarded unchanged.
4. **The answer.** Addresses from the answer are remembered for the client, and written into the set's IP set when [routing](../sets/routing.md) is on. In NFQUEUE and TUN modes, b4 holds captured DNS replies and answers it builds (including pinned answers) while routing set updates are pending. This includes AAAA records carried in an IPv4 reply. All updates for a reply share a 250 ms deadline. The reply passes immediately when there are no updates to wait for, all 256 hold slots are occupied, or shutdown has released the holds. Router-local lookups whose replies bypass b4 are outside its reach. Before the answer reaches the device, b4 can rewrite it: it removes [ECH keys](#ech-keys), removes the alias of a [pinned](#pins) name, removes IPv6 addresses for [the IPv4 fallback](../dns.md#the-ipv4-fallback), and removes or replaces unreachable addresses when the set's IP block detection has **Heal DNS answers** on. [Banned addresses](../sets/tcp/general.md#banned-addresses) are removed or replaced whatever the set's settings. An answer whose addresses are all banned passes unchanged when b4 knows no other address that worked for the domain.

With [copied requests](#copied-requests), each answer in these steps takes the place of the resolver's reply, and a dropped query is a dropped reply.

### The set's resolvers {#the-sets-resolver}

A set's resolvers are the entries of **Resolvers**, at most eight, in the order of the field. To an IP address, b4 sends the query itself over plain DNS, as [IP fragments](./capture.md#ip-fragments) when **Fragment DNS Queries** is on. To an `https://` URL, it sends the query as an HTTPS request, POST first and GET if the server rejects POST, and never fragments it. The [configuration file](../advanced/config.md#set-dns-resolvers) keeps the first resolver apart from the others.

At most 64 UDP queries are resolved through the sets' resolvers at a time. A further query goes on to the client's resolver unchanged and is logged as `dns-overload`. For a set with **Fail closed when no resolver is reachable** the query is dropped instead, and the device asks again.

#### The order of asking {#resolver-order}

b4 asks the first resolver, then moves down the list:

| What happens | What b4 does |
| --- | --- |
| The resolver asked last has not answered within 300 ms | Asks the next resolver and keeps waiting for the earlier ones |
| A resolver answers with an error code: any code other than "no error" and "no such name", such as SERVFAIL, REFUSED or NOTIMP | Asks the next resolver at once |
| A resolver fails: no reply within **Query timeout**, a connection error, an HTTP error from a DoH server or a reply too short to be a DNS message | Asks the next resolver at once |
| A resolver answers "no error" or "no such name" | Ends the lookup with that answer, also when it carries no address |

A later resolver never corrects the answer of an earlier one. A resolver that was asked keeps its query until **Query timeout** runs out, also after another resolver has answered, and a query left without a reply counts as a failure. DNS over TCP that b4 intercepts asks the same resolvers in the same order.

When no resolver answered "no error" or "no such name", the result depends on the other answers:

| The resolvers that were asked | The client gets |
| --- | --- |
| Each answered with an error code, and none was [left out](#resolver-failures) | The first of those answers |
| At least one failed or was left out | The fallback described [below](#resolver-fallback), or SERVFAIL with fail closed on |

#### A resolver that keeps failing {#resolver-failures}

Three failures in a row leave a resolver out of the lookups for 30 seconds. An answer with an error code is not a failure. After the 30 seconds one lookup tries the resolver again, and an answer clears the count. b4 logs `DNS: ... failed 3 times in a row` as a warning when it starts leaving a resolver out, and `DNS: ... is answering again` when the resolver is back.

b4 keeps its HTTPS connection to a DoH server open for the queries that follow, and closes it after 30 seconds without one. A connection that has been silent for 5 seconds is checked with an HTTP/2 ping, and one that does not answer within 5 seconds, or within **Query timeout** when that is shorter, is closed, as after a change of the router's WAN address. The queries still waiting on it are asked once more over a new connection.

The count belongs to the resolver, not to the set. Sets that name the same resolver share it, and so do the queries of devices and the [lookups b4 makes itself](#lookups-b4-makes-itself). The lookups of the [DPI Detector](../detector.md) do not count and ignore the 30 seconds.

A lookup of a set with more than one resolver also leaves out a resolver that has 64 queries without a reply at that moment.

#### When no resolver answers {#resolver-fallback}

**Fail closed when no resolver is reachable** decides what a lookup does with a left-out resolver and what the client gets when the lookup fails:

| Fail closed | A left-out resolver | A failed lookup |
| --- | --- | --- |
| Off | Skipped. When every resolver of the set is left out, the fallback answers at once | b4 answers from the last good reply it holds for the name. When it holds none, it asks the resolver the client was addressing, and answers SERVFAIL when that fails too |
| On | Skipped while another resolver of the set answers. After another resolver has failed or answered with an error code, b4 asks the left-out resolvers too, and only then answers SERVFAIL. When every resolver of the set is left out, b4 asks them at once. A set with one resolver asks it on every query | The client gets SERVFAIL |

For a query over UDP, b4 does not ask the resolver the client was addressing when it is one of the set's own plain DNS resolvers. Over TCP it asks that resolver, over TCP.

### Queries from a set's resolver {#queries-from-the-sets-resolver}

A query that comes from the address of any of the set's resolvers is forwarded unchanged rather than handed back to them, unless b4 blocks the query or answers it from a pin. So a resolver elsewhere on the network can ask its upstream over plain DNS through the router. Any other query from that address is forwarded unchanged as well, including those of containers or VPN clients behind NAT on the resolver's host. A DoH URL is compared the same way when it names its server by IP address.

Only the addresses the set names are compared: a query a resolver sends from another of its addresses, such as an IPv4 query from a resolver the set names by its IPv6 address, still goes to the set's resolvers. The comparison is not made for a resolver on the router itself, so that the set also answers the router's own lookups. Such a resolver, and the router's resolver whenever a resolver on the network uses it as its upstream, has to reach its own upstream over a transport b4 does not intercept, such as DNS over HTTPS or TLS. This holds for every entry of **Resolvers**, whatever its place.

### Lookups of a DoH server's host name {#doh-host-names}

b4 finds a DoH server given by host name through the router's own resolver. When that resolver is a forwarder on the router, such as dnsmasq on OpenWrt, its upstream query for the name reaches b4 like any other query. A set that covers the name would send it to the resolver that waits for it.

This can happen only when a nameserver in `/etc/resolv.conf` of b4's host may be such a forwarder: an address of the host, a private address, or an address in one of the host's networks. When every nameserver is a public address elsewhere, the set's resolvers answer the host name like any other name.

Unless b4 blocks such a query or answers it from a pin, it goes past the resolvers given by host name:

- Over UDP, a set that also has resolvers given by IP address asks those in [the usual order](#resolver-order), and then the resolver the query was addressed to, over plain DNS. A resolver given by IP address that denies the name also keeps b4 from the DoH server.
- Any other such query is forwarded unchanged, and b4 logs it as `dns-doh-host`: a query over TCP, a query to a link-local address, a query that comes while 32 others are being resolved, and every query in a set without resolvers given by IP address.

b4 recognises the query by its name:

- The name is the one the matching set's own resolvers wait for. They can wait for it directly, or through other sets: one set covers the host name of the other set's DoH server, and the other way round.
- The query can come from any device, over UDP or TCP. **Fail closed when no resolver is reachable** does not change this.
- The DS and DNSKEY queries for the zones above the name are forwarded unchanged. A forwarder that validates DNSSEC sends them before it accepts the answer.
- A name below the host name, and the host name of another set's DoH server that no resolver of the matching set waits for, still go to the matching set's resolvers.

Some resolvers on the router need more names than these, and those stay with the set's resolvers: Unbound, when it looks names up from the root servers or when the host name is an alias. Behind such a resolver, the set's DoH URL has to name the server by IP address.

A URL that names its server by IP address needs no lookup. A pin for the host name answers the router's forwarder as well. It does not reach b4's own lookup when the router asks a resolver outside the router, since b4's own lookups pass the sets.

### Pins {#pins}

- The pin list is the whole address answer for the name. A and AAAA queries are answered with the pinned addresses of the matching family. An AAAA query for a name pinned to IPv4 only, and the CNAME, SVCB, HTTPS and ANY queries, get an empty answer rather than the resolver's, which would carry the site's CNAME past the pins.
- An A query for a name pinned to IPv6 only still goes to the resolver, and so do the other record types, MX, TXT or SRV among them.
- An answer from the resolver for a pinned name loses every alias (CNAME or DNAME) owned by a pinned name. A resolver on the network caches an alias from the answer to any record type, and once the pinned answer expired it would follow the alias to the site's own addresses.
  - The records of the type asked that the alias led to stay in the answer, under the name asked, with the shorter of their own TTL and the pin TTL. The answer keeps its EDNS record, DNS cookie included.
  - An answer whose alias leads to no record of the type asked becomes empty, except an A or AAAA answer, which then passes unchanged so that a resolver can still follow the alias. A resolver that resolves names itself rather than forwarding them, and gets only an alias into another zone, therefore gets an empty answer for record types other than A and AAAA.
  - Answers without such an alias, such as the MX records of a pinned domain or an SRV record under it, pass unchanged, and so do answers for other names whose alias chain runs through a pinned name.
  - b4 takes the set from the device's request, so a device the pinning set leaves out, or that has a set of its own without pins, keeps its answers. An answer b4 cannot match to its request is left alone when the pinning set lists source devices.
  - This covers forwarded replies, the set's own resolvers and DNS over TCP while it is intercepted. In TUN mode forwarded replies over UDP are covered only while b4 sees them.
- Pinned answers have a 60 second TTL.
- In a set without routing, b4 connects to every pin on TCP port 443 when it starts, when a set is saved and at the **Retest interval (seconds)** of IP block detection, and leaves out of the answer the addresses that do not answer. The pins of a set with routing are not checked, since the check connects straight from the router while the set's connections leave through its route.
- When every pin of a family fails the check, the pins are answered anyway, so a pinned host that does not listen on port 443 keeps its pin. When every pin of the family is marked unreachable by the set's IP block detection or is [banned](../sets/tcp/general.md#banned-addresses), the query goes to the resolver instead. Otherwise a banned pin is left out of the answer.

### Aliases of pinned names {#pin-aliases}

A caching resolver on the network that once got a pinned name's alias asks for the alias directly while it keeps it, and that query names no pinned name. b4 learns the aliases of pinned names to answer such queries from the pins too.

- b4 looks up the pinned names of the enabled sets, block sets excepted, and up to 16 subdomains of them that devices asked for recently. The lookups carry b4's own mark, so the pins do not answer them.
- They go to the resolvers of those sets, and over DoH to 8.8.8.8, 1.1.1.1, 9.9.9.9, 94.140.14.14 and 77.88.8.8 at their IP addresses. A name pinned only in sets whose resolvers are all DoH, given by host name or at a public address, goes to those sets' resolvers alone.
- A round runs at start, when a set is saved and at the **Retest interval (seconds)** of IP block detection. When no resolver gave a usable reply, another round follows within 30 seconds, up to 10 times in a row.
- A server failure is not a usable reply. Neither is a reply without an alias from a resolver on the router's networks or at a private address, or from a DoH resolver given by host name while the public resolvers are asked too: such a resolver may only pass on b4's own pinned answer.
- Every name in the reply's CNAME chain becomes an alias of the name looked up for the CNAME's TTL, kept between 1 and 24 hours and never shorter than two retest intervals. b4 keeps up to 512 aliases with up to 64 names behind each, and a pinned name always joins.
- A query for an alias is answered like a query for a pinned name, from the set's pins of every name behind the alias. The query has to match a set that pins one of those names, so the alias has to fall under the set's domains.
- Another name whose answer runs through the same alias, such as `l.instagram.com` through `instagram.c10r.instagram.com`, keeps the alias's real address in its own answer. A resolver that then asks for the alias itself gets the pins.

### ECH keys {#ech-keys}

**Remove ECH keys from DNS answers** acts on HTTPS and SVCB answers: forwarded ones, answers from the set's own resolvers and DNS over TCP.

- Only the `ech` parameter goes, together with its entry in `mandatory`, and `mandatory` itself when nothing is left in it. The ALPN list, the address hints and the TTL stay as they were.
- The RRSIG records over the changed records are dropped and the AD flag is cleared, since the changed records no longer match their signatures.
- Listing `cloudflare-ech.com` in a set also makes the set match, by server name, the ECH ClientHellos of clients that kept the key, and its TCP and UDP settings apply to them. A set made only to remove keys changes no packets, so those ClientHellos pass unchanged.
- With **Enable IPv6 Support** off, answers that arrive over IPv6 in NFQUEUE mode lose nothing but their key. No pin, redirect, block, address learning or other rewrite applies to them. b4 cannot tell which device such an answer goes to, so only sets without source devices are matched against it. A device [added by hand](../settings/core.md#manual-devices) by its IPv6 address is the exception. The TUN engine carries no IPv6, and there such answers keep their key.

In a zone signed with DNSSEC, such as `steamdb.info` (`cloudflare-ech.com` is not signed), an HTTPS answer without its key no longer matches its signature. A resolver that validates DNSSEC rejects it as bogus and asks the zone's other servers. BIND answers the HTTPS query with SERVFAIL once none of them gives an answer that validates. The device then gets no key, and A and AAAA answers are not affected.

When the resolver reaches one of the zone's servers on a path b4 does not process, it gets the original answer there and validates it. It then hands the key to every device that asks it, until the record expires. Such paths are DNS over TLS or HTTPS to an upstream, an interface left out of **Capture Interfaces**, TCP while **Intercept DNS over TCP** is off, and TCP from an interface left out of **Trusted DNS interfaces** while interfaces are selected there. A resolver on the b4 host itself sends its answers to devices through b4 as well, and b4 removes the key from them after the resolver has validated them.

## Lookups b4 makes itself {#lookups-b4-makes-itself}

b4 also resolves some of a set's names on its own behalf. It pre-resolves the domains of a set with [routing](../sets/routing.md) on. For a set that writes its own [DSCP value](../sets/routing.md#dscp-addresses), it looks up the first 256 entries of the domain list that are not `regexp:` entries. For a set in proxy mode, it looks a name up when a client of b4's SOCKS5 proxy asks for it with **Send domain name to upstream** off, when the upstream refuses the name, and when the connection falls back to direct. With the redirect enabled and at least one resolver, these lookups ask the set's resolvers in [the same order](#resolver-order), not the router's own. A change to the resolver settings resolves the domains of a set with routing, or with its own DSCP value, again.

The first answer that says "no error" or "no such name" is final, also when it carries no address. An answer with an error code, such as SERVFAIL or REFUSED, hands the lookup to the next resolver. It is final when each resolver that was asked answered that way and none was left out. When a resolver failed or was left out and no resolver gave a final answer, the router's resolver is asked next, where a device's query would go to the device's resolver. With **Fail closed when no resolver is reachable** on, the lookup fails instead.

These lookups share the redirect's [count of failures](#resolver-failures). A lookup for the proxy treats a left-out resolver the way a device's query does. Pre-resolution for routing and for a DSCP value skips a left-out resolver with fail closed on as well, and a set with fail closed on does not pre-resolve its domains while every one of its resolvers is left out. The last good reply is not used for these lookups, and plain DNS is sent unfragmented.

## Copied requests {#copied-requests}

Where the [table above](#requests-and-conntrack) says so, b4 holds no DNS request. A rule at the top of mangle `INPUT`, `FORWARD` and `OUTPUT` sends b4 a copy of each request with NFLOG, to the group numbered like the first queue, 537 by default, and the request goes on to its resolver at once. b4 runs the copy through the same set handling as a request in its queue, and the Traffic page and the log record the same results. The resolver's reply reaches the queue as before, and b4 settles it by what the set did with the copy:

| The set | The resolver's reply |
| --- | --- |
| Blocks the name with the **Reject (fail fast)** action | Replaced with NXDOMAIN |
| Blocks the name with the **Drop (silent blackhole)** action | Dropped |
| Pins the name | Replaced with the pinned answer |
| Resolves the name through the set's resolvers | Held until b4 has its answer, from one of them or from a fallback, then replaced with it. A reply held for twice the query timeout plus 2 seconds passes unchanged |
| Forwards the name unchanged, or does not match it | Handled like any other reply, the removal of ECH keys and of a pinned name's alias included |

When the device asked a resolver on the router itself, b4 also sends its answer on its own once 20 ms have passed without a reply and the answer is ready. A reply that comes later is still replaced with the same answer, and the device then receives it twice.

- The resolver still sees the name. The resolver the device asked receives every request and, unless it holds the answer, asks its own upstream, also for a name a set resolves over DoH. The lookup the router's resolver sends upstream while b4 still owes a device the answer for the same name passes unchanged, and that resolver caches the real answer, ECH key included.
- A resolver outside the router has to reply. A device that asks a resolver outside the router gets b4's answer only in place of that resolver's reply, and no answer at all while that resolver does not reply. A reply from such a resolver that arrives while b4 already holds 512 replies passes unchanged.
- Port-changing `nat` rules are not supported. When a `nat` rule moves DNS requests to another port, such as a `REDIRECT` to a local resolver on port 5353, the replies come back from that port and b4 cannot act on them. The sets do not answer, block or redirect the names asked through such a rule, and b4 logs a warning that names it.
- A request that NAT moves to another source port is not acted on. b4 matches the resolver's reply to the copy by the port the device sent the request from, and the reply reaches b4 before NAT restores that port. The device then gets the resolver's answer, while the Traffic page and the log record what the set did with the copy. Masquerading keeps the port unless another connection to the same resolver already holds it. KeeneticOS before 3.5, MAP-T with a shared IPv4 address and NAT rules with `--random` or `--random-fully` change the port of nearly every request.
- Requests sent from port 53 are not acted on. A resolver or device that sends its requests from UDP port 53 gets the replies on port 53, and such replies do not reach the queue. b4 ignores the copies of these requests, their replies pass unchanged, and the Traffic page and the log record nothing about them. For a resolver on the router, this concerns only the requests it sends upstream.
- After a lost copy, the device gets the resolver's answer. When copies arrive faster than b4 reads them, the kernel discards the excess, and the replies to those requests are handled like any other reply.

System Info shows the row **DNS queries copied, not held (NFLOG)** under **Kernel Capabilities** on these routers. It is available while b4 copies the requests, and unavailable while b4 holds some of them after conntrack, with the missing modules, or while the listener that receives the copies is stopped, with its error. On KeeneticOS the row **DNS queries queued before conntrack (raw)** is not shown, and an unavailable row names the firmware component to enable instead of packages. **Copy JSON** in System Info gives the counts of copies, of lost and ignored copies, and of replaced, dropped and unchanged replies under `firewall.dns_query_copy`.

## Log lines {#log-lines}

b4 logs these lines about copied requests:

| Log line | Meaning |
| --- | --- |
| `IPTABLES[iptables]: KeeneticOS runs its raw table after conntrack (kernel ...), so b4 copies DNS queries with NFLOG (group 537) instead of holding them in its queue` | b4 copies the requests of that binary, `iptables` or `ip6tables`. Outside KeeneticOS the line starts with the reason the raw table cannot queue them. Logged once |
| `IPTABLES[iptables]: b4 cannot copy DNS queries with NFLOG (...)` | Copying failed for the reason in the brackets, and b4 holds requests after conntrack. Outside KeeneticOS the line starts with the reason the raw table cannot queue them and reads `cannot copy DNS queries with NFLOG either`. Logged once |
| `DNS: the NFLOG copy of DNS queries stopped (...)` | The listener that receives the copies stopped, and replies are not replaced with b4's answer until it runs again. At its next check the firewall monitor starts it again or holds requests in the queue. With **Firewall Monitor Interval (seconds)** at `0` there is no such check, and the listener starts again only at a restart or at a save that rebuilds the firewall rules |
| `DNS: N copies of DNS queries were lost; ...` | Copies the kernel discarded, at most one such line every 5 minutes |
| `DNS: b4 already has 8192 DNS answers to deliver, ...` | b4 was already acting on 8192 requests, its limit, and the replies to the requests copied after that were not replaced with its answer |
| `DNS: b4 already has 64 DNS answers to deliver for the A query for ... with ID ...` | b4 was already acting on 64 copies of one request, with the same name, type and ID but sent from different sockets or devices, and the replies to further copies were not replaced. At most one such line a minute |
| `IPTABLES[iptables]: the nat rule "..." moves DNS queries to port ...` | A `nat` rule that changes the port, see above |

The decisions about each query appear in the log as `dns-` results, such as `dns-doh->`, `dns-pin` or `dns-ipv6-stripped`. The Traffic page shows them as the labels listed under [Checking the result](../dns.md#reading-the-result).
