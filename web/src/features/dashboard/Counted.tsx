import type { ReactNode } from "react";
import { Figure } from "../../ui/Figure";

/** A card's title with how many things the card is about: "Waiting for you · 3". */
export const Counted = ({ n, children }: { n: number; children: ReactNode }) => (
  <>
    {children}
    {n > 0 && <> · <Figure value={n}>{n}</Figure></>}
  </>
);
