import { useEffect } from "react";
import { useLocation } from "react-router";

// KIN-391: the hybrid shell (KIN-372). KIN-401: an opt-in preview in every build, the classic shell by default. `?shell=ide`
// (or "Try the new view" in the user menu) turns it on in this browser, `?shell=classic` ("Back to the old view") off.
const KEY = "kindevai.shell";

function stored(): boolean {
  try {
    return localStorage.getItem(KEY) === "ide";
  } catch {
    return false; // storage blocked: the classic shell
  }
}

/** Whether this browser chose the workbench. */
export function useWorkbenchFlag(): boolean {
  const { search } = useLocation();
  const asked = new URLSearchParams(search).get("shell");
  useEffect(() => {
    if (asked !== "ide" && asked !== "classic") return;
    try {
      if (asked === "ide") localStorage.setItem(KEY, "ide");
      else localStorage.removeItem(KEY);
    } catch {
      // storage blocked: the choice lasts while the address carries it
    }
  }, [asked]);
  return asked === "ide" || (asked !== "classic" && stored());
}

/** The address of this page in the other shell: its query (filters, a new task's form) and hash (a tab) stay. */
export function otherShell(at: { pathname: string; search: string; hash: string }, ide: boolean) {
  const q = new URLSearchParams(at.search);
  q.set("shell", ide ? "classic" : "ide");
  return { pathname: at.pathname, search: `?${q.toString()}`, hash: at.hash };
}
