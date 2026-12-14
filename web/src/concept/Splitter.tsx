import { useRef, type KeyboardEvent, type PointerEvent } from "react";

/**
 * The edge of a panel that changes its size (WAI-ARIA window splitter): drag it, or focus it and use the arrows, Home, End; Enter
 * closes the panel, a double click gives it its first size. Our own: libraries for this weigh 4-18 kB gzip.
 */
export function Splitter({ label, controls, side, size, first, min, max, onSize, onClose }: {
  label: string;
  controls: string;
  /** Where the panel lies from its edge. */
  side: "left" | "right" | "bottom";
  size: number;
  first: number;
  min: number;
  max: number;
  onSize: (size: number) => void;
  onClose: () => void;
}) {
  const from = useRef<{ at: number; size: number } | null>(null);
  const level = side === "bottom";
  const grows = side === "left" ? 1 : -1;
  const at = (e: PointerEvent) => (level ? e.clientY : e.clientX);
  const set = (n: number) => onSize(Math.round(Math.min(max, Math.max(min, n))));
  const onKeyDown = (e: KeyboardEvent) => {
    const step = { ArrowRight: level ? 0 : 16, ArrowLeft: level ? 0 : -16, ArrowDown: level ? 16 : 0, ArrowUp: level ? -16 : 0 }[e.key];
    if (step) set(size + step * grows);
    else if (e.key === "Home") set(min);
    else if (e.key === "End") set(max);
    else if (e.key === "Enter") onClose();
    else return;
    e.preventDefault();
  };
  return (
    // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- <hr> cannot be a window splitter: it takes no focus (ARIA 1.2, separator)
    <div role="separator" tabIndex={0} aria-label={label} aria-controls={controls} aria-orientation={level ? "horizontal" : "vertical"}
      aria-valuenow={size} aria-valuemin={min} aria-valuemax={max} className={`ide-split ide-split-${side}`} onKeyDown={onKeyDown} onDoubleClick={() => onSize(first)}
      onPointerDown={(e) => {
        e.currentTarget.setPointerCapture(e.pointerId);
        from.current = { at: at(e), size };
      }}
      onPointerMove={(e) => from.current && set(from.current.size + (at(e) - from.current.at) * grows)}
      onPointerUp={() => (from.current = null)} onPointerCancel={() => (from.current = null)} />
  );
}
