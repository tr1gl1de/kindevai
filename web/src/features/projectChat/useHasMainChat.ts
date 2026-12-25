import { useEffect } from "react";
import { useProjects } from "../projects/queries";
import { useKept } from "../workbench/useKept";
import { canChat } from "./panel";

/**
 * KIN-658: whether the person manages a project, so has the chat over all of them. Until the projects are read, what was
 * so last time holds, so nothing built on it comes or goes under the reader.
 * `read`: false for the frame's tab bar, which only reads what the pages ask anyway: a second reader that asks would
 * make every page ask again when it mounts.
 */
export function useHasMainChat(userId: string, owner: boolean, read = true): boolean {
  const listed = useProjects(read).data;
  const [had, setHad] = useKept("mainChat", userId, owner, (v): v is boolean => typeof v === "boolean");
  const has = listed ? listed.some(canChat) : had;
  useEffect(() => {
    if (listed) setHad(has); // kept even when unchanged: a later visit need not wait to know (Workbench)
  }, [listed, has, setHad]);
  return has;
}

/** Nothing is remembered yet: a first visit in this browser. */
export function mainChatUnknown(userId: string): boolean {
  try {
    return window.localStorage.getItem(`kindevai.workbench.mainChat.${userId}`) === null;
  } catch {
    return false;
  }
}
