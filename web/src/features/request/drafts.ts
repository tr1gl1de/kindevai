import { DRAFT_TTL_MS, draftsDatabase, kept, live, markDrafts, session, TAIL, type Draft } from "./forget";
import { looksSecret } from "./secret";

// KIN-369: what a person has written and attached for a new task or card, kept on this device until it is created, so that a
// closed form, a failed request or a reload loses nothing. IndexedDB, because files do not fit anywhere else; where it is not
// available (a private window) the draft lives as long as the page. One draft per person and place; the text and the files
// are apart, so that typing does not copy the files again.

/** A browser that does not answer must not hold the form back. */
const OPEN_WITHIN_MS = 1500;

const STORE = "drafts";
type Part = { at: number; value: unknown };

function database(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    let given = false;
    const late = setTimeout(() => {
      given = true;
      reject(new Error("IndexedDB does not answer"));
    }, OPEN_WITHIN_MS);
    const request = indexedDB.open(draftsDatabase, 1);
    request.onupgradeneeded = () => request.result.createObjectStore(STORE);
    request.onerror = () => reject(request.error ?? new Error("IndexedDB"));
    request.onsuccess = () => {
      clearTimeout(late);
      if (given) return void request.result.close(); // too late: an open one would hold up forgetting at sign-out
      resolve(request.result);
    };
  });
}

async function run<T>(mode: IDBTransactionMode, ask: (store: IDBObjectStore) => IDBRequest<T>): Promise<T> {
  const db = await database();
  try {
    return await new Promise<T>((resolve, reject) => {
      const tx = db.transaction(STORE, mode);
      const request = ask(tx.objectStore(STORE));
      tx.oncomplete = () => resolve(request.result);
      tx.onabort = tx.onerror = () => reject(tx.error ?? new Error("IndexedDB"));
    });
  } finally {
    db.close(); // an open one would hold up forgetting it at sign-out
  }
}

/** One after another: a later save never loses to an earlier one. */
let last: Promise<unknown> = Promise.resolve();
const inTurn = <T>(f: () => Promise<T>): Promise<T> => {
  const next = last.then(f, f);
  last = next.catch(() => undefined);
  return next;
};

/** So many drafts at most, and none longer than this: what is on the device stays small. */
const MAX_DRAFTS = 50;
const MAX_CHARS = 100_000;

/** A clock set back must not make newer words look older: a time never before the last one seen. */
let lastAt = 0;
const stamp = () => (lastAt = Math.max(Date.now(), lastAt + 1));

/** The oldest and the expired go when a new one comes. */
async function prune(adding: string) {
  const keys = await run("readonly", (s) => s.getAllKeys());
  if (keys.includes(adding) || keys.length < MAX_DRAFTS) return;
  const aged: { key: IDBValidKey; at: number }[] = [];
  for (const key of keys) aged.push({ key, at: ((await run("readonly", (s) => s.get(key))) as Part | undefined)?.at ?? 0 });
  aged.sort((a, b) => a.at - b.at);
  for (const { key } of aged.slice(0, keys.length - MAX_DRAFTS + 1)) {
    await run("readwrite", (s) => s.delete(key));
    kept.delete(String(key));
  }
}

async function put(key: string, value: unknown, since: number): Promise<boolean> {
  if (!live(since)) return false; // signed out meanwhile
  markDrafts();
  const part: Part = { at: stamp(), value };
  kept.set(key, part); // also what a browser without IndexedDB, or without room, falls back to
  const words = value as Partial<Draft>;
  const all = `${words.title ?? ""}\n${words.text ?? ""}`;
  if (looksSecret(all) || all.length > MAX_CHARS) {
    dropTail(key);
    await run("readwrite", (s) => s.delete(key)).catch(() => undefined); // nor an earlier part of it
    return false;
  }
  await prune(key).catch(() => undefined);
  // Asked again once the database is open: a sign-out while this waited must not find the words written back.
  const written = await run<unknown>("readwrite", (s) => (live(since) ? s.put(part, key) : s.count()) as IDBRequest<unknown>).then(
    () => true,
    () => false,
  );
  if (written && (tail(key)?.at ?? Infinity) <= part.at) dropTail(key);
  return live(since) && written;
}

