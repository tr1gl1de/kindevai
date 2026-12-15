import { useEffect, useRef } from "react";

/** Typing goes on here: Alt+digit types characters on a Mac and in some layouts, Shift writes capitals. */
function typing(target: EventTarget | null): boolean {
  return target instanceof Element && target.closest("input, textarea, select, [contenteditable]:not([contenteditable='false']), .xterm") !== null;
}

export type ShellKey = "Alt+1" | "Alt+2" | "Alt+0" | "search";

/**
 * The workbench's keys (RFC KIN-A-35 §33): Alt with a digit (free in Chrome, unlike Ctrl+1…9), and a double Shift for
 * search as in Rider; Ctrl+K is the header's own (app/Search.tsx). By `code`, so they work in the Russian layout and
 * with Option on a Mac. No key approves anything. Keys typed into a field or the terminal are left alone.
 */
export function useShellKeys(keys: Partial<Record<ShellKey, () => void>>) {
  const latest = useRef(keys);
  useEffect(() => {
    latest.current = keys;
  });
  useEffect(() => {
    let shiftAt = -1000;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Shift") shiftAt = -1000;
      if (!e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || e.defaultPrevented || typing(e.target)) return;
      const run = latest.current[`Alt+${e.code.replace("Digit", "")}` as ShellKey];
      if (!run || document.querySelector("dialog[open]")) return;
      e.preventDefault();
      run();
    };
    const onUp = (e: KeyboardEvent) => {
      if (e.key !== "Shift") return;
      // Alt+Shift switches the layout on Windows; Shift in a field writes capitals.
      if (e.altKey || e.ctrlKey || e.metaKey || e.repeat || typing(e.target)) {
        shiftAt = -1000;
        return;
      }
      if (e.timeStamp - shiftAt < 350 && !document.querySelector("dialog[open], .xterm:focus-within")) {
        shiftAt = -1000;
        latest.current.search?.();
        return;
      }
      shiftAt = e.timeStamp;
    };
    const onPointer = () => (shiftAt = -1000); // Shift+click to select is no search
    addEventListener("keydown", onKey);
    addEventListener("keyup", onUp);
    addEventListener("pointerdown", onPointer);
    return () => {
      removeEventListener("keydown", onKey);
      removeEventListener("keyup", onUp);
      removeEventListener("pointerdown", onPointer);
    };
  }, []);
}
