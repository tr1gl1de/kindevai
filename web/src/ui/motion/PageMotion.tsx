import { useRef, type ReactNode } from "react";
import { useEnterMotion } from "./useEnterMotion";

/**
 * Fades a new page in while the menu around it stands still (KIN-272). Not React's <ViewTransition>: the browser takes no
 * clicks on what it animates, and React holds the new page's effects (its focus, its requests) until the end.
 */
export function PageMotion({ id, children }: { id: string | undefined; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEnterMotion(ref, id, () => ({ opacity: 0 }));
  return <div ref={ref}>{children}</div>;
}
