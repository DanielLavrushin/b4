import { useCallback, useEffect, useRef, useState } from "react";
import { address, call } from "@/api";
import { TabState } from "@/hosts";
import { describeError } from "@/i18n";
import { AsnLookup, hostsToAsk, IpInfo, mergeAddresses, remember, rememberSet } from "@/net";

const QUIET_MS = 400;
const SETTLE_MS = 1500;
const FLUSH_MS = 250;
const CACHE = "net:";
const ANSWERS_BATCH = 32;

export interface NetLookup {
  asn?: AsnLookup;
  error?: string;
  place?: IpInfo;
}

async function feedUrl(): Promise<string> {
  const b4 = await address();
  if (!b4) return "";
  const { token = "" } = await chrome.storage.local.get<{ token?: string }>("token");
  const query = token ? `?token=${encodeURIComponent(token)}` : "";
  return `${b4.replace(/^http/, "ws")}/api/ws/connections${query}`;
}

async function lookup(ip: string, update: (part: NetLookup) => void): Promise<void> {
  const key = CACHE + ip;
  const stored = (await chrome.storage.session.get<Record<string, NetLookup>>(key))[key];
  if (stored) return update(stored);
  const q = encodeURIComponent(ip);
  const out: NetLookup = {};
  await Promise.all([
    call<AsnLookup>(`/api/asn/lookup?ip=${q}`).then(
      (asn) => {
        out.asn = asn;
        update({ asn });
      },
      (e: unknown) => update({ error: describeError(e) }),
    ),
    call<IpInfo>(`/api/integration/ipinfo?ip=${q}`).then(
      ({ hostname, city, region, country }) => {
        out.place = { hostname, city, region, country };
        update({ place: out.place });
      },
      () => undefined,
    ),
  ]);
  if (out.asn) await chrome.storage.session.set({ [key]: out });
}

function useFeed(active: boolean) {
  const known = useRef(new Map<string, string[]>());
  const sets = useRef(new Map<string, string>());
  const [snapshot, setSnapshot] = useState<ReadonlyMap<string, string[]>>(new Map());
  const [bySet, setBySet] = useState<ReadonlyMap<string, string>>(new Map());
  const [settled, setSettled] = useState(false);
  const [again, setAgain] = useState(0);
  const open = useRef(false);

  useEffect(() => {
    const wake = () => {
      if (!open.current) setAgain((n) => n + 1);
    };
    window.addEventListener("focus", wake);
    return () => window.removeEventListener("focus", wake);
  }, []);

  useEffect(() => {
    if (!active) return undefined;
    open.current = true;
    let ws: WebSocket | undefined;
    let closed = false;
    let quiet: ReturnType<typeof setTimeout> | undefined;
    let flush: ReturnType<typeof setTimeout> | undefined;
    const settle = () => {
      clearTimeout(quiet);
      quiet = undefined;
      clearTimeout(cap);
      setSettled(true);
    };
    const cap = setTimeout(settle, SETTLE_MS);
    const lost = () => {
      open.current = false;
      settle();
    };
    void feedUrl().then((url) => {
      if (closed) return;
      if (!url) return lost();
      try {
        ws = new WebSocket(url);
      } catch {
        return lost();
      }
      ws.onopen = () => (quiet = setTimeout(settle, QUIET_MS));
      ws.onmessage = (e: MessageEvent) => {
        if (quiet) {
          clearTimeout(quiet);
          quiet = setTimeout(settle, QUIET_MS);
        }
        const line = String(e.data);
        const address = remember(known.current, line);
        if (rememberSet(sets.current, line) || address)
          flush ??= setTimeout(() => {
            flush = undefined;
            setSnapshot(new Map(known.current));
            setBySet(new Map(sets.current));
          }, FLUSH_MS);
      };
      ws.onerror = ws.onclose = lost;
    });
    return () => {
      closed = true;
      open.current = false;
      clearTimeout(quiet);
      clearTimeout(cap);
      clearTimeout(flush);
      if (ws) ws.onmessage = ws.onerror = ws.onclose = null;
      ws?.close();
      setSettled(false);
    };
  }, [active, again]);

  return { known: snapshot, bySet, settled };
}

function useAnswers(hosts: readonly string[]) {
  const [answers, setAnswers] = useState<Record<string, string[]>>({});
  const asked = useRef(new Set<string>());

  useEffect(() => {
    const fresh = hostsToAsk(asked.current, hosts);
    for (let i = 0; i < fresh.length; i += ANSWERS_BATCH) {
      const batch = fresh.slice(i, i + ANSWERS_BATCH);
      void call<Record<string, string[]> | null>(`/api/dns/answers?domain=${encodeURIComponent(batch.join(","))}`)
        .catch(() => null)
        .then((found) =>
          setAnswers((current) => ({ ...current, ...Object.fromEntries(batch.map((h) => [h, found?.[h] ?? []])) })),
        );
    }
  }, [hosts]);

  return answers;
}

export function useNetwork(tab: TabState | undefined, hosts: readonly string[], watch = false) {
  const feed = useFeed(hosts.length > 0 || watch);
  const answers = useAnswers(hosts);
  const [lookups, setLookups] = useState<Record<string, NetLookup>>({});
  const asked = useRef(new Set<string>());
  const { known, settled } = feed;

  const addresses = useCallback(
    (host: string): string[] | undefined => {
      const answered = answers[host];
      const ready = known.has(host) || !!answered?.length || (settled && answered !== undefined);
      return ready ? mergeAddresses(known.get(host), tab?.hosts[host]?.ips, answered) : undefined;
    },
    [known, settled, tab, answers],
  );

  useEffect(() => {
    for (const ip of new Set(hosts.flatMap((h) => addresses(h) ?? []))) {
      if (asked.current.has(ip)) continue;
      asked.current.add(ip);
      const merge = (part: NetLookup) => setLookups((current) => ({ ...current, [ip]: { ...current[ip], ...part } }));
      void lookup(ip, merge).catch((e: unknown) => merge({ error: describeError(e) }));
    }
  }, [hosts, addresses]);

  return { addresses, lookups, bySet: feed.bySet };
}
