import * as RadixPopover from "@radix-ui/react-popover";
import type { ReactElement, ReactNode } from "react";
import { useOverlayHost } from "./overlayHost";

/**
 * A panel that opens from a button and stays beside it (KIN-432, Radix popover, non-modal WAI-ARIA dialog): more about
 * a value, a few settings, a short choice. Opening moves the focus into the panel; Escape, a click outside or the
 * button closes it, and the focus goes back to the button unless the user moved it elsewhere. Not modal: a modal Radix
 * popover locks scrolling with an inline <style>, which the CSP refuses; a question that must be answered is a Dialog.
 * `trigger` is one element that takes a ref (Button, IconButton); `label` names the panel for a screen reader.
 */
export function Popover({
  label,
  trigger,
  children,
  side = "bottom",
  align = "start",
  open,
  onOpenChange,
  className,
  id,
}: {
  label: string;
  trigger: ReactElement;
  children: ReactNode;
  side?: "top" | "right" | "bottom" | "left";
  align?: "start" | "center" | "end";
  /** Controlled: the owner keeps the state, e.g. to close the panel after a choice. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** A panel of its own kind (ui/Combobox), next to the class "popover". */
  className?: string;
  /** The panel's id, for a trigger that names it in aria-controls itself (ui/Combobox). */
  id?: string;
}) {
  const [host, hostRef, density] = useOverlayHost();
  return (
    <RadixPopover.Root open={open} onOpenChange={onOpenChange}>
      <RadixPopover.Trigger asChild ref={hostRef}>
        {trigger}
      </RadixPopover.Trigger>
      <RadixPopover.Portal container={host}>
        <RadixPopover.Content id={id} data-density={density} aria-label={label} className={className ? `popover ${className}` : "popover"} side={side} align={align} sideOffset={4} collisionPadding={8}>
          {children}
        </RadixPopover.Content>
      </RadixPopover.Portal>
    </RadixPopover.Root>
  );
}
