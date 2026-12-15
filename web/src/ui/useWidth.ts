import { useLayoutEffect, useState } from "react";

/** The element's content width, following resizes; undefined until measured or without ResizeObserver (jsdom). */
export function useWidth(el: HTMLElement | null): number | undefined {
  const [width, setWidth] = useState<number>();
  useLayoutEffect(() => {
    if (!el || typeof ResizeObserver === "undefined") return;
    const measured = el.clientWidth; // the observer's content width: the wrapper has no padding or border
    // Measuring layout before the first paint is what a layout effect is for: the table never flashes the wrong layout.
    // oxlint-disable-next-line react/set-state-in-effect
    if (measured > 0) setWidth(measured);
    const ro = new ResizeObserver((entries) => {
      const w = entries.at(-1)?.contentRect.width;
      if (w) setWidth(w);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return width;
}
