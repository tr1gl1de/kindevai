import { createContext, useContext, type ReactNode } from "react";
import { createPortal } from "react-dom";

/** The element of the shell's context panel that pages fill (KIN-136); null while the panel is hidden. */
export const ContextPanelSlotContext = createContext<HTMLElement | null>(null);

/**
 * Content a page puts into the context panel (e.g. the artifacts panel, KIN-135). It renders only while the panel is
 * shown: on phones and in the Telegram Mini App the panel is a section after the page, so the content still appears.
 */
export function ContextPanelContent({ children }: { children: ReactNode }) {
  const slot = useContext(ContextPanelSlotContext);
  return slot ? createPortal(children, slot) : null;
}
