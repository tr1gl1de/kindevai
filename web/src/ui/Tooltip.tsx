import * as RadixTooltip from "@radix-ui/react-tooltip";
import { useEffect, useRef, useState, type ReactElement } from "react";
import { useOverlayHost } from "./overlayHost";

/** The first hint waits a moment at the pointer; within SKIP_MS of one closing, the next shows at once. */
const DELAY_MS = 400;
const SKIP_MS = 300;
/**
 * When a hint last closed, shared by every tooltip of the page. Radix keeps this in its provider, which would have to sit
 * at the app's root: that root is loaded on the first visit, and the provider brings all of the Radix tooltip into it
 * (+35 kB, far over the first-visit budget). So each tooltip has its own provider without a delay, and the delay is kept here.
 */
let lastClosed = Number.NEGATIVE_INFINITY;

/**
 * A short hint at the pointer and at the keyboard focus (KIN-432, Radix tooltip, WAI-ARIA tooltip pattern). It adds to
 * the control's own name and never replaces it: a phone has no pointer to show it (ux.md, WCAG 4.1.2). WCAG 1.4.13: it
 * stays while the pointer moves onto it, Escape hides it, and it does not hide what it belongs to.
 * `children` is the control itself (one element that takes a ref, such as Button or IconButton). A disabled button gets
 * no pointer or focus events, so its hint never shows: wrap it in a focusable element (`<span tabIndex={0}>`), or better,
 * say beside the button why it is disabled (ux.md, Forms).
 */
export function Tooltip({ text, side = "top", children }: { text: string; side?: "top" | "right" | "bottom" | "left"; children: ReactElement }) {
  const [host, hostRef, density] = useOverlayHost();
  const [open, setOpen] = useState(false);
  const timer = useRef<number>(undefined);
  // The keyboard focus shows the hint at once, as Radix does.
  const focusing = useRef(false);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  const onOpenChange = (next: boolean) => {
    window.clearTimeout(timer.current);
    if (!next) {
      if (open) lastClosed = performance.now();
      setOpen(false);
    } else if (focusing.current || performance.now() - lastClosed < SKIP_MS) {
      setOpen(true);
    } else {
      timer.current = window.setTimeout(() => setOpen(true), DELAY_MS);
    }
  };

  return (
    <RadixTooltip.Provider delayDuration={0}>
      <RadixTooltip.Root open={open} onOpenChange={onOpenChange}>
        <RadixTooltip.Trigger
          asChild
          ref={hostRef}
          onFocus={() => {
            // Runs just before Radix asks to open for this focus.
            focusing.current = true;
            queueMicrotask(() => (focusing.current = false));
          }}
        >
          {children}
        </RadixTooltip.Trigger>
        <RadixTooltip.Portal container={host}>
          <RadixTooltip.Content className="tooltip" data-density={density} side={side} sideOffset={6} collisionPadding={8}>
            {text}
          </RadixTooltip.Content>
        </RadixTooltip.Portal>
      </RadixTooltip.Root>
    </RadixTooltip.Provider>
  );
}
