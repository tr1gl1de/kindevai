import { useId, useRef, type ReactNode, type RefObject } from "react";
import { Dialog } from "./Dialog";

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

/** Asks one question before a destructive or costly action (ui/Dialog). Focus starts on Cancel, the safe answer. */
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
  const cancelRef = useRef<HTMLButtonElement>(null);
  return (
    <Dialog
      title={title}
      role="alertdialog"
      describedBy={id}
      size={children ? "md" : "sm"}
      initialFocus={initialFocus ?? cancelRef}
      onClose={onCancel}
      footer={
        <>
          <button ref={cancelRef} type="button" className="button" onClick={onCancel}>
            {cancelLabel}
          </button>
          <button type="button" className={`button ${tone}`} disabled={busy || confirmDisabled} onClick={onConfirm}>
            {confirmLabel}
          </button>
        </>
      }
    >
      <p id={id}>{text}</p>
      {children}
    </Dialog>
  );
}
