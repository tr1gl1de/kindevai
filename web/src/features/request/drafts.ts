import { DRAFT_TTL_MS, draftsDatabase, kept, markDrafts, session, TAIL, type Draft } from "./forget";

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
    const late = setTimeout(() => reject(new Error("IndexedDB does not answer")), OPEN_WITHIN_MS);
    const request = indexedDB.open(draftsDatabase, 1);
    request.onupgradeneeded = () => request.result.createObjectStore(STORE);
    request.onerror = () => reject(request.error ?? new Error("IndexedDB"));
    request.onsuccess = () => {
      clearTimeout(late);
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

/** A key or a token pasted among the words: such a draft stays in memory and is never written (KIN-580). */
const SECRET =
  /-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_\w{20,}|sk-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[\w-]{30,}|\d{6,}:[A-Za-z0-9_-]{30,}|eyJ[\w-]{10,}\.[\w-]{10,}\.[\w-]{10,}|perm[-:][\w=.-]{20,})/;
export const looksSecret = (text: string) => SECRET.test(text);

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
  if (since !== session()) return false; // signed out meanwhile
  markDrafts(key.split("/")[0]!); // "<person>/<place>"
  const part: Part = { at: Date.now(), value };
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
  const written = await run<unknown>("readwrite", (s) => (since === session() ? s.put(part, key) : s.count()) as IDBRequest<unknown>).then(
    () => true,
    () => false,
  );
  if (written && (tail(key)?.at ?? Infinity) <= part.at) dropTail(key);
  return since === session() && written;
}

// Two tabs (KIN-580): each says what it saved, so that none writes over another's words without the person knowing.
type Said = Partial<Omit<Draft, "files">> | undefined;
type Watcher = { from: object; hear: (value: Said) => void };
const watchers = new Map<string, Set<Watcher>>();
/** Another tab's different words for a place nobody shows here now, with the session they came in. */
export const elsewhere = new Map<string, { text: string; since: number }>();
const channel = typeof BroadcastChannel === "function" ? new BroadcastChannel("kindevai.drafts") : undefined;
const hearAll = (key: string, value: Said, from?: object) => {
  for (const w of watchers.get(key) ?? []) if (w.from !== from) w.hear(value);
};
channel?.addEventListener("message", (e: MessageEvent<{ key?: unknown; value?: Said }>) => {
  const { key, value } = e.data ?? {};
  if (typeof key !== "string") return;
  if (watchers.get(key)?.size) return hearAll(key, value);
  const text = value?.text;
  const mine = (kept.get(key) as { value?: Partial<Draft> } | undefined)?.value?.text;
  if (mine === undefined) return; // read from the device when it is opened
  if (text && text !== mine) elsewhere.set(key, { text, since: session() });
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
  if (since !== session()) return;
  const all = `${value.title}\n${value.text}`;
  if (looksSecret(all) || all.length > MAX_CHARS) return void dropTail(key);
  markDrafts(key.split("/")[0]!);
  local((s) => s.setItem(TAIL + key, JSON.stringify({ at: Date.now(), value })));
}

async function get<T>(key: string): Promise<T | undefined> {
  let part = (kept.get(key) ?? (await run("readonly", (s) => s.get(key)).catch(() => undefined))) as Part | undefined;
  const atLeaving = tail(key);
  if (atLeaving && (!part || atLeaving.at >= part.at)) part = atLeaving;
  if (!part) return undefined;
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
    if (since === session() && !looksSecret(`${text.title}\n${text.text}`)) tell(key, text, from);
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
  tell(key, undefined, from);
  return inTurn(async () => {
    for (const k of [key, `${key}/files`]) {
      kept.delete(k);
      await run("readwrite", (s) => s.delete(k)).catch(() => undefined);
    }
  });
};
