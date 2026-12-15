import { useEffect } from "react";
import { useLocation } from "react-router";

// KIN-396: the hybrid shell (KIN-372) is the shell. `?shell=classic` keeps the old frame in this browser while it is still
// there (to compare, or if something is missing), `?shell=ide` comes back.
const KEY = "kindevai.shell";

function classic(): boolean {
  try {
    return localStorage.getItem(KEY) === "classic";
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
      if (asked === "classic") localStorage.setItem(KEY, "classic");
      else localStorage.removeItem(KEY);
    } catch {
      // storage blocked: the choice lasts while the address carries it
    }
  }, [asked]);
  return asked === "ide" || (asked !== "classic" && !classic());
}
