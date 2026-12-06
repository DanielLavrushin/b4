import { useCallback, useEffect, useState } from "react";
import { B4Error, call } from "@/api";
import { ended, Run, runKey, Suite } from "@/discovery";
import { describeError } from "@/i18n";

const POLL_MS = 1500;

interface Polled {
  id: string;
  suite: Suite | null;
  error: string;
}

function useSuite(id: string, gone: () => void): Omit<Polled, "id"> {
  const [state, setState] = useState<Polled>({ id: "", suite: null, error: "" });

  useEffect(() => {
    if (!id) return undefined;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const poll = async () => {
      try {
        const next = await call<Suite>(`/api/discovery/status/${encodeURIComponent(id)}`);
        if (stopped) return;
        setState({ id, suite: next, error: "" });
        if (!ended(next)) timer = setTimeout(() => void poll(), POLL_MS);
      } catch (e) {
        if (stopped) return;
        if (e instanceof B4Error && e.status === 404) {
          gone();
          return;
        }
        setState((s) => ({ id, suite: s.id === id ? s.suite : null, error: describeError(e) }));
        timer = setTimeout(() => void poll(), POLL_MS);
      }
    };
    void poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [id, gone]);

  return id && state.id === id ? state : { suite: null, error: "" };
}

export function useRun(tabId: number | null, online: boolean) {
  const [run, setRun] = useState<Run | null | undefined>(undefined);
  const [otherId, setOtherId] = useState("");

  useEffect(() => {
    if (!tabId) return;
    const key = runKey(tabId);
    void chrome.storage.session.get<Record<string, Run | undefined>>(key).then((stored) => setRun(stored[key] ?? null));
  }, [tabId]);

  const save = useCallback(
    async (next: Run | null) => {
      if (next) await chrome.storage.session.set({ [runKey(next.tabId)]: next });
      else if (tabId) await chrome.storage.session.remove(runKey(tabId));
      setRun(next);
    },
    [tabId],
  );

  const drop = useCallback(() => void save(null), [save]);
  const forget = useCallback(() => setOtherId(""), []);
  const own = useSuite(run?.id ?? "", drop);
  const other = useSuite(otherId, forget);

  const ownId = run?.id;
  const watch = useCallback(async (): Promise<boolean> => {
    const live = await call<Suite | null>("/api/discovery/current").catch(() => null);
    if (!live?.id || live.id === ownId || ended(live)) return false;
    setOtherId(live.id);
    return true;
  }, [ownId]);

  const loaded = run !== undefined;
  useEffect(() => {
    if (online && loaded) void watch();
  }, [online, loaded, watch]);

  return {
    run: run ?? null,
    suite: own.suite,
    error: own.error,
    save,
    other: other.suite && !ended(other.suite) ? other.suite : null,
    watch,
  };
}
