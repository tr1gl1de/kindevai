import { cloneElement, useEffect, useId, useState, type ReactElement } from "react";

/**
 * A short description of its trigger (KIN-156), shown on hover and keyboard focus (WCAG 1.4.13): it stays while the
 * pointer is over it, Escape dismisses it, and it describes the trigger (aria-describedby) whether shown or not.
 * Not for essential information — touch users rarely see it.
 */
export function Tooltip({ content, children }: { content: string; children: ReactElement<{ "aria-describedby"?: string }> }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (!open) return;
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);
  const described = [children.props["aria-describedby"], id].filter(Boolean).join(" ");
  return (
    <span
      className="tooltip-wrap"
      onMouseEnter={() => setOpen(true)}
      onMouseLeave={() => setOpen(false)}
      onFocus={() => setOpen(true)}
      onBlur={() => setOpen(false)}
    >
      {cloneElement(children, { "aria-describedby": described })}
      <span role="tooltip" id={id} className="tooltip" hidden={!open}>
        {content}
      </span>
    </span>
  );
}
