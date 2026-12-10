import { useEffect, useRef, useState } from "react";
import { call, HubFound, hubSearch, HubSet } from "@/api";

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
          const ask = (limit: number) =>
            call<HubFound | null>(`/api/hub/sets?limit=${limit}&domain=${encodeURIComponent(host)}`);
          const found = await hubSearch(ask, HUB_LIMIT);
          if (!found) return false;
          const { offer, more } = found;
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
