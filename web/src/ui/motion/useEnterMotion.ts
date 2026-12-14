import { useEffectEvent, useLayoutEffect, useRef, type RefObject } from "react";
import { DURATION, play, type Start } from "./motion";

/**
 * Plays the content of `ref` in when `id` names another content, never on the first one. Content that only got new data
 * keeps its id and stays still.
 */
export function useEnterMotion(ref: RefObject<HTMLElement | null>, id: string | undefined, start: (from: string | undefined) => Start, duration = DURATION.base) {
  const shown = useRef(id);
  const enter = useEffectEvent((from: string | undefined) => {
    if (ref.current) play(ref.current, start(from), duration);
  });
  useLayoutEffect(() => {
    if (shown.current === id) return;
    const from = shown.current;
    shown.current = id;
    enter(from);
  }, [id]);
}
