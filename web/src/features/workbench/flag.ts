import { useEffect } from "react";
import { useLocation } from "react-router";
import { useMockControls } from "../demo/api";

// KIN-391: the hybrid shell (KIN-372) stays behind a development flag until it has passed the browser walk (KIN-396).
// `?shell=ide` turns it on in this browser, `?shell=classic` off. A production build ignores it unless it serves the demo.
const KEY = "kindevai.shell";

function stored(): boolean {
  try {
    return localStorage.getItem(KEY) === "ide";
  } catch {
    return false; // storage blocked: the classic shell
  }
}

/** Whether to show the workbench: chosen in this browser, in a development build or the demo. */
export function useWorkbenchFlag(): boolean {
  const allowed = useMockControls();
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
  return allowed && (asked === "ide" || (asked !== "classic" && stored()));
}
