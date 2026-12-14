import type { ReactNode } from "react";

/** A named row of related controls (filters, view switches) that wraps on narrow screens; the label is its legend. */
export function Toolbar({ label, className, children }: { label: string; className?: string; children: ReactNode }) {
  return (
    <fieldset className={["toolbar", className].filter(Boolean).join(" ")}>
      <legend className="muted">{label}</legend>
      {children}
    </fieldset>
  );
}
