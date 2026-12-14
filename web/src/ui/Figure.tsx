import { useLayoutEffect, useRef } from "react";
import { DURATION } from "./motion/motion";
import { useEnterMotion } from "./motion/useEnterMotion";

/**
 * A number that lives on the screen (KIN-341): when what is written changes, the new text comes from below if `value` grew and
 * from above if it fell. It is there at once, only the picture moves; the first text, and one that stays, stand still.
 */
export function Figure({ value, children }: { value: number; children: string | number }) {
  const ref = useRef<HTMLSpanElement>(null);
  const was = useRef(value);
  useEnterMotion(ref, String(children), () => ({ opacity: 0, transform: `translateY(${value > was.current ? 50 : -50}%)` }), DURATION.slow);
  useLayoutEffect(() => {
    was.current = value; // after the effect above has read it
  }, [value]);
  return <span ref={ref} className="figure">{children}</span>;
}
