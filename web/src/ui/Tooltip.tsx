import * as RadixTooltip from "@radix-ui/react-tooltip";
import type { ReactElement } from "react";
import { useOverlayHost } from "./overlayHost";

/**
 * A short hint at the pointer and at the keyboard focus (KIN-432, Radix tooltip, WAI-ARIA tooltip pattern). It adds to
 * the control's own name and never replaces it: a phone has no pointer to show it (ux.md, WCAG 4.1.2). WCAG 1.4.13: it
 * stays while the pointer moves onto it, Escape hides it, and it does not hide what it belongs to.
 * `children` is the control itself (one element that takes a ref, such as Button or IconButton).
 */
export function Tooltip({ text, side = "top", children }: { text: string; side?: "top" | "right" | "bottom" | "left"; children: ReactElement }) {
  const [host, hostRef] = useOverlayHost();
  return (
    <RadixTooltip.Provider delayDuration={400} skipDelayDuration={200}>
      <RadixTooltip.Root>
        <RadixTooltip.Trigger asChild ref={hostRef}>
          {children}
        </RadixTooltip.Trigger>
        <RadixTooltip.Portal container={host}>
          <RadixTooltip.Content className="tooltip" side={side} sideOffset={6} collisionPadding={8}>
            {text}
          </RadixTooltip.Content>
        </RadixTooltip.Portal>
      </RadixTooltip.Root>
    </RadixTooltip.Provider>
  );
}
