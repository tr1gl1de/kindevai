// KIN-581: a chat message that waits for the network: one per person and chat, in sight in its list, to be taken back at
// any time before it goes. It lives as long as the page, whichever screen is open; on the device it is a draft like any
// other (textDrafts.ts), so a reload makes it words in the field again and never sends it.
import { api, ApiError, isApiError } from "../../api/client";
import { checkConnection, gatewayStatus, isOffline, onConnection } from "../../api/connection";
import type { DiscussionAttachment, SessionStatus } from "../../api/types";
import { DRAFT_TTL_MS, kept, live, session } from "./forget";
import { forgetCopies, forgetText, dropOwn, onTaken, takenElsewhere, writeText, type WrittenAs } from "./textDrafts";

/** No answer for so long: is it the network? */
const SLOW_MS = 15_000;
/** The server is there but cannot take it (502, 503, 504): asked again after so long, then twice as long each time. */
const FIRST_RETRY_MS = 3000;
const MAX_RETRY_MS = 30_000;
const notNow = (e: unknown) => e instanceof ApiError && gatewayStatus(e.status);

export interface Message {
  text: string;
  /** What the request key was made for (useDraft). */
  sent: string;
  requestKey: string;
  /** The files it carries (the plan chat). */
  files?: DiscussionAttachment[];
  /** What it was written as, where a chat takes several kinds (KIN-435): it goes as that or not at all. */
  as?: WrittenAs;
}

export interface Sending {
  /** Sends it, under the same key every time: the server stores one message however often it comes. */
  post: (signal: AbortSignal) => Promise<unknown>;
  /**
   * Notes what the message is written for as it is now; the answer tells before the message goes by itself whether that is
   * still so. `tried`: an earlier try may have arrived, its answer lost; `requestKey`: the draft's. Left out: the words mean the same whenever they come.
   */
  mark?: () => Still;
  /** KIN-422: it is for this very moment and never waits: without an answer it is rejected with NotKept, and nothing of it is left here. */
  onlyNow?: boolean;
}
export type Still = (tried: boolean, requestKey: string) => Promise<boolean>;

export interface Unsent extends Message, Sending {
  /** When it was sent, for the drafts' day (forget.ts reads it). */
  at: number;
  since: number;
  tried: boolean;
  still?: Still;
  /** `held`: it did not go and will not by itself; `why` says it, and the person decides. */
  state: "waiting" | "sending" | "held";
  why?: "moved" | "old" | "elsewhere" | { error: unknown };
}

// Beside the drafts in memory, so whatever forgets them (a sign-out, another person, a day) forgets this too.
const TAIL = "/unsent";
const slot = (place: string) => place + TAIL;
/** Where its words are kept on the device. */
export const leftAt = (place: string) => `${place}/waiting`;

const listeners = new Set<() => void>();
const changed = () => listeners.forEach((l) => l());
export const watchUnsent = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};

export function unsentOf(place: string): Unsent | undefined {
  const m = kept.get(slot(place)) as Unsent | undefined;
  return m && live(m.since) ? m : undefined;
}

function put(place: string, m: Unsent) {
  kept.set(slot(place), m);
  changed();
}

/** Whether it is still the same message, not taken back and not forgotten: asked after every wait. */
const same = (place: string, m: Unsent) => {
  const now = unsentOf(place);
  return now?.requestKey === m.requestKey && now.at === m.at;
};

const hold = (place: string, m: Unsent, why: Unsent["why"]) => void (same(place, m) && put(place, { ...m, state: "held", why }));

/** Another tab has its words in a field now and may have changed them: two versions must not both go by themselves. */
function holdTaken(place: string, m: Unsent) {
  if (!takenElsewhere(leftAt(place))) return false;
  hold(place, m, "elsewhere");
  return true;
}

export class OneAtATime extends Error {}

/** An `onlyNow` message that got no answer. `tried`: it was under way, so the server may have it. */
export class NotKept extends Error {
  constructor(readonly tried: boolean) {
    super("not kept");
  }
}

/** One try. A connection that dies under it ends it: the same key makes sending it again safe. */
async function attempt(post: Sending["post"]) {
  const give = new AbortController();
  const off = onConnection(() => isOffline() && give.abort());
  const slow = setTimeout(() => void checkConnection(), SLOW_MS);
  try {
    return await post(give.signal);
  } catch (e) {
    throw give.signal.aborted ? new ApiError(0, "network") : e;
  } finally {
    off();
    clearTimeout(slow);
  }
}

/**
 * Sends a message now, or leaves it waiting when there is no network. Resolves to whether the server has it; rejects with
 * the server's refusal, and then nothing waits. A message sent before that still waits is not overtaken (OneAtATime).
 */
