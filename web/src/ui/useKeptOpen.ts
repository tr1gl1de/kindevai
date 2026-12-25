import { useState } from "react";

const PREFIX = "kindevai.section.";

/** The stored choice; anything else (nothing, a broken value, blocked storage) is no choice. */
function read(name: string | undefined): boolean | undefined {
  if (!name) return undefined;
  try {
    const v = window.localStorage.getItem(PREFIX + name);
    return v === "open" ? true : v === "closed" ? false : undefined;
  } catch {
    return undefined;
  }
}

/**
 * Whether a folding block is open (KIN-643). The person's choice, remembered in this browser like the other choices of
 * the interface (`kindevai.*` in localStorage), wins; it is read before the first paint, so nothing blinks. Without a
 * choice the block follows `initially`, and once that has opened it, it stays open: a problem that goes away must not
 * shut a block under the reader. A `problem` opens it over a remembered "shut" (KIN-668), which stays remembered for
 * when all is well; a tap still shuts it, for this view.
 */
export function useKeptOpen(name: string | undefined, initially: boolean, problem = false): [open: boolean, toggle: () => void] {
  const [chosen, setChosen] = useState(() => read(name));
  const [opened, setOpened] = useState(initially);
  if (initially && !opened) setOpened(true);
  // Over the remembered choice: a problem that arrived, or what was tapped since.
  const [here, setHere] = useState<boolean | undefined>(problem || undefined);
  const [had, setHad] = useState(problem);
  if (problem !== had) {
    setHad(problem);
    if (problem) setHere(true);
  }
  const open = here ?? chosen ?? (opened || initially);
  return [
    open,
    () => {
      setChosen(!open);
      setHere((h) => (h === undefined ? undefined : !open));
      if (!name) return;
      try {
        window.localStorage.setItem(PREFIX + name, open ? "closed" : "open");
      } catch {
        // not remembered
      }
    },
  ];
}
