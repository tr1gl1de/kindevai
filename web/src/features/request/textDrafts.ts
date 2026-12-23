// KIN-580: the words of the chat fields that were not sent yet, one entry per person, place and tab in localStorage. Written
// at once, so a reload or a closed tab has nothing to wait for. A tab writes its own entry only, and what a field shows is
// never changed by another tab. Where the device keeps nothing (blocked, full, a secret, too long), the words live as long as
// the page.
import { DRAFT_TTL_MS, kept, markDrafts, tab, TAIL } from "./forget";
import { looksSecret } from "./secret";

/** So many drafts at most, and none longer than this: what is on the device stays small. */
export const MAX_DRAFTS = 50;
export const MAX_CHARS = 20_000;

/** What a message does, where a chat takes several kinds (KIN-435). */
export type WrittenAs = "question" | "note" | "plan" | "interrupt";
/**
 * `requestKey` was made for `sent` (KIN-397): sending that again gives the first one back instead of a second. `as`: what the
 * field said the words would be when they were begun. `base` (KIN-609): a digest of the text the words were written over,
 * where they edit one, so that a newer one is not overwritten unseen.
 */
export type TextDraft = { text: string; as?: WrittenAs; requestKey?: string; sent?: string; base?: string };
/** `taken`: a copy of it is on the device under another tab, so an empty field does not come up with it again. */
type Entry = { at: number; value: TextDraft; taken?: boolean };

const storage = <T>(f: (s: Storage) => T): T | undefined => {
  try {
    return f(localStorage);
  } catch {
    return undefined;
  }
};

function parse(raw: string | null): Entry | undefined {
  try {
    const e = JSON.parse(raw ?? "null") as Entry | null;
    return typeof e?.at === "number" && typeof e.value?.text === "string" ? e : undefined;
  } catch {
    return undefined;
  }
}

const ownKey = (place: string) => `${TAIL}${place}#${tab}`;

/** The entries of a place on the device, of every tab; the expired ones go. */
function stored(place: string): { key: string; entry: Entry }[] {
  return (
    storage((s) =>
      Object.keys(s)
        .filter((key) => key.startsWith(`${TAIL}${place}#`))
        .flatMap((key) => {
          const entry = parse(s.getItem(key));
          if (entry && Date.now() - entry.at < DRAFT_TTL_MS) return [{ key, entry }];
          s.removeItem(key);
          return [];
        }),
    ) ?? []
  );
}

/** What this tab has of the place: in memory where the device would not take it. */
function ownEntry(place: string): Entry | undefined {
  const held = kept.get(place) as Entry | undefined;
  if (held && Date.now() - held.at < DRAFT_TTL_MS) return held;
  return stored(place).find((x) => x.key === ownKey(place))?.entry;
}

export const readOwn = (place: string): TextDraft | undefined => ownEntry(place)?.value;

const newest = (place: string) => stored(place).filter((x) => !x.entry.taken).sort((a, b) => b.entry.at - a.entry.at)[0];

/** For a field that comes up empty: this tab's words, else the newest of the place (of a tab that was closed, say). */
export const readText = (place: string): TextDraft | undefined => readOwn(place) ?? newest(place)?.entry.value;

/**
 * A field came up with `text` and this tab has no entry: its copy is written, with the request key. Once that is on the device
 * the entry it came from is marked, not removed: its tab may still be open.
 */
export function takeOver(place: string, text: string, from: object) {
  if (readOwn(place)) return;
  const source = newest(place);
  writeText(place, { ...source?.entry.value, text }, from);
  if (source?.entry.value.text !== text) return;
  storage((s) => {
    if (s.getItem(ownKey(place)) !== null) s.setItem(source.key, JSON.stringify({ ...source.entry, taken: true }));
  });
}

// Other fields of the same place in this tab (one that was opened again while a send was out): they show the same words.
type Hear = (text: string | undefined, gone: string) => void;
const fields = new Set<{ place: string; from: object; hear: Hear }>();
const watchers = new Set<() => void>();
/** Hears of every change of words in this tab, whatever their place. */
export function onDrafts(l: () => void) {
  watchers.add(l);
  return () => void watchers.delete(l);
}
const tell = (place: string, text: string | undefined, gone: string, from?: object) => {
  for (const l of watchers) l();
  for (const f of fields) if (f.place === place && f.from !== from) f.hear(text, gone);
};

/** `hear` gets the words another field of this tab wrote, or none with the words that were sent or discarded there. */
export function watchText(place: string, from: object, hear: Hear) {
  const field = { place, from, hear };
  fields.add(field);
  return () => void fields.delete(field);
}

/** KIN-581: whether another tab took over what this one has of the place on the device (takeLeft). */
export const takenElsewhere = (place: string) => !!storage((s) => parse(s.getItem(ownKey(place))))?.taken;

