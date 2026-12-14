import { MAX_HOST_IPS } from "./hosts";

export interface AsnOrigin {
  id: string;
  name: string;
}

export interface AsnLookup {
  ip: string;
  prefix: string;
  asns: AsnOrigin[];
}

export interface IpInfo {
  hostname?: string;
  city?: string;
  region?: string;
  country?: string;
}

const DNS_PORT = "53";
export const MAX_FEED_HOSTS = 2000;

function put<V>(map: Map<string, V>, host: string, value: V) {
  map.delete(host);
  map.set(host, value);
  const [oldest] = map.keys();
  if (map.size > MAX_FEED_HOSTS && oldest !== undefined) map.delete(oldest);
}

export function splitHostPort(value: string): { ip: string; port: string } | null {
  const m = /^\[([^\]]+)\]:(\d+)$/.exec(value) ?? /^([^:\s]+):(\d+)$/.exec(value);
  return m ? { ip: m[1], port: m[2] } : null;
}

function connection(line: string): { host: string; ip: string; byName: string; byAddress: string } | null {
  const fields = line.split(",");
  if (fields.length < 7) return null;
  const host = fields[3].trim().toLowerCase().replace(/\.$/, "");
  const dest = splitHostPort(fields[6].trim());
  if (!host || !dest || dest.port === DNS_PORT) return null;
  return { host, ip: dest.ip, byName: fields[2].trim(), byAddress: fields[5].trim() };
}

export function connectionAddress(line: string): { host: string; ip: string } | null {
  const seen = connection(line);
  return seen && { host: seen.host, ip: seen.ip };
}

export function rememberSet(sets: Map<string, string>, line: string): boolean {
  const seen = connection(line);
  if (!seen) return false;
  const set = seen.byName ? "" : seen.byAddress;
  if ((sets.get(seen.host) ?? "") === set) {
    if (set) put(sets, seen.host, set);
    return false;
  }
  if (set) put(sets, seen.host, set);
  else sets.delete(seen.host);
  return true;
}

export function remember(known: Map<string, string[]>, line: string): boolean {
  const seen = connectionAddress(line);
  if (!seen) return false;
  const list = known.get(seen.host) ?? [];
  if (list[0] === seen.ip) {
    put(known, seen.host, list);
    return false;
  }
  put(known, seen.host, [seen.ip, ...list.filter((ip) => ip !== seen.ip)].slice(0, MAX_HOST_IPS));
  return true;
}

export function mergeAddresses(...lists: (readonly string[] | undefined)[]): string[] {
  return [...new Set(lists.flatMap((list) => list ?? []))].slice(0, MAX_HOST_IPS);
}

export function hostsToAsk(asked: Set<string>, hosts: readonly string[]): string[] {
  for (const host of asked) if (!hosts.includes(host)) asked.delete(host);
  const fresh = hosts.filter((host) => !asked.has(host));
  for (const host of fresh) asked.add(host);
  return fresh;
}

function originText({ id, name }: AsnOrigin): string {
  const tag = `AS${id}`;
  const holder = name.trim();
  if (!holder) return tag;
  const tagged = holder.toUpperCase().startsWith(tag) && !/\d/.test(holder.charAt(tag.length));
  return tagged ? holder : `${tag} ${holder}`;
}

export function asnText(lookup: AsnLookup): string {
  const origins = lookup.asns.map(originText).join(", ");
  return [origins, lookup.prefix].filter(Boolean).join(" · ");
}

export function placeText(info: IpInfo): string {
  const place = [info.city, info.region, info.country].filter(Boolean).join(", ");
  return [place, info.hostname].filter(Boolean).join(" · ");
}
