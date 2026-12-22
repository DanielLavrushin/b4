import type { B4ResultStatus } from "@design";
import type { DiagCapability } from "@models/sysinfo";

export interface CapabilityHints {
  install: boolean;
  keenetic: boolean;
  notNeeded: boolean;
}

export const capabilityHints = (
  cap: DiagCapability,
  engineMode: string,
): CapabilityHints => {
  const notNeeded =
    !cap.available && cap.name === "packet_queue" && engineMode === "tun";
  const unmet = !cap.available && !notNeeded;
  return {
    install: unmet && (cap.packages?.length ?? 0) > 0,
    keenetic: unmet && cap.hint === "keenetic_netfilter",
    notNeeded,
  };
};

const engineTool: Record<string, string> = {
  nftables: "nft",
  nft: "nft",
  iptables: "iptables",
  "iptables-legacy": "iptables-legacy",
};

export const firewallToolStatus = (
  tool: { name: string; found: boolean },
  tools: { found: boolean }[],
  engine = "",
): B4ResultStatus => {
  if (tool.found) return "ok";
  if (engineTool[engine.toLowerCase()] === tool.name) return "error";
  return tools.some((other) => other.found) ? "neutral" : "error";
};
