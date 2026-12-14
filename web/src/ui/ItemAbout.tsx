import type { ReactNode } from "react";

/** The first line of a list item of work (KIN-340): the card's key, then what it belongs to and its state. */
export const ItemAbout = ({ itemKey, children }: { itemKey?: string; children: ReactNode }) => (
  <p className="row item-about muted small">
    {itemKey && <span className="mono">{itemKey}</span>}
    {children}
  </p>
);
