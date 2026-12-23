// How far back the histories of a task's talk are read (KIN-435). Kept with the queries, not in a screen: several screens
// read one history, and the next poll of any of them must not cut off what the reader asked for.
import type { QueryClient } from "@tanstack/react-query";

/** What the server gives unasked (app.MaxTaskChatList, app.MaxDiscussionList). */
export const FIRST_MESSAGES = 200;
const KEY = "talk-reach";

/** "" or "?limit=…" for the read of a history. */
export function reachOf(qc: QueryClient, taskId: string): string {
  const n = qc.getQueryData<number>([KEY, taskId]);
  return n ? `?limit=${n}` : "";
}

export function reachFurther(qc: QueryClient, taskId: string) {
  qc.setQueryDefaults([KEY], { gcTime: Number.POSITIVE_INFINITY });
  qc.setQueryData<number>([KEY, taskId], (n) => (n ?? FIRST_MESSAGES) + FIRST_MESSAGES);
}
