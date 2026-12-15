import { useCallback, useState } from "react";

/**
 * A value remembered per person in this browser (panel sizes, open tasks); without storage it lasts until reload.
 * `valid` checks what was read: a stale or broken value gives `first`, never a broken shell.
 */
export function useKept<T>(name: string, userId: string, first: T, valid: (v: unknown) => v is T): [T, (v: T | ((prev: T) => T)) => void] {
  const key = `kindevai.workbench.${name}.${userId}`;
  const [value, setValue] = useState<T>(() => {
    try {
      const kept = localStorage.getItem(key);
      if (kept === null) return first;
      const v: unknown = JSON.parse(kept);
      return valid(v) ? v : first;
    } catch {
      return first;
    }
  });
  const set = useCallback(
    (next: T | ((prev: T) => T)) =>
      setValue((prev) => {
        const v = typeof next === "function" ? (next as (prev: T) => T)(prev) : next;
        try {
          localStorage.setItem(key, JSON.stringify(v));
        } catch {
          // storage blocked
        }
        return v;
      }),
    [key],
  );
  return [value, set];
}

export const isBoolean = (v: unknown): v is boolean => typeof v === "boolean";

/** A width in pixels within its bounds. */
export const isWidthIn = (min: number, max: number) => (v: unknown): v is number =>
  typeof v === "number" && Number.isFinite(v) && v >= min && v <= max;
