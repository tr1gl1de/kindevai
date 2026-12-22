// KIN-580: the words of the chat fields that were not sent yet, one entry per person and place in localStorage. Written at
// once, so a reload or a closed tab has nothing to wait for, and no late job can bring old words back. Another tab hears of
// every change by the `storage` event. Where the device keeps nothing (blocked, full, a secret, too long), the words live as
// long as the page.
import { DRAFT_TTL_MS, kept, markDrafts, TAIL } from "./forget";
import { looksSecret } from "./secret";

/** So many drafts at most, and none longer than this: what is on the device stays small. */
export const MAX_DRAFTS = 50;
export const MAX_CHARS = 20_000;

/** `requestKey` was made for `sent` (KIN-397): sending that again gives the first one back instead of a second. */
export type TextDraft = { text: string; requestKey?: string; sent?: string };
type Entry = { at: number; value: TextDraft };

const storage = <T>(f: (s: Storage) => T): T | undefined => {
  try {
    return f(localStorage);
  } catch {
    return undefined;
  }
};

export function parseDraft(raw: string | null | undefined): Entry | undefined {
  try {
    const e = JSON.parse(raw ?? "null") as Entry | null;
    return typeof e?.at === "number" && typeof e.value?.text === "string" ? e : undefined;
  } catch {
    return undefined;
  }
}

const entry = (place: string) => (kept.get(place) as Entry | undefined) ?? parseDraft(storage((s) => s.getItem(TAIL + place)));

export function readText(place: string): TextDraft | undefined {
  const e = entry(place);
  if (!e) return undefined;
  if (Date.now() - e.at < DRAFT_TTL_MS) return e.value;
  removeText(place);
  return undefined;
}

// Other fields of the same place on this page: the browser tells a `storage` event to other tabs only.
type Hear = (text: string | undefined, before: string) => void;
const fields = new Set<{ place: string; from: object; hear: Hear }>();
const tell = (place: string, text: string | undefined, before: string, from?: object) => {
  for (const f of fields) if (f.place === place && f.from !== from) f.hear(text, before);
};

/** `hear` gets the words another tab or field saved, and the ones before; no words: they were sent or discarded there. */
export function watchText(place: string, from: object, hear: Hear) {
  const field = { place, from, hear };
  const onStorage = (e: StorageEvent) => {
    if (e.key === TAIL + place) hear(parseDraft(e.newValue)?.value.text, parseDraft(e.oldValue)?.value.text ?? "");
  };
  fields.add(field);
  window.addEventListener("storage", onStorage);
  return () => {
    fields.delete(field);
    window.removeEventListener("storage", onStorage);
  };
}

export function removeText(place: string, from?: object) {
  const before = entry(place)?.value.text;
  kept.delete(place);
  storage((s) => s.removeItem(TAIL + place));
  if (before !== undefined) tell(place, undefined, before, from);
}

/** The oldest go when a new one comes. */
function makeRoom(store: Storage, adding: string) {
  if (store.getItem(adding) !== null) return;
  const all = Object.keys(store)
    .filter((k) => k.startsWith(TAIL))
    .map((k) => ({ k, at: parseDraft(store.getItem(k))?.at ?? 0 }))
    .sort((a, b) => a.at - b.at);
  for (const { k } of all.slice(0, Math.max(0, all.length - MAX_DRAFTS + 1))) store.removeItem(k);
}

export function writeText(place: string, value: TextDraft, from?: object) {
  const last = entry(place);
  // A clock set back must not make newer words look older.
  const next: Entry = { at: Math.max(Date.now(), last?.at ?? 0), value };
  markDrafts(place.split("/")[0]!); // "<person>/<place>"
  const stored =
    value.text.length <= MAX_CHARS &&
    !looksSecret(value.text) &&
    storage((s) => {
      makeRoom(s, TAIL + place);
      s.setItem(TAIL + place, JSON.stringify(next));
      return true;
    });
  if (stored) {
    kept.delete(place);
  } else {
    storage((s) => s.removeItem(TAIL + place)); // nor an earlier part of it
    kept.set(place, next);
  }
  if (value.text !== last?.value.text) tell(place, value.text, last?.value.text ?? "", from);
}
