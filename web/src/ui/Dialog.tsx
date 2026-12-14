import { useEffect, useId, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { NotifyProvider } from "./notify";

const FOCUSABLE = "a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), summary";

/**
 * A modal for a task with content of its own (ConfirmDialog asks one question). Focus starts on the title, Tab stays
 * inside, Escape closes, the page behind is inert and gets the focus back. It has its own status region: messages in
 * the app's one (inert now) would not be announced.
 */
export function Dialog({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const id = useId();
  const ref = useRef<HTMLDivElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const close = useRef(onClose);
  useEffect(() => {
    close.current = onClose;
  }, [onClose]);
  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    const host = ref.current?.closest(".dialog-backdrop");
    const others = [...document.body.children].filter((el) => el !== host && !el.hasAttribute("inert"));
    others.forEach((el) => el.setAttribute("inert", ""));
    heading.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") close.current();
      if (e.key !== "Tab" || !ref.current) return;
      // What a closed <details> holds cannot take focus.
      const items = [...ref.current.querySelectorAll<HTMLElement>(FOCUSABLE)].filter(
        (el) => el.tagName === "SUMMARY" || !el.closest("details:not([open])"),
      );
      const first = items[0];
      const last = items[items.length - 1];
      if (!first || !last) return;
      const at = document.activeElement;
      if (e.shiftKey && (at === first || at === heading.current || !ref.current.contains(at))) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && (at === last || !ref.current.contains(at))) {
        e.preventDefault();
        first.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      others.forEach((el) => el.removeAttribute("inert"));
      // The opener may be gone (an empty state that got its first row): then the page's heading.
      (opener?.isConnected ? opener : document.querySelector<HTMLElement>(".page-heading"))?.focus();
    };
  }, []);

  return createPortal(
    <div className="dialog-backdrop">
      <NotifyProvider>
        {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- same modal pattern as ConfirmDialog (inert page, own focus trap) */}
        <div ref={ref} role="dialog" aria-modal="true" aria-labelledby={`${id}-title`} className="dialog dialog-wide">
          <h2 id={`${id}-title`} ref={heading} tabIndex={-1}>
            {title}
          </h2>
          {children}
        </div>
      </NotifyProvider>
    </div>,
    document.body,
  );
}
