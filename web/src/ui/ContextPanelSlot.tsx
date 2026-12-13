import { createContext, useContext, type ReactNode } from "react";
import { createPortal } from "react-dom";

/**
 * Where a page's panel content goes (KIN-136): the slot in the shell's context panel; null while the panel is hidden;
 * "page" on phones and in the Telegram Mini App, where it stays in the page itself (KIN-271).
 */
export const ContextPanelSlotContext = createContext<HTMLElement | "page" | null>(null);

/** Content a page puts into the context panel (e.g. the artifacts panel, KIN-135). It renders only where it is shown. */
export function ContextPanelContent({ children }: { children: ReactNode }) {
  const slot = useContext(ContextPanelSlotContext);
  return slot === "page" ? children : slot ? createPortal(children, slot) : null;
}
