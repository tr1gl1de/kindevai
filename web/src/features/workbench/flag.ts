import { useEffect } from "react";
import { useLocation } from "react-router";

// KIN-396: the hybrid shell (KIN-372) is the shell. `?shell=classic` keeps the old frame while it is still there (to
// compare, or if something is missing), `?shell=ide` comes back. KIN-564: two sources, read in this order:
//  1. sessionStorage: what a link's `?shell=` asked, for this browser tab only (a pasted link never switches a person for good);
//  2. localStorage: the deliberate choice of the menu's "old view" / "new view" control (it passes `shellChoice` in the
//     navigation state), kept until the person picks again. A value written by an earlier version counts as such.
const KEY = "kindevai.shell";

/** The navigation state the menu's shell control sets: only that makes the choice last beyond this tab. */
export const shellChoice = { shellChoice: true } as const;

function read(store: () => Storage): string | null {
  try {
    return store().getItem(KEY);
  } catch {
    return null; // storage blocked: the hybrid
  }
}

function write(asked: "classic" | "ide", persist: boolean) {
  try {
    sessionStorage.setItem(KEY, asked);
    if (persist) {
      if (asked === "classic") localStorage.setItem(KEY, "classic");
      else localStorage.removeItem(KEY);
    }
  } catch {
    // storage blocked: the choice lasts while the address carries it
  }
}

/** Whether to show the hybrid shell: always, unless the link (this tab) or the menu (this browser) chose the classic frame. */
export function useWorkbenchFlag(): boolean {
  const { search, state } = useLocation();
  const asked = new URLSearchParams(search).get("shell");
  const persist = (state as { shellChoice?: boolean } | null)?.shellChoice === true;
  useEffect(() => {
    if (asked === "ide" || asked === "classic") write(asked, persist);
  }, [asked, persist]);
  if (asked === "ide") return true;
  if (asked === "classic") return false;
  const mine = read(() => sessionStorage) ?? read(() => localStorage);
  return mine !== "classic";
}

/** The address of this page in the other shell: its query (filters, a new task's form) and hash (a tab) stay. */
export function otherShell(at: { pathname: string; search: string; hash: string }, ide: boolean) {
  const q = new URLSearchParams(at.search);
  q.set("shell", ide ? "classic" : "ide");
  return { pathname: at.pathname, search: `?${q.toString()}`, hash: at.hash };
}
