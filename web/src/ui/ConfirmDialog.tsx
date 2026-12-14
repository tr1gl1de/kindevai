import { useEffect, useId, useRef, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";

interface Props {
  title: string;
  text: string;
  confirmLabel: string;
  cancelLabel: string;
  busy?: boolean;
  /** Extra content under the text, e.g. a preview of what will be created. */
  children?: ReactNode;
  /** Disables the confirm button (e.g. nothing to confirm yet). */
  confirmDisabled?: boolean;
  /** Style of the confirm button: "danger" (default) for destructive actions, "primary" otherwise. */
  tone?: "danger" | "primary";
  /** Where focus starts instead of Cancel, e.g. the field of a dialog that asks for a name or a password. */
  initialFocus?: RefObject<HTMLElement | null>;
  onConfirm: () => void;
  onCancel: () => void;
}

/**
 * Modal confirmation for destructive actions. Focus starts on Cancel (safe default), Tab stays inside, Escape
 * cancels, and the rest of the page is inert while it is open. Focus returns to the opener if it still exists.
 */
export function ConfirmDialog({
  title,
  text,
  confirmLabel,
  cancelLabel,
  busy,
  children,
  confirmDisabled,
  tone = "danger",
  initialFocus,
  onConfirm,
  onCancel,
}: Props) {
  const id = useId();
  const ref = useRef<HTMLDivElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);

  // The open effect runs once: a new onCancel each render (inline callbacks) must not steal focus from a field.
  const cancel = useRef(onCancel);
  useEffect(() => {
    cancel.current = onCancel;
  }, [onCancel]);
  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    const host = ref.current?.closest(".dialog-backdrop");
    const others = [...document.body.children].filter((el) => el !== host && !el.hasAttribute("inert"));
    others.forEach((el) => el.setAttribute("inert", ""));
    (initialFocus?.current ?? cancelRef.current)?.focus();
    // Keeps Tab / Shift+Tab cycling between the dialog's fields and buttons.
    const trap = (e: KeyboardEvent) => {
      const items = ref.current
        ? [...ref.current.querySelectorAll<HTMLElement>("input:not([disabled]), button:not([disabled]), select:not([disabled])")]
        : [];
      const first = items[0];
      const last = items[items.length - 1];
      if (!first || !last) return;
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") cancel.current();
      if (e.key === "Tab") trap(e);
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      others.forEach((el) => el.removeAttribute("inert"));
      if (opener?.isConnected) opener.focus();
    };
  }, [initialFocus]);

  return createPortal(
    <div className="dialog-backdrop">
      <div
        ref={ref}
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={`${id}-title`}
        aria-describedby={`${id}-text`}
        className={children ? "dialog dialog-wide" : "dialog"}
      >
        <h2 id={`${id}-title`}>{title}</h2>
        <p id={`${id}-text`}>{text}</p>
        {children}
        <div className="dialog-actions">
          <button ref={cancelRef} type="button" className="button" onClick={onCancel}>
            {cancelLabel}
          </button>
          <button type="button" className={`button ${tone}`} disabled={busy || confirmDisabled} onClick={onConfirm}>
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
