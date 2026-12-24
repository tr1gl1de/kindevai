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
 * shut a block under the reader.
 */
export function useKeptOpen(name: string | undefined, initially: boolean): [open: boolean, toggle: () => void] {
  const [chosen, setChosen] = useState(() => ({ name, open: read(name) }));
  const [opened, setOpened] = useState(initially);
  if (chosen.name !== name) setChosen({ name, open: read(name) });
  if (initially && !opened) setOpened(true);
  const open = chosen.open ?? (opened || initially);
  return [
    open,
    () => {
      setChosen({ name, open: !open });
      if (!name) return;
      try {
        window.localStorage.setItem(PREFIX + name, open ? "closed" : "open");
      } catch {
        // not remembered
      }
    },
  ];
}
