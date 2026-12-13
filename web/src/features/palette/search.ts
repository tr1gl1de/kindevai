/** Something the palette opens. It only ever leads to an address: nothing is done from here. */
export interface Entry {
  id: string;
  to: string;
  label: string;
  /** Shown beside the name and searched too, after it. */
  hint?: string;
}

const fold = (s: string) => s.normalize("NFC").toLowerCase().replaceAll("ё", "е");
const words = (s: string) => fold(s).split(/\s+/).filter(Boolean);

/** How well one word of the query fits; 0 when it is nowhere. */
function fit(word: string, label: string, hint: string): number {
  const at = label.indexOf(word);
  if (at === 0) return 4;
  if (at > 0) return /[\p{L}\p{N}]/u.test(label.charAt(at - 1)) ? 2 : 3;
  return hint.includes(word) ? 1 : 0;
}

/** Every word of the query must be in the name or in the hint: no guesses a person would not understand. */
export function score(entry: Entry, query: string): number {
  const label = fold(entry.label);
  const hint = fold(entry.hint ?? "");
  let sum = 0;
  const asked = words(query);
  for (const word of asked) {
    const points = fit(word, label, hint);
    if (!points) return 0;
    sum += points;
  }
  return asked.length ? sum / asked.length : 0;
}

export interface Group<E extends Entry> {
  name: string;
  entries: E[];
  /** How many to show while nothing is typed; the rest is found by typing. */
  first?: number;
}

/** Enough to choose from; more means the query is too short. */
export const MOST = 8;

/** The groups as they are shown: while nothing is typed in their own order, else the best match first. */
export function find<E extends Entry>(groups: Group<E>[], query: string): { groups: Group<E>[]; more: boolean } {
  if (!words(query).length) {
    const shown = groups.map((g) => ({ ...g, entries: g.entries.slice(0, g.first ?? g.entries.length) }));
    return { groups: shown.filter((g) => g.entries.length), more: false };
  }
  const found = groups.map((g) => {
    const hits = g.entries.map((entry) => ({ entry, points: score(entry, query) })).filter((h) => h.points > 0);
    hits.sort((a, b) => b.points - a.points); // stable: equal ones keep their order (tasks: newest first)
    return { ...g, entries: hits.slice(0, MOST).map((h) => h.entry), best: hits[0]?.points ?? 0, more: hits.length > MOST };
  });
  found.sort((a, b) => b.best - a.best);
  return { groups: found.filter((g) => g.entries.length), more: found.some((g) => g.more) };
}
