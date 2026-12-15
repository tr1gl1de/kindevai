import { useRef, type KeyboardEvent, type PointerEvent } from "react";

/**
 * The edge of a panel that changes its size, the WAI-ARIA window splitter: drag it, or focus it and use the arrows, Home
 * and End; Enter folds the panel; a double click gives back its first size. Our own (0.6 kB gzip): the libraries weigh
 * 4-18 kB (RFC KIN-A-35 §33). WCAG 2.5.7: the panel toggles do the same without dragging.
 */
export function Splitter({ label, controls, side, size, first, min, max, onSize, onClose }: {
  label: string;
  controls: string;
  /** Where the panel lies from its edge. */
  side: "left" | "right";
  size: number;
  first: number;
  min: number;
  max: number;
  onSize: (size: number) => void;
  onClose: () => void;
}) {
  const from = useRef<{ at: number; size: number } | null>(null);
  const grows = side === "left" ? 1 : -1;
  const set = (n: number) => onSize(Math.round(Math.min(max, Math.max(min, n))));
  const onKeyDown = (e: KeyboardEvent) => {
    const step = ({ ArrowRight: 16, ArrowLeft: -16 } as Record<string, number>)[e.key];
    if (step) set(size + step * grows);
    else if (e.key === "Home") set(min);
    else if (e.key === "End") set(max);
    else if (e.key === "Enter") onClose();
    else return;
    e.preventDefault();
  };
  return (
    // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- <hr> cannot be a window splitter: it takes no focus (ARIA 1.2, separator)
    <div role="separator" tabIndex={0} aria-label={label} aria-controls={controls} aria-orientation="vertical"
      aria-valuenow={size} aria-valuemin={min} aria-valuemax={max} className={`wb-split wb-split-${side}`}
      onKeyDown={onKeyDown} onDoubleClick={() => onSize(first)}
      onPointerDown={(e: PointerEvent) => {
        e.currentTarget.setPointerCapture(e.pointerId);
        from.current = { at: e.clientX, size };
      }}
      onPointerMove={(e: PointerEvent) => from.current && set(from.current.size + (e.clientX - from.current.at) * grows)}
      onPointerUp={() => (from.current = null)} onPointerCancel={() => (from.current = null)} />
  );
}
