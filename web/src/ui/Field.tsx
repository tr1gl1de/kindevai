import { useId, type InputHTMLAttributes, type ReactNode, type Ref, type SelectHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { Input, Select, TextArea } from "./Input";

interface Common {
  label: string;
  hint?: string;
  error?: string;
  /** Keep the hint visible next to an error (e.g. where to find a token). */
  keepHint?: boolean;
  /** Width cap (KIN-156): short (numbers, codes), medium (default), long (text areas), full (URLs, keys). */
  measure?: Measure;
}

export type Measure = "short" | "medium" | "long" | "full";

/** The label above a control, its hint and inline error under it, wired to aria-describedby / aria-invalid. */
function Field({ label, hint: rawHint, error, keepHint, measure = "medium", id, children }: Omit<Common, "hint"> & {
  hint?: ReactNode;
  id?: string;
  children: (control: { id: string; invalid: boolean; "aria-describedby"?: string }) => ReactNode;
}) {
  const auto = useId();
  const fid = id ?? auto;
  // While an error is shown it carries the guidance, so the hint is hidden unless it helps fix the error.
  const hint = error && !keepHint ? undefined : rawHint;
  return (
    <div className={`field field-${measure}`}>
      <label htmlFor={fid}>{label}</label>
      {children({
        id: fid,
        invalid: !!error,
        "aria-describedby": [error && `${fid}-error`, hint && `${fid}-hint`].filter(Boolean).join(" ") || undefined,
      })}
      {error && (
        <p id={`${fid}-error`} className="field-error">
          {error}
        </p>
      )}
      {hint && (
        <p id={`${fid}-hint`} className="field-hint">
          {hint}
        </p>
      )}
    </div>
  );
}

/** Labelled input. */
export function TextField({ label, hint, error, keepHint, measure, id, ...input }: Common & InputHTMLAttributes<HTMLInputElement> & { ref?: Ref<HTMLInputElement> }) {
  return <Field {...{ label, hint, error, keepHint, measure, id }}>{(c) => <Input {...c} {...input} />}</Field>;
}

/** Labelled select; its hint stays beside an error. */
export function SelectField({ label, hint, error, measure, id, ...select }: Common & SelectHTMLAttributes<HTMLSelectElement> & { children: ReactNode; ref?: Ref<HTMLSelectElement> }) {
  return <Field {...{ label, hint, error, measure, id }} keepHint>{(c) => <Select {...c} {...select} />}</Field>;
}

/** Labelled multi-line input (e.g. a PEM key). */
export function TextAreaField({ label, hint, error, keepHint, measure = "long", id, ...area }: Omit<Common, "hint"> & { hint?: ReactNode } & TextareaHTMLAttributes<HTMLTextAreaElement> & { ref?: Ref<HTMLTextAreaElement> }) {
  return <Field {...{ label, hint, error, keepHint, measure, id }}>{(c) => <TextArea {...c} {...area} />}</Field>;
}
