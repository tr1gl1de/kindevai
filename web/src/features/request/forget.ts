// KIN-369: apart from drafts.ts, because signing out is in the first load and the form is not.

export interface Draft {
  title: string;
  text: string;
  projectId?: string;
  repository?: string;
  files: File[];
}

export const draftsDatabase = "kindevai-drafts";
/** The drafts of this page: the first place to look, and the only one without IndexedDB. */
export const kept = new Map<string, unknown>();

let sessions = 0;
/** Grows with every sign-out: a form opened before it saves nothing more. */
export const session = () => sessions;

/** Signing out leaves nothing of what was written on the device. */
export function forgetDrafts() {
  sessions++;
  kept.clear();
  globalThis.indexedDB?.deleteDatabase(draftsDatabase);
}
