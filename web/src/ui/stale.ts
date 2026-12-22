import { useEffect, useSyncExternalStore } from "react";
import { ApiError } from "../api/client";

/**
 * KIN-574: a read that fails in the background leaves what was read before on the screen, unless the server refuses it now.
 * The registry of such reads is in the app's first load, with the notice (app/StaleNotice.tsx): it has to work when
 * nothing more can be fetched.
 */
interface Source {
  retry: () => unknown;
  /** When the read last succeeded: a notice dismissed after that stays dismissed. */
  okAt: number;
}

let sources: readonly Source[] = [];
let dismissedAt = 0;
const listeners = new Set<() => void>();
const changed = () => listeners.forEach((l) => l());
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};
const shown = () => sources.some((s) => s.okAt > dismissedAt);

/** Whether the app has to say that something on the screen may be out of date. */
export const useStale = () => useSyncExternalStore(subscribe, shown);

export const retryStale = () => sources.forEach((s) => void s.retry());

/** It returns for a read that fails after having succeeded again since now. */
export function dismissStale() {
  dismissedAt = Date.now();
  changed();
}

interface Read<T> {
  isError: boolean;
  data: T | undefined;
  error: unknown;
  dataUpdatedAt: number;
  refetch: (options?: { cancelRefetch?: boolean }) => unknown;
}

/** The server said no (a lost session, no right, no such object), not that it could not answer now. */
const refused = (e: unknown) => e instanceof ApiError && e.status >= 400 && e.status < 500 && e.status !== 429;

/**
 * What a screen may show of a read: its data, or nothing once the server refuses it (the query cache keeps the old data,
 * so a screen never renders `q.data` itself where that matters). Data kept through any other failure is registered as
 * possibly out of date.
 */
export function useShownData<T>(q: Read<T>): T | undefined {
  const data = q.isError && refused(q.error) ? undefined : q.data;
  const stale = q.isError && data !== undefined;
  const { refetch, dataUpdatedAt: okAt } = q;
  useEffect(() => {
    if (!stale) return;
    const source = { okAt, retry: () => refetch({ cancelRefetch: false }) }; // two screens of one read ask once
    sources = [...sources, source];
    changed();
    return () => {
      sources = sources.filter((s) => s !== source);
      changed();
    };
  }, [stale, okAt, refetch]);
  return data;
}

/** For a screen whose whole content is one read: true when the error stands instead of it. */
export function useLoadFailed<T>(q: Read<T>): boolean {
  return useShownData(q) === undefined && q.isError;
}