// Two tabs (KIN-580): each says what it saved, so that none writes over another's words without the person knowing.
type Said = Partial<Omit<Draft, "files">> | undefined;
type Watcher = { from: object; hear: (value: Said) => void };
const watchers = new Map<string, Set<Watcher>>();
const channel = typeof BroadcastChannel === "function" ? new BroadcastChannel("kindevai.drafts") : undefined;
const hearAll = (key: string, value: Said, from?: object) => {
  for (const w of watchers.get(key) ?? []) if (w.from !== from) w.hear(value);
};
channel?.addEventListener("message", (e: MessageEvent<{ key?: unknown; value?: Said }>) => {
  const { key, value } = e.data ?? {};
  if (typeof key !== "string") return;
  // What this page holds of it is stale now, the files too: a task made in the other tab must not come back from here.
  kept.delete(key);
  kept.delete(`${key}/files`);
  hearAll(key, value);
});
const tell = (key: string, value: Said, from?: object) => {
  channel?.postMessage({ key, value });
  hearAll(key, value, from);
};
/** `hear` gets what another field of this place saved; nothing: it was sent or discarded there. */
export function watchDraft(key: string, from: object, hear: (value: Said) => void) {
  const all = watchers.get(key) ?? watchers.set(key, new Set()).get(key)!;
  const watcher = { from, hear };
  all.add(watcher);
  return () => {
    all.delete(watcher);
    if (all.size === 0) watchers.delete(key);
  };
}

const local = <T>(f: (s: Storage) => T): T | undefined => {
  try {
    return f(localStorage);
  } catch {
    return undefined; // closed or full: the database and the page have what they have
  }
};
const tail = (key: string) => local((s) => JSON.parse(s.getItem(TAIL + key) ?? "null") as Part | null) ?? undefined;
const dropTail = (key: string) => local((s) => s.removeItem(TAIL + key));

/** Writes the words at once, as the page is left (see TAIL). The database takes them when it is next written. */
export function saveNow(key: string, value: Omit<Draft, "files">, since: number) {
  if (!live(since)) return;
  const all = `${value.title}\n${value.text}`;
  if (looksSecret(all) || all.length > MAX_CHARS) return void dropTail(key);
  markDrafts();
  local((s) => s.setItem(TAIL + key, JSON.stringify({ at: stamp(), value })));
}

async function get<T>(key: string): Promise<T | undefined> {
  let part = (kept.get(key) ?? (await run("readonly", (s) => s.get(key)).catch(() => undefined))) as Part | undefined;
  const atLeaving = tail(key);
  if (atLeaving && (!part || atLeaving.at >= part.at)) {
    part = atLeaving;
    // The database takes it now, and the plain copy goes.
    if (Date.now() - part.at < DRAFT_TTL_MS) await put(key, part.value, session());
  }
  if (!part) return undefined;
  lastAt = Math.max(lastAt, part.at);
  if (Date.now() - part.at < DRAFT_TTL_MS) return part.value as T;
  kept.delete(key);
  dropTail(key);
  await run("readwrite", (s) => s.delete(key)).catch(() => undefined);
  return undefined;
}

/** `since` is the session() the form was opened in. */
/** Resolves to whether the device has it: not where it keeps nothing, and never a secret. */
export const saveText = (key: string, text: Omit<Draft, "files">, since: number, from?: object) =>
  inTurn(async () => {
    const written = await put(key, text, since);
    if (live(since) && !looksSecret(`${text.title}\n${text.text}`)) tell(key, text, from);
    return written;
  });
export const saveFiles = (key: string, files: File[], since: number) => inTurn(() => put(`${key}/files`, files, since));

export const loadDraft = (key: string) =>
  inTurn(async (): Promise<Draft | undefined> => {
    const text = await get<Omit<Draft, "files">>(key);
    const files = (await get<File[]>(`${key}/files`)) ?? [];
    return text?.title.trim() || text?.text.trim() || files.length > 0 ? { title: "", text: "", ...text, files } : undefined;
  });

export const dropDraft = (key: string, from?: object) => {
  dropTail(key); // at once: a reload right after a send must not bring the words back
  // In turn with the saves: told at once, an earlier save would be told after it and bring the words back in another tab.
  return inTurn(async () => {
    for (const k of [key, `${key}/files`]) {
      kept.delete(k);
      await run("readwrite", (s) => s.delete(k)).catch(() => undefined);
    }
    tell(key, undefined, from); // after the deletes: a tab that saves its own words again must not lose them to these
  });
};
