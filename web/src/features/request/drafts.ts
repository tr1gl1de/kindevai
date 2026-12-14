import { draftsDatabase, kept, session, type Draft } from "./forget";

// KIN-369: what a person has written and attached for a new task or card, kept on this device until it is created, so that a
// closed form, a failed request or a reload loses nothing. IndexedDB, because files do not fit anywhere else; where it is not
// available (a private window) the draft lives as long as the page. One draft per person and place; the text and the files
// are apart, so that typing does not copy the files again.

/** As long as the server keeps a chat file that was never sent. */
export const DRAFT_TTL_MS = 24 * 60 * 60 * 1000;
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

async function put(key: string, value: unknown, since: number) {
  if (since !== session()) return; // signed out meanwhile
  const part: Part = { at: Date.now(), value };
  kept.set(key, part); // also what a browser without IndexedDB, or without room, falls back to
  await run("readwrite", (s) => s.put(part, key)).catch(() => undefined);
}

async function get<T>(key: string): Promise<T | undefined> {
  const part = (kept.get(key) ?? (await run("readonly", (s) => s.get(key)).catch(() => undefined))) as Part | undefined;
  if (!part) return undefined;
  if (Date.now() - part.at < DRAFT_TTL_MS) return part.value as T;
  kept.delete(key);
  await run("readwrite", (s) => s.delete(key)).catch(() => undefined);
  return undefined;
}

/** `since` is the session() the form was opened in. */
export const saveText = (key: string, text: Omit<Draft, "files">, since: number) => inTurn(() => put(key, text, since));
export const saveFiles = (key: string, files: File[], since: number) => inTurn(() => put(`${key}/files`, files, since));

export const loadDraft = (key: string) =>
  inTurn(async (): Promise<Draft | undefined> => {
    const text = await get<Omit<Draft, "files">>(key);
    const files = (await get<File[]>(`${key}/files`)) ?? [];
    return text || files.length > 0 ? { title: "", text: "", ...text, files } : undefined;
  });

export const dropDraft = (key: string) =>
  inTurn(async () => {
    for (const k of [key, `${key}/files`]) {
      kept.delete(k);
      await run("readwrite", (s) => s.delete(k)).catch(() => undefined);
    }
  });
