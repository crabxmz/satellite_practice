import { useEffect, useRef, useState } from "react";
import { simNow } from "../lib/clock";

export interface PollState<T> {
  data: T | undefined;
  error: Error | undefined;
  loading: boolean;
  updatedAt: Date | undefined;
}

/**
 * Calls `fetcher` now and then every `intervalMs`. Each in-flight request is
 * aborted on unmount or when `deps` change. On a failed refresh the last good
 * data is kept, so the console shows stale data plus an error, not a blank
 * screen.
 */
export function usePolling<T>(
  fetcher: (signal: AbortSignal) => Promise<T>,
  intervalMs: number,
  deps: unknown[] = [],
): PollState<T> {
  const [state, setState] = useState<PollState<T>>({ data: undefined, error: undefined, loading: true, updatedAt: undefined });
  const fetcherRef = useRef(fetcher);
  fetcherRef.current = fetcher;

  useEffect(() => {
    let controller: AbortController | undefined;
    let cancelled = false;

    const run = async () => {
      controller?.abort();
      controller = new AbortController();
      try {
        const data = await fetcherRef.current(controller.signal);
        if (!cancelled) setState({ data, error: undefined, loading: false, updatedAt: simNow() });
      } catch (err) {
        if (cancelled || (err as Error).name === "AbortError") return;
        setState((s) => ({ ...s, error: err as Error, loading: false }));
      }
    };

    setState((s) => ({ ...s, loading: true }));
    void run();
    const id = setInterval(run, intervalMs);
    return () => {
      cancelled = true;
      clearInterval(id);
      controller?.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [intervalMs, ...deps]);

  return state;
}

/** Re-renders every `ms` and returns the current (simulation-aware) time. Drives the clock and countdowns. */
export function useNow(ms = 1000): Date {
  const [now, setNow] = useState(simNow);
  useEffect(() => {
    const id = setInterval(() => setNow(simNow()), ms);
    return () => clearInterval(id);
  }, [ms]);
  return now;
}

/** Tracks an element's width so SVG charts can be responsive. */
export function useElementWidth<E extends HTMLElement>(fallback = 800) {
  const ref = useRef<E>(null);
  const [width, setWidth] = useState(fallback);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([entry]) => {
      const w = entry?.contentRect.width;
      if (w && w > 0) setWidth(w);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, width] as const;
}
