import { useState } from "react";

const KEY = "kindevai.thinking";

const read = () => {
  try {
    return window.localStorage.getItem(KEY) === "open";
  } catch {
    return false; // storage is blocked: folded, as for everybody at first
  }
};

/** Whether this browser's user left the block open the last time; only the choice is stored, never a thought. */
export function useOpenChoice(): [open: boolean, choose: (open: boolean) => void] {
  const [open, setOpen] = useState(read);
  return [
    open,
    (next) => {
      setOpen(next);
      try {
        if (next) window.localStorage.setItem(KEY, "open");
        else window.localStorage.removeItem(KEY);
      } catch {
        // not remembered
      }
    },
  ];
}
