import { useEffect, useSyncExternalStore } from "react";
import { ApiError } from "../api/client";

/**
 * KIN-574: a read that fails in the background leaves what was read before on the screen, unless the server refuses it now.
 * The registry of such reads is in the app's first load, with the notice (app/StaleNotice.tsx): it has to work when
 * nothing more can be fetched.
 */
interface Source {
  retry: () => unknown;
  /** When the read last succeeded: a dismissal covers it until it succeeds again. */
  okAt: number;
}

const sources = new Set<Source>();
/** The failures the person has put away: those that stood at that moment, no others. */
const dismissed = new Set<number>();
const listeners = new Set<() => void>();
const changed = () => listeners.forEach((l) => l());
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};
const shown = () => [...sources].some((s) => !dismissed.has(s.okAt));

/** Whether the app has to say that something on the screen may be out of date. */
export const useStale = () => useSyncExternalStore(subscribe, shown);

export const retryStale = () => sources.forEach((s) => void s.retry());

/** It returns for a read that was not failing now, or that fails after having succeeded again. */
export function dismissStale() {
  sources.forEach((s) => dismissed.add(s.okAt));
  changed();
}

interface Read<T> {
  isError: boolean;
  data: T | undefined;
  dataUpdatedAt: number;
  /** A screen that says itself that its new filter failed (ui/NotApplied): one failure is announced once. */
  notApplied?: boolean;
  refetch: (options?: { cancelRefetch?: boolean }) => unknown;
}

/** The server said no (a lost session, no right, no such object), not that it could not answer now. */
export const refused = (e: unknown) => e instanceof ApiError && e.status >= 400 && e.status < 500 && e.status !== 429;

/**
 * What a screen may show of a read: its data. The query cache drops it once the server refuses the read
 * (app/queryClient.ts); what is kept through any other failure is registered as possibly out of date.
 */
export function useShownData<T>(q: Read<T>): T | undefined {
  const data = q.data;
  const stale = q.isError && data !== undefined && !q.notApplied;
  const { refetch, dataUpdatedAt: okAt } = q;
  useEffect(() => {
    if (!stale) return;
    const source = { okAt, retry: () => refetch({ cancelRefetch: false }) }; // two screens of one read ask once
    sources.add(source);
    changed();
    return () => {
      sources.delete(source);
      changed();
    };
  }, [stale, okAt, refetch]);
  return data;
}

/** For a screen whose whole content is one read: true when the error stands instead of it. */
export function useLoadFailed<T>(q: Read<T>): boolean {
  return useShownData(q) === undefined && q.isError;
}
