import type { ReactNode } from "react";

/** A named row of related controls (filters, view switches) that wraps on narrow screens; the label is its legend. */
export function Toolbar({ label, hideLegend, className, children }: { label: string; hideLegend?: boolean; className?: string; children: ReactNode }) {
  return (
    <fieldset className={["toolbar", className].filter(Boolean).join(" ")}>
      <legend className={hideLegend ? "visually-hidden" : "muted"}>{label}</legend>
      {children}
    </fieldset>
  );
}
