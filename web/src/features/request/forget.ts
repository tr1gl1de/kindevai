// KIN-369: apart from drafts.ts, because signing out is in the first load and the form is not.

export interface Draft {
  title: string;
  text: string;
  projectId?: string;
  repository?: string;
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
let signedOutElsewhere = false;
/** Grows whenever the drafts are forgotten: a form opened before that saves nothing more. */
export const session = () => sessions;
/** Whether what was opened in session `since` may still write: not after a sign-out, in this tab or another. */
export const live = (since: number) => !signedOutElsewhere && since === sessions;

// Whether there is anything to tidy in the database, so that the first load need not open it for nothing.
const MARK = "kindevai.drafts";
/**
 * KIN-580: there is while the browser is signed out: other tabs hear of the sign-out and of the next sign-in by it. Not the
 * note of the sign-in gate (identity/signedOutGate.tsx), which the session probe writes and removes.
 */
export const SIGNED_OUT = "kindevai.drafts-closed";
/** Storage can be closed to a page (a private window): then there is nothing kept to look after either. */
const storage = <T>(f: (s: Storage) => T): T | undefined => {
  try {
    return f(localStorage);
  } catch {
    return undefined;
  }
};
/**
 * KIN-580: localStorage drafts: the chats' words (textDrafts.ts), and what of the form could not wait for the database as the
 * page was left (an IndexedDB write begun on the way out is not finished). The key goes on with the place, person first.
 */
export const TAIL = "kindevai.drafts/";

export const markDrafts = () => storage((s) => s.setItem(MARK, "1"));

// KIN-580: which tab this is, the same after a reload. The name is taken out of sessionStorage while the page lives and put
// back as it goes: a duplicated tab copies sessionStorage and must not be taken for this one.
const TAB = "kindevai.tab";
const tabStore = <T>(f: (s: Storage) => T): T | undefined => {
  try {
    return f(sessionStorage);
  } catch {
    return undefined;
  }
};
export const tab = tabStore((s) => s.getItem(TAB)) || Math.random().toString(36).slice(2, 10);
tabStore((s) => s.removeItem(TAB));
globalThis.addEventListener?.("pagehide", () => tabStore((s) => s.setItem(TAB, tab)));
globalThis.addEventListener?.("pageshow", () => tabStore((s) => s.removeItem(TAB)));

// KIN-580: signed out in another tab, or another person signed in there: what this one holds is not written any more.
const OWNER = "kindevai.owner";
let myself = "";
globalThis.addEventListener?.("storage", (e) => {
  if (e.key === SIGNED_OUT) signedOutElsewhere = e.newValue !== null;
  else if (e.key === OWNER && myself && e.newValue) signedOutElsewhere = e.newValue !== myself;
  else return;
  if (!signedOutElsewhere) return;
  sessions++;
  kept.clear();
});

// A page back from the back-forward cache heard nothing while it was away.
globalThis.addEventListener?.("pageshow", (e) => {
  if (!(e as PageTransitionEvent).persisted) return;
  const owner = storage((s) => s.getItem(OWNER));
  if (!storage((s) => s.getItem(SIGNED_OUT)) && !(myself && owner && owner !== myself)) return;
  signedOutElsewhere = true;
  sessions++;
  kept.clear();
});

/**
 * KIN-581: signing out was asked for and the answer was lost. The device remembers it over a reload: if the session turns out
 * to be over, it was that sign-out and nothing stays; if it lives, the note goes (a session that ends by itself later loses
 * no words).
 */
const ASKED = "kindevai.sign-out-asked";
let asked = false;
export function askedToSignOut() {
  asked = true;
  storage((s) => s.setItem(ASKED, "1"));
}
/** A look at the session was answered. */
export function signOutAnswered(signedOut: boolean) {
  if (!asked && !storage((s) => s.getItem(ASKED))) return;
  if (signedOut) return forgetDrafts();
  forgetAsked();
}
function forgetAsked() {
  asked = false;
  storage((s) => s.removeItem(ASKED));
}

/** Signing out leaves nothing of what was written on the device. */
export function forgetDrafts() {
  forgetAsked();
  sessions++;
  kept.clear();
  storage((x) => {
    x.setItem(SIGNED_OUT, String(Date.now() + Math.random()));
    x.removeItem(MARK);
    for (const k of Object.keys(x)) if (k.startsWith(TAIL)) x.removeItem(k);
  });
  globalThis.indexedDB?.deleteDatabase(draftsDatabase);
}

/**
 * When the app starts and once it is known who is there: drafts nobody came back to within a day go, whether or not a form is
 * opened again, and so does everything another person left whose session ended by itself. One's own drafts wait.
 */
export function tidyDrafts(me?: string) {
  const before = Date.now() - DRAFT_TTL_MS;
  const gone = (key: string, at: unknown) => !(Number(at) > before) || (!!me && key.split("/")[0] !== me);
  for (const [key, part] of kept) if (gone(key, (part as { at?: unknown }).at)) kept.delete(key);
  storage((s) => {
    if (me) {
      myself = me;
      signedOutElsewhere = false;
      s.removeItem(SIGNED_OUT);
      s.setItem(OWNER, me);
    }
    for (const k of Object.keys(s)) {
      if (!k.startsWith(TAIL)) continue;
      let at: unknown;
      try {
        at = (JSON.parse(s.getItem(k)!) as { at?: unknown }).at;
      } catch {
        // not a draft any more
      }
      if (gone(k.slice(TAIL.length), at)) s.removeItem(k);
    }
  });
  if (storage((s) => s.getItem(MARK))) expire(gone);
}

/** The same for the database, if it is there: an old draft does not wait for its form to be opened. */
function expire(gone: (key: string, at: unknown) => boolean) {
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
      if (gone(String(c.key), (c.value as { at: number }).at)) c.delete();
      c.continue();
    };
    tx.oncomplete = tx.onabort = () => db.close();
  };
}
