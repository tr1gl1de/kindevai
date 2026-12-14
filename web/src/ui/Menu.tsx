import { useEffect, useId, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { IconButton } from "./Button";

export interface MenuItem {
  id: string;
  label: string;
  onSelect: () => void;
  /** Destructive: drawn in the danger colour; the action itself still confirms with the object's name. */
  danger?: boolean;
  disabled?: boolean;
}

const Dots = () => (
  <svg viewBox="0 0 20 20" width="20" height="20" fill="currentColor">
    <circle cx="4" cy="10" r="1.75" />
    <circle cx="10" cy="10" r="1.75" />
    <circle cx="16" cy="10" r="1.75" />
  </svg>
);

/**
 * Overflow "…" menu for secondary and destructive actions (KIN-156, WAI-ARIA menu button): opening focuses the first
 * item, arrows/Home/End move over enabled items, Escape and Tab close it, an outside click closes it, and choosing an
 * item closes it with focus back on the button before the action runs (so a confirm dialog returns focus there).
 */
const enabledItems = (list: HTMLUListElement | null) => [
  ...(list?.querySelectorAll<HTMLElement>('[role="menuitem"]:not([aria-disabled="true"])') ?? []),
];

export function Menu({ label, items }: { label: string; items: MenuItem[] }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  // Fixed to the viewport under the button, so a scrolling table wrapper does not clip it; closes on scroll/resize.
  const [place, setPlace] = useState<CSSProperties>();
  const wrap = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLUListElement>(null);

  useEffect(() => {
    if (!open) return;
    enabledItems(list.current)[0]?.focus({ preventScroll: true });
    const outside = (e: MouseEvent) => {
      if (!wrap.current?.contains(e.target as Node)) setOpen(false);
    };
    const dismiss = (e: Event) => {
      if (!(e.target instanceof Node && list.current?.contains(e.target))) setOpen(false);
    };
    document.addEventListener("mousedown", outside);
    window.addEventListener("resize", dismiss);
    window.addEventListener("scroll", dismiss, true);
    return () => {
      document.removeEventListener("mousedown", outside);
      window.removeEventListener("resize", dismiss);
      window.removeEventListener("scroll", dismiss, true);
    };
  }, [open]);

  const close = () => {
    setOpen(false);
    trigger.current?.focus();
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const all = enabledItems(list.current);
    const i = all.indexOf(document.activeElement as HTMLElement);
    const move = (n: number) => {
      e.preventDefault();
      all[(n + all.length) % all.length]?.focus();
    };
    if (e.key === "ArrowDown") move(i + 1);
    else if (e.key === "ArrowUp") move(i - 1);
    else if (e.key === "Home") move(0);
    else if (e.key === "End") move(all.length - 1);
    else if (e.key === "Escape") {
      e.preventDefault();
      close();
    } else if (e.key === "Tab") {
      // Back on the button first, so the browser's Tab moves on from there instead of from a removed item.
      trigger.current?.focus();
      setOpen(false);
    }
  };

  return (
    <div className="menu-wrap" ref={wrap}>
      <IconButton
        ref={trigger}
        label={label}
        icon={<Dots />}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onKeyDown={(e) => {
          if (e.key === "Escape" && open) setOpen(false);
        }}
        onClick={() => {
          const r = trigger.current?.getBoundingClientRect();
          const right = Math.max(8, window.innerWidth - (r?.right ?? 0));
          // Opens upwards when the lower half of the viewport has no room for it.
          if (r) setPlace(r.bottom > window.innerHeight / 2 ? { bottom: window.innerHeight - r.top + 4, right } : { top: r.bottom + 4, right });
          setOpen((o) => !o);
        }}
      />
      {open && (
        <ul role="menu" id={id} aria-label={label} className="menu" style={place} ref={list} onKeyDown={onKeyDown}>
          {items.map((item) => (
            <li key={item.id} role="none">
              <button
                type="button"
                role="menuitem"
                tabIndex={-1}
                aria-disabled={item.disabled || undefined}
                className={item.danger ? "menu-item danger" : "menu-item"}
                onClick={() => {
                  if (item.disabled) return;
                  close();
                  item.onSelect();
                }}
              >
                {item.label}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
