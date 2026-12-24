// KIN-581: whether requests get through. The browser's own answer (navigator.onLine, its events) is only a hint: it is true
// behind a dead Wi-Fi and can be false beside a server that answers. So a failed request or the browser's event raises a
// doubt, a probe settles it, and any answer of the server itself (not of a portal or a proxy before it) ends "offline".
import { onlineManager } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";
import type { Health } from "./types";

/** A probe with no answer for so long has failed: a dead connection may keep a request open for minutes. */
const PROBE_MS = 8000;
const FIRST_WAIT_MS = 3000;
const MAX_WAIT_MS = 30_000;

let offline = false;
/** A probe failed in a hidden page (a phone puts its network to sleep there): asked again when it is shown. */
let doubt = false;
let answers = 0;
let wait = FIRST_WAIT_MS;
let timer: ReturnType<typeof setTimeout> | undefined;
let probing: Promise<boolean> | undefined;
const listeners = new Set<() => void>();
const hidden = () => globalThis.document?.visibilityState === "hidden";

// Queries are read again when the connection is back; "back" is what is known here, not the browser's event.
onlineManager.setEventListener(() => undefined);

export const isOffline = () => offline;

/** Called on every change, and when a doubt was settled: what waits for the connection may then go. */
export function onConnection(l: () => void): () => void {
  listeners.add(l);
  return () => void listeners.delete(l);
}

export const useOffline = () => useSyncExternalStore(onConnection, isOffline);

function settle(now: boolean) {
  const news = offline !== now || doubt;
  offline = now;
  doubt = false;
  onlineManager.setOnline(!now);
  if (news) listeners.forEach((l) => l());
}

/** The server itself answered, whatever it said. */
export function reached() {
  answers++;
  clearTimeout(timer);
  wait = FIRST_WAIT_MS;
  if (offline || doubt) settle(false);
}

/**
 * An answer came to a request. `ours`: it reads like the server's own. A sign-in page of the Wi-Fi or a proxy's 502 proves
 * nothing: a probe finds out.
 */
export function answered(ours: boolean) {
  if (ours) reached();
  else if (!offline) void checkConnection();
}

/** A proxy's word that the server is not there now, or the server's that it cannot: later it may. */
export const gatewayStatus = (status: number) => status === 502 || status === 503 || status === 504;

/** Asks the server whether it can be reached; true when it answered itself. One probe at a time. */
export function checkConnection(): Promise<boolean> {
  return (probing ??= probe().finally(() => (probing = undefined)));
}

async function probe(): Promise<boolean> {
  clearTimeout(timer);
  const before = answers;
  const give = new AbortController();
  const slow = setTimeout(() => give.abort(), PROBE_MS);
  try {
    const res = await fetch("/api/health", { cache: "no-store", signal: give.signal });
    if (((await res.json()) as Partial<Health> | null)?.status !== "ok") throw new Error("not the server");
    reached();
    return true;
  } catch {
    if (answers !== before) return true; // another request got through meanwhile
    if (hidden() && !offline) {
      doubt = true;
      return false;
    }
    settle(true);
    timer = setTimeout(() => void (hidden() ? undefined : checkConnection()), wait);
    wait = Math.min(MAX_WAIT_MS, wait * 2);
    return false;
  } finally {
    clearTimeout(slow);
  }
}

globalThis.addEventListener?.("offline", () => void checkConnection());
globalThis.addEventListener?.("online", () => (offline || doubt) && void checkConnection());
globalThis.document?.addEventListener("visibilitychange", () => !hidden() && (offline || doubt) && void checkConnection());
