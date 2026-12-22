// KIN-369: apart from drafts.ts, because signing out is in the first load and the form is not.

export interface Draft {
  title: string;
  text: string;
  projectId?: string;
  repository?: string;
  /** KIN-580: what `requestKey` was made for, in a chat. */
  sent?: string;
  /** The key of this submission (KIN-397): kept until the thing exists, so a retry after a reload is the same one. */
  requestKey?: string;
  files: File[];
}

export const draftsDatabase = "kindevai-drafts";
/** The drafts of this page: the first place to look, and the only one without IndexedDB. */
export const kept = new Map<string, unknown>();

/** As long as the server keeps a chat file that was never sent. */
export const DRAFT_TTL_MS = 24 * 60 * 60 * 1000;

let sessions = 0;
/** Grows whenever the drafts are forgotten: a form opened before that saves nothing more. */
export const session = () => sessions;

// Whose drafts there are and when the last one was saved. Apart from them, so that the first load need not open the database.
const MARK = "kindevai.drafts";
/** Storage can be closed to a page (a private window): then there is nothing kept to look after either. */
const storage = <T>(f: (s: Storage) => T): T | undefined => {
  try {
    return f(localStorage);
  } catch {
    return undefined;
  }
};
/**
 * KIN-580: localStorage drafts by place: the chats' words (textDrafts.ts), and what of the form could not wait for the
 * database as the page was left (an IndexedDB write begun on the way out is not finished).
 */
export const TAIL = "kindevai.drafts/";

export const markDrafts = (owner: string) => storage((s) => s.setItem(MARK, `${owner} ${Date.now()}`));

// KIN-580: signed out in another tab: what this one still holds is not written back.
globalThis.addEventListener?.("storage", (e) => {
  if (e.key !== MARK || e.newValue !== null) return;
  sessions++;
  kept.clear();
});

/** Signing out leaves nothing of what was written on the device. */
export function forgetDrafts() {
  sessions++;
  kept.clear();
  storage((x) => {
    x.removeItem(MARK);
    for (const k of Object.keys(x)) if (k.startsWith(TAIL)) x.removeItem(k);
  });
  globalThis.indexedDB?.deleteDatabase(draftsDatabase);
}

/**
 * When the app starts and once it is known who is there: drafts nobody came back to within a day go, whether or not a form is
 * opened again, and so does what another person left whose session ended by itself. One's own drafts wait.
 */
export function tidyDrafts(me?: string) {
  const [owner, at] = (storage((s) => s.getItem(MARK)) ?? "").split(" ");
  if (owner && (Date.now() - Number(at) >= DRAFT_TTL_MS || (me && owner !== me))) return forgetDrafts();
  const before = Date.now() - DRAFT_TTL_MS;
  storage((s) => {
    for (const k of Object.keys(s)) {
      if (k.startsWith(TAIL) && !(Number((JSON.parse(s.getItem(k)!) as { at?: unknown }).at) > before)) s.removeItem(k);
    }
  });
  if (owner) expire(before);
}

/** The same for the database, if it is there: one old draft does not wait for its form to be opened. */
function expire(before: number) {
  const request = globalThis.indexedDB?.open(draftsDatabase, 1);
  if (!request) return;
  request.onupgradeneeded = () => request.result.createObjectStore("drafts");
  request.onsuccess = () => {
    const db = request.result;
    const tx = db.transaction("drafts", "readwrite");
    const cursor = tx.objectStore("drafts").openCursor();
    cursor.onsuccess = () => {
      const c = cursor.result;
      if (!c) return;
      if ((c.value as { at: number }).at <= before) c.delete();
      c.continue();
    };
    tx.oncomplete = tx.onabort = () => db.close();
  };
}
