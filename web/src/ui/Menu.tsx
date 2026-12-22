import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { useEffect, useRef, useState, type FocusEvent, type KeyboardEvent, type ReactNode } from "react";
import { Button, IconButton } from "./Button";
import { moreIcon } from "./icons";
import { Icon } from "./Icon";
import { useOverlayHost } from "./overlayHost";

export interface MenuItem {
  id: string;
  label: string;
  onSelect: () => void;
  /** Destructive: drawn in the danger colour; the action itself still confirms with the object's name. */
  danger?: boolean;
  disabled?: boolean;
}

/**
 * Overflow "…" menu for secondary and destructive actions (KIN-156, WAI-ARIA menu button), on the Radix dropdown menu
 * (KIN-432): opening focuses the first item, arrows (wrapping), Home/End and typing a letter move over enabled items,
 * Escape closes it with focus back on the button, Tab closes it and moves on from the button, an outside click closes
 * it. Choosing an item puts focus back on the button before the action runs, so a confirm dialog returns focus there.
 * Not modal: a modal Radix menu locks scrolling with an inline <style>, which the CSP refuses.
 */
export function Menu({ label, items, textIcon }: {
  label: string;
  items: MenuItem[];
  /** A button that shows the label as its text, after this icon, in place of the "…" (KIN-575). */
  textIcon?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const [host, hostRef, density] = useOverlayHost();
  const content = useRef<HTMLDivElement>(null);

  // Closes when the page scrolls or resizes, as the old menu did (KIN-156): Radix would keep it open, following a button
  // that may have left the view. Scrolling the menu's own list keeps it.
  useEffect(() => {
    if (!open) return;
    const dismiss = (e: Event) => {
      if (!(e.target instanceof Node && content.current?.contains(e.target))) setOpen(false);
    };
    window.addEventListener("resize", dismiss);
    window.addEventListener("scroll", dismiss, true);
    return () => {
      window.removeEventListener("resize", dismiss);
      window.removeEventListener("scroll", dismiss, true);
    };
  }, [open]);

  // A click opens it too: the first item gets the focus either way (APG menu button). Radix gives a pointer-opened menu
  // the focus on the list itself.
  const onFocus = (e: FocusEvent<HTMLDivElement>) => {
    if (e.target === e.currentTarget) e.currentTarget.querySelector<HTMLElement>('[role="menuitem"]:not([data-disabled])')?.focus({ preventScroll: true });
  };

  const onKeyDownCapture = (e: KeyboardEvent) => {
    if (e.key !== "Tab") return;
    // Back on the button first, so the browser's Tab moves on from there instead of from a removed item; Radix itself
    // would keep Tab inside the menu.
    e.stopPropagation();
    trigger.current?.focus();
    setOpen(false);
  };

  return (
    <DropdownMenu.Root open={open} onOpenChange={setOpen} modal={false}>
      <span className="menu-wrap">
        <DropdownMenu.Trigger asChild ref={hostRef}>
          {textIcon ? (
            <Button ref={trigger} icon={textIcon}>{label}</Button>
          ) : (
            <IconButton ref={trigger} label={label} icon={<Icon of={moreIcon} />} />
          )}
        </DropdownMenu.Trigger>
      </span>
      <DropdownMenu.Portal container={host}>
        <DropdownMenu.Content
          ref={content}
          aria-label={label}
          className="menu"
          data-density={density}
          side="bottom"
          align="end"
          sideOffset={4}
          collisionPadding={8}
          loop
          onFocus={onFocus}
          // Each way out places the focus itself (Escape, Tab, an item); Radix would put it back on the button after an
          // item's action has moved it on, e.g. into a rename field.
          onCloseAutoFocus={(e) => e.preventDefault()}
          onEscapeKeyDown={() => trigger.current?.focus()}
          onKeyDownCapture={onKeyDownCapture}
        >
          {items.map((item) => (
            <DropdownMenu.Item
              key={item.id}
              disabled={item.disabled}
              className={item.danger ? "menu-item danger" : "menu-item"}
              onSelect={() => {
                trigger.current?.focus();
                setOpen(false);
                item.onSelect();
              }}
            >
              {item.label}
            </DropdownMenu.Item>
          ))}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}
