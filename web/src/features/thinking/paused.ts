import { createContext, useContext, useEffect, useRef } from "react";

/**
 * KIN-579: true inside a conversation that is mounted but not on screen: its live follows stop and its reads wait (one
 * CPU serves them all). Open decisions are not held back: they stay counted and said.
 */
export const PausedContext = createContext(false);
export const usePaused = () => useContext(PausedContext);

/** Reads at once when the conversation comes back on screen. */
export function useReadOnResume(paused: boolean, read: () => unknown) {
  const was = useRef(paused);
  useEffect(() => {
    if (was.current && !paused) void read();
    was.current = paused;
  });
}
