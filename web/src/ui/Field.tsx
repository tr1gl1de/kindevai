import { useId, type InputHTMLAttributes, type ReactNode, type Ref, type SelectHTMLAttributes, type TextareaHTMLAttributes } from "react";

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
const fieldClass = (m: Measure) => `field field-${m}`;

/** While an error is shown it carries the guidance, so the hint is hidden unless it helps fix the error. */
function visibleHint<T extends ReactNode>(hint?: T, error?: string, keepHint?: boolean) {
  return error && !keepHint ? undefined : hint;
}

function describedBy(hintId: string, errorId: string, hint?: ReactNode, error?: string) {
  return [error ? errorId : null, hint ? hintId : null].filter(Boolean).join(" ") || undefined;
}

/** Labelled input with hint and inline error wired to aria-describedby / aria-invalid. */
export function TextField({
  label,
  hint: rawHint,
  error,
  keepHint,
  measure = "medium",
  id,
  ref,
  ...input
}: Common & InputHTMLAttributes<HTMLInputElement> & { ref?: Ref<HTMLInputElement> }) {
  const hint = visibleHint(rawHint, error, keepHint);
  const auto = useId();
  const fid = id ?? auto;
  return (
    <div className={fieldClass(measure)}>
      <label htmlFor={fid}>{label}</label>
      <input
        ref={ref}
        id={fid}
        aria-invalid={error ? true : undefined}
        aria-describedby={describedBy(`${fid}-hint`, `${fid}-error`, hint, error)}
        {...input}
      />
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

/** Labelled select with the same error/hint wiring as TextField. */
export function SelectField({
  label,
  hint,
  error,
  measure = "medium",
  id,
  ref,
  children,
  ...select
}: Common & SelectHTMLAttributes<HTMLSelectElement> & { children: ReactNode; ref?: Ref<HTMLSelectElement> }) {
  const auto = useId();
  const fid = id ?? auto;
  return (
    <div className={fieldClass(measure)}>
      <label htmlFor={fid}>{label}</label>
      <select
        ref={ref}
        id={fid}
        aria-invalid={error ? true : undefined}
        aria-describedby={describedBy(`${fid}-hint`, `${fid}-error`, hint, error)}
        {...select}
      >
        {children}
      </select>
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

/** Labelled multi-line input (e.g. a PEM key) with the same error/hint wiring as TextField. */
export function TextAreaField({
  label,
  hint: rawHint,
  error,
  keepHint,
  measure = "long",
  id,
  ref,
  ...area
}: Omit<Common, "hint"> & { hint?: ReactNode } & TextareaHTMLAttributes<HTMLTextAreaElement> & { ref?: Ref<HTMLTextAreaElement> }) {
  const hint = visibleHint(rawHint, error, keepHint);
  const auto = useId();
  const fid = id ?? auto;
  return (
    <div className={fieldClass(measure)}>
      <label htmlFor={fid}>{label}</label>
      <textarea
        ref={ref}
        id={fid}
        aria-invalid={error ? true : undefined}
        aria-describedby={describedBy(`${fid}-hint`, `${fid}-error`, hint, error)}
        {...area}
      />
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
