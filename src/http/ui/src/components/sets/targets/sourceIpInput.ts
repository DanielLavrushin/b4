import * as ipaddr from "ipaddr.js";
import { isIpTarget } from "./catchall";

const BYTE_ORDER_MARK = String.fromCharCode(0xfeff);

export const splitSourceIpInput = (value: string): string[] =>
  value.replace(/\s*-\s*/g, "-").split(/[\s,|]+/).filter(Boolean);

export const isSourceIp = (raw: string): boolean => {
  if (raw.includes(BYTE_ORDER_MARK)) return false;
  const value = raw.trim();
  if (!value.includes("-")) {
    if (!isIpTarget(value)) return false;
    const [address, bits] = value.split("/");
    const parsed = ipaddr.parse(address);
    return !(
      bits !== undefined &&
      parsed instanceof ipaddr.IPv6 &&
      parsed.isIPv4MappedAddress() &&
      Number(bits) < 96
    );
  }
  const parts = value.split("-").map((part) => part.trim());
  if (parts.length !== 2 || parts.some((part) => part.includes("/") || !isIpTarget(part))) {
    return false;
  }
  const first = ipaddr.process(parts[0]);
  const last = ipaddr.process(parts[1]);
  if (first.kind() !== last.kind()) return false;
  const a = first.toByteArray();
  const b = last.toByteArray();
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return a[i] < b[i];
  }
  return true;
};
