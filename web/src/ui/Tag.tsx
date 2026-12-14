import type { ReactNode } from "react";

/** A label people give to things (KIN-337): its colour is a dot, the text stays in the text's own colour. */
export const Tag = ({ color, children }: { color?: string; children: ReactNode }) => (
  <span className="tag">
    <span className="tag-dot" style={{ background: color }} aria-hidden="true" />
    {children}
  </span>
);
