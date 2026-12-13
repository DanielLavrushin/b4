import { useEffect, useRef, useState } from "react";
import { B4Error, call, HubFound, hubSearch, HubSet } from "@/api";

const HUB_LIMIT = 5;

export type HubOffer = HubSet & { more: number };

export function useHubOffers(hosts: readonly string[]): { offers: Record<string, HubOffer>; off: boolean } {
  const [offers, setOffers] = useState<Record<string, HubOffer>>({});
  const [off, setOff] = useState(false);
  const [round, setRound] = useState(0);
  const asked = useRef(new Set<string>());
  const queue = useRef<Promise<boolean>>(Promise.resolve(true));

  useEffect(() => {
    if (!off) return undefined;
    const again = () => {
      asked.current.clear();
      queue.current = Promise.resolve(true);
      setRound((n) => n + 1);
    };
    window.addEventListener("focus", again);
    return () => window.removeEventListener("focus", again);
  }, [off]);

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
          setOff(false);
          const { offer, more } = found;
          if (offer) setOffers((current) => ({ ...current, [host]: { ...offer, more } }));
        } catch (e) {
          if (e instanceof B4Error && e.code === "hub_disabled") setOff(true);
          return false;
        }
      }
      return true;
    });
  }, [hosts, round]);

  return { offers, off };
}
