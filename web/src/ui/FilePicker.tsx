import { useId, useState, type DragEvent, type ReactNode } from "react";
import { buttonClass } from "./Button";
import { Progress } from "./Progress";
import { FieldError } from "./FieldError";

/**
 * Chooses files (KIN-337): a button that is the label of a native file input, and a place to drop them. `children` are the
 * lists of what was chosen. The limits belong to the caller, which checks them before it uploads.
 */
export function FilePicker({ label, hint, disabled, onFiles, children }: {
  label: string;
  hint: ReactNode;
  disabled?: boolean;
  onFiles: (files: File[]) => void;
  children?: ReactNode;
}) {
  const id = useId();
  const [over, setOver] = useState(false);
  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setOver(false);
    if (!disabled && e.dataTransfer.files.length) onFiles([...e.dataTransfer.files]);
  };
  return (
    <div className={`attachment-picker${over ? " drag-over" : ""}`}
      onDragOver={(e) => { e.preventDefault(); setOver(true); }}
      onDragLeave={() => setOver(false)}
      onDrop={onDrop}>
      <input id={id} type="file" multiple className="visually-hidden attachment-input" disabled={disabled} aria-describedby={`${id}-hint`}
        onChange={(e) => {
          const files = e.target.files ? [...e.target.files] : [];
          e.target.value = ""; // the same file can be chosen again
          if (files.length) onFiles(files);
        }} />
      <label htmlFor={id} className={buttonClass("secondary", "md", "attachment-button")}>{label}</label>
      <span id={`${id}-hint`} className="muted">
        {hint}
      </span>
      {children}
    </div>
  );
}

/** One chosen file: its name and facts, the bar while it is on its way, why it was refused, and what can be done with it. */
export function FileRow({ name, meta, progress, error, failed = !!error, action }: {
  name: string;
  meta: ReactNode;
  /** While the file waits or uploads: the share that is done, 0..1. */
  progress?: { value: number; label: string; active?: boolean };
  error?: string;
  /** The file itself was refused, not an action on it. */
  failed?: boolean;
  action?: ReactNode;
}) {
  return (
    <li className={`attachment-item${failed ? " error" : ""}`}>
      <span className="attachment-name">{name}</span>
      <span className="muted">{meta}</span>
      {progress && <Progress active={progress.active} value={progress.value} aria-label={progress.label} />}
      {error && <FieldError role="alert">{error}</FieldError>}
      {action}
    </li>
  );
}
