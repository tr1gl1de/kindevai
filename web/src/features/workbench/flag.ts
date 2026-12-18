import { useEffect } from "react";
import { useLocation } from "react-router";

// KIN-396: the hybrid shell (KIN-372) is the shell. `?shell=classic` keeps the old frame in this browser while it is still
// there (to compare, or if something is missing), `?shell=ide` comes back. KIN-564: the choice lives in sessionStorage,
// not localStorage: a pasted `?shell=classic` link (or the user menu's "old view") lasts this browser tab only, it never
// switches a person's shell for good. A choice an earlier version kept in localStorage is dropped, not honoured.
const KEY = "kindevai.shell";

function classic(): boolean {
  try {
    localStorage.removeItem(KEY); // KIN-564: the old sticky choice
    return sessionStorage.getItem(KEY) === "classic";
  } catch {
    return false; // storage blocked: the hybrid
  }
}

/** Whether to show the hybrid shell: always, unless this browser chose the classic frame. */
export function useWorkbenchFlag(): boolean {
  const { search } = useLocation();
  const asked = new URLSearchParams(search).get("shell");
  useEffect(() => {
    if (asked !== "ide" && asked !== "classic") return;
    try {
      if (asked === "classic") sessionStorage.setItem(KEY, "classic");
      else sessionStorage.removeItem(KEY);
    } catch {
      // storage blocked: the choice lasts while the address carries it
    }
  }, [asked]);
  return asked === "ide" || (asked !== "classic" && !classic());
}

/** The address of this page in the other shell: its query (filters, a new task's form) and hash (a tab) stay. */
export function otherShell(at: { pathname: string; search: string; hash: string }, ide: boolean) {
  const q = new URLSearchParams(at.search);
  q.set("shell", ide ? "classic" : "ide");
  return { pathname: at.pathname, search: `?${q.toString()}`, hash: at.hash };
}