export async function sendOrWait(place: string, m: Message, how: Sending): Promise<boolean> {
  if (unsentOf(place)) throw new OneAtATime();
  const since = session();
  const still = how.mark?.();
  const wait = (tried: boolean) => {
    if (!live(since)) return; // signed out meanwhile: nothing of it stays
    writeText(leftAt(place), { text: m.text, as: m.as, sent: m.sent, requestKey: m.requestKey });
    put(place, { ...m, ...how, still, at: Date.now(), since, tried, state: "waiting" });
  };
  if (isOffline()) {
    if (how.onlyNow) throw new NotKept(false);
    wait(false);
    return false;
  }
  try {
    await attempt(how.post);
    return true;
  } catch (e) {
    if (how.onlyNow) {
      if (!isApiError(e, "network") && !notNow(e)) throw e;
      await checkConnection();
      throw new NotKept(true);
    }
    if (!(isApiError(e, "network") || notNow(e)) || (!isOffline() && (await checkConnection()))) throw e;
    wait(true);
    return false;
  }
}

/** Taken back, unless it is on its way: its words are the caller's now. */
export function takeBack(place: string): Unsent | undefined {
  const m = unsentOf(place);
  if (!m || m.state === "sending") return undefined;
  kept.delete(slot(place));
  dropOwn(leftAt(place), m.text);
  changed();
  return m;
}

/** The person says that a held one shall go as it is. */
export async function sendAnyway(place: string) {
  const m = unsentOf(place);
  if (m?.state !== "held") return;
  // The person has decided about the copy in the other tab too.
  if (m.why === "elsewhere") writeText(leftAt(place), { text: m.text, as: m.as, sent: m.sent, requestKey: m.requestKey });
  // Without a network it waits again, for what is known now.
  put(place, { ...m, state: "waiting", why: undefined, still: isOffline() ? m.mark?.() : undefined, at: Date.now() });
  if (!isOffline()) await go(place);
}

const going = new Set<string>();
/** How long the next try of a place waits, while the server is there and cannot. */
const waits = new Map<string, number>();
function later(place: string) {
  const ms = waits.get(place) ?? FIRST_RETRY_MS;
  waits.set(place, Math.min(MAX_RETRY_MS, ms * 2));
  setTimeout(() => void go(place), ms);
}

async function go(place: string) {
  const m = unsentOf(place);
  if (m?.state !== "waiting" || going.has(place) || isOffline() || holdTaken(place, m)) return;
  going.add(place);
  try {
    // The cookie may be another person's by now, or nobody's.
    const s = await api<SessionStatus>("GET", "/api/auth/session");
    if (!s.authenticated || s.user?.id !== place.split("/")[0]) return hold(place, m, { error: new ApiError(401, "unauthenticated") });
    if (Date.now() - m.at > DRAFT_TTL_MS) return hold(place, m, "old");
    if (m.still && !(await m.still(m.tried, m.requestKey))) return hold(place, m, "moved");
    if (!same(place, m) || holdTaken(place, m)) return;
    put(place, { ...m, state: "sending" });
    await attempt(m.post);
    waits.delete(place);
    if (!same(place, m)) return;
    kept.delete(slot(place));
    forgetText(leftAt(place), m.text, undefined, m.requestKey);
    forgetCopies(place, m.text, m.requestKey);
    changed();
  } catch (e) {
    if (!same(place, m)) return;
    const tried = m.tried || unsentOf(place)?.state === "sending";
    if (notNow(e) || (isApiError(e, "network") && isOffline())) {
      put(place, { ...m, state: "waiting", tried });
      if (!isOffline()) later(place);
    } else put(place, { ...m, state: "held", why: { error: e }, tried });
  } finally {
    going.delete(place);
  }
}

/**
 * For `mark`: whether the conversation is as the person saw it. `seen`: the ids on screen then. One's own message with this
 * draft's request key is this one, if it was tried: its answer was lost, and sending it again gives it back. Not by its
 * words: the server stores what a person can see (KIN-620).
 */
export function noNews(seen: ReadonlySet<string>, now: { id: string; requestKey?: string }[], requestKey: string, tried: boolean): boolean {
  const news = now.filter((m) => !seen.has(m.id));
  return news.length === 0 || (tried && !!requestKey && news.some((m) => m.requestKey === requestKey));
}

const places = () => [...kept.keys()].filter((key) => key.endsWith(TAIL)).map((key) => key.slice(0, -TAIL.length));
onConnection(() => {
  if (isOffline()) return;
  waits.clear();
  for (const place of places()) void go(place);
});
onTaken(() => {
  for (const place of places()) {
    const m = unsentOf(place);
    if (m?.state === "waiting") holdTaken(place, m);
  }
});