/** Hears that another tab took over something of this one; which it is, takenElsewhere tells. */
export const onTaken = (l: () => void) =>
  globalThis.addEventListener?.("storage", (e) => e.key?.startsWith(TAIL) && e.key.endsWith(`#${tab}`) && parse(e.newValue)?.taken && l());

/** The oldest go when a new one comes. */
function makeRoom(store: Storage, adding: string) {
  if (store.getItem(adding) !== null) return;
  const all = Object.keys(store)
    .filter((k) => k.startsWith(TAIL))
    .map((k) => ({ k, at: parse(store.getItem(k))?.at ?? 0 }))
    .sort((a, b) => a.at - b.at);
  for (const { k } of all.slice(0, Math.max(0, all.length - MAX_DRAFTS + 1))) store.removeItem(k);
}

const fits = (words: string, max: number) => words.length <= max && !looksSecret(words);

/** Writes this tab's words. */
export function writeText(place: string, value: TextDraft, from?: object) {
  const last = ownEntry(place);
  // A clock set back must not make newer words look older.
  const next: Entry = { at: Math.max(Date.now(), last?.at ?? 0), value };
  markDrafts();
  // What the key was made for is under the same rules as the words (it is them, with the files' ids).
  const whole = value.sent === undefined || fits(value.sent, 2 * MAX_CHARS);
  const disk: Entry = whole ? next : { at: next.at, value: { text: value.text, as: value.as, base: value.base } };
  const written =
    fits(value.text, MAX_CHARS) &&
    storage((s) => {
      makeRoom(s, ownKey(place));
      s.setItem(ownKey(place), JSON.stringify(disk));
      return true;
    });
  if (!written) storage((s) => s.removeItem(ownKey(place))); // nor an earlier part of it
  if (written && whole) kept.delete(place);
  else kept.set(place, next);
  if (value.text !== last?.value.text) tell(place, value.text, "", from);
}

/**
 * `words` were sent or discarded in this field: this tab's entry goes if it holds them (other words stay, without the used
 * key), and so does every other tab's entry with exactly the same words, so that they do not come back.
 */
export function forgetText(place: string, words: string, from?: object, confirmed?: string) {
  const gone = words.trim();
  const own = readOwn(place);
  if (own && own.text.trim() !== gone) writeText(place, { text: own.text, as: own.as, base: own.base }, from);
  else {
    kept.delete(place);
    storage((s) => s.removeItem(ownKey(place)));
  }
  forgetCopies(place, gone, confirmed);
  tell(place, undefined, gone, from);
}

/** What other tabs' entries of the place hold of a message that was sent: exactly its words, or its request key. */
export function forgetCopies(place: string, gone: string, confirmed?: string) {
  for (const { key, entry } of stored(place)) {
    if (key === ownKey(place)) continue;
    if (gone && entry.value.text.trim() === gone) storage((s) => s.removeItem(key));
    // A used key must not stand for other words later.
    else if (confirmed && entry.value.requestKey === confirmed)
      storage((s) => s.setItem(key, JSON.stringify({ ...entry, value: { text: entry.value.text, as: entry.value.as, base: entry.value.base } })));
  }
}

/** KIN-581: this tab's words left the field without being sent (they wait for the network): other tabs keep theirs. */
export function dropOwn(place: string, words: string, from?: object) {
  kept.delete(place);
  storage((s) => s.removeItem(ownKey(place)));
  tell(place, undefined, words.trim(), from);
}

/**
 * KIN-581: a message that waited when its page went away, for the field to take back: this tab's own (a reload), else, for
 * an empty field, one of another tab, which is marked and not removed: that tab may still be open.
 */
export function takeLeft(place: string, empty: boolean): TextDraft | undefined {
  const own = readOwn(place);
  if (own) {
    dropOwn(place, own.text);
    return own;
  }
  const other = empty ? newest(place) : undefined;
  if (other) storage((s) => s.setItem(other.key, JSON.stringify({ ...other.entry, taken: true })));
  return other?.entry.value;
}

/** KIN-609: the places at or under `under` that hold words: for what outlived the field it was typed into. */
export function placesUnder(under: string): string[] {
  const all = [...(storage((s) => Object.keys(s).filter((k) => k.startsWith(TAIL)).map((k) => k.slice(TAIL.length, k.lastIndexOf("#")))) ?? []), ...kept.keys()];
  return [...new Set(all)].filter((p) => (p === under || p.startsWith(`${under}/`)) && !!readText(p)?.text.trim()).sort();
}

/** KIN-609: whether these words are on the device: not in a full or blocked store, nor a secret or too long a text. */
export const onDevice = (place: string, text: string) => stored(place).some((x) => x.entry.value.text === text);
