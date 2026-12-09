import { useEffect, useRef, useState } from "react";
import { call, hubOffer, HubSet } from "@/api";

const HUB_LIMIT = 5;

export type HubOffer = HubSet & { more: number };

export function useHubOffers(hosts: readonly string[]): Record<string, HubOffer> {
  const [offers, setOffers] = useState<Record<string, HubOffer>>({});
  const asked = useRef(new Set<string>());
  const queue = useRef<Promise<boolean>>(Promise.resolve(true));

  useEffect(() => {
    const fresh = hosts.filter((host) => !asked.current.has(host));
    for (const host of fresh) asked.current.add(host);
    if (!fresh.length) return;
    queue.current = queue.current.then(async (answers) => {
      if (!answers) return false;
      for (const host of fresh) {
        try {
          const path = `/api/hub/sets?limit=${HUB_LIMIT}&domain=${encodeURIComponent(host)}`;
          const found = await call<{ sets?: HubSet[]; total?: number } | null>(path);
          if (!Array.isArray(found?.sets)) return false;
          const offer = hubOffer(found.sets);
          const more = Math.max((found.total ?? 1) - 1, 0);
          if (offer) setOffers((current) => ({ ...current, [host]: { ...offer, more } }));
        } catch {
          return false;
        }
      }
      return true;
    });
  }, [hosts]);

  return offers;
}
