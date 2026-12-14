// KIN-373: what the person does in the prototype. Nothing leaves the page; only panel sizes and the density are remembered.
import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import type { Said } from "./samples";
import { REVIEW, STUCK, WORKING } from "./model";

export type Variant = "a" | "b";
export type Density = "comfortable" | "compact";
type Decision = "yes" | "back";

/** Remembers a value in the browser; without storage it lasts until the page is left. */
export function useKept<T>(name: string, first: T): [T, (v: T) => void] {
  const key = `kindevai.concept.${name}`;
  const [value, setValue] = useState<T>(() => {
    try {
      const kept = localStorage.getItem(key);
      return kept === null ? first : (JSON.parse(kept) as T);
    } catch {
      return first;
    }
  });
  return [
    value,
    (v) => {
      setValue(v);
      try {
        localStorage.setItem(key, JSON.stringify(v));
      } catch {
        // storage blocked
      }
    },
  ];
}

function useWorld() {
  const [decided, setDecided] = useState<Record<string, Decision>>({});
  // Yesterday ended in the middle of a review: one file of two is read.
  const [viewed, setViewed] = useState<string[]>([`${REVIEW.id}:jobs/backfill_ledger.py`]);
  const [said, setSaid] = useState<Record<string, Said[]>>({});
  const [open, setOpen] = useState<string[]>([REVIEW.id, WORKING.id, STUCK.id]);
  const [draft, setDraft] = useState("");
  const show = useCallback((id: string) => setOpen((x) => (x.includes(id) ? x : [...x, id])), []);
  return {
    decided,
    decide: (id: string, d: Decision) => setDecided((x) => (x[id] ? x : { ...x, [id]: d })),
    viewed,
    toggleViewed: (key: string) => setViewed((x) => (x.includes(key) ? x.filter((k) => k !== key) : [...x, key])),
    said,
    say: (id: string, text: string) =>
      setSaid((x) => ({ ...x, [id]: [...(x[id] ?? []), { who: "you", text }, { who: "agent", text: "Принял. Это прототип, поэтому дальше я ничего не делаю." }] })),
    open,
    show,
    close: (id: string) => setOpen((x) => x.filter((i) => i !== id)),
    draft,
    setDraft,
  };
}

const World = createContext<ReturnType<typeof useWorld> | null>(null);
export const ConceptWorld = ({ children }: { children: ReactNode }) => <World.Provider value={useWorld()}>{children}</World.Provider>;
export const useConcept = () => useContext(World)!;

/**
 * Keys of our own: Alt with a digit or an arrow (free in Chrome, unlike Ctrl+1…9, Ctrl+E, F6, F7), Ctrl+K as today, and a double
 * Shift. By `code`, so they work in the Russian layout and with Option on a Mac. No key approves anything.
 */
export function useKeys(keys: Record<string, () => void>) {
  useEffect(() => {
    let shift = 0;
    const onKey = (e: KeyboardEvent) => {
      const name = e.altKey && !e.ctrlKey && !e.metaKey ? `Alt+${e.code.replace("Digit", "")}` : (e.ctrlKey || e.metaKey) && e.code === "KeyK" ? "search" : "";
      if (e.key !== "Shift") shift = 0;
      const run = keys[name];
      if (!run) return;
      e.preventDefault();
      run();
    };
    const onUp = (e: KeyboardEvent) => {
      if (e.key !== "Shift") return;
      if (e.timeStamp - shift < 350) keys.search?.();
      shift = e.timeStamp;
    };
    window.addEventListener("keydown", onKey);
    window.addEventListener("keyup", onUp);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("keyup", onUp);
    };
  });
}
