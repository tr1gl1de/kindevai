import { useState } from "react";

/** A value remembered per person in this browser (panel sizes, open tasks); without storage it lasts until reload. */
export function useKept<T>(name: string, userId: string, first: T): [T, (v: T) => void] {
  const key = `kindevai.workbench.${name}.${userId}`;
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
