import { useId, type ReactNode, type Ref } from "react";
import { FieldError } from "./FieldError";

/**
 * Controls that answer one question together (KIN-339): the question as a legend, what explains it, what is wrong with the
 * answer, then the controls. `ref` takes the focus after a failed save (ui/form).
 */
export function FieldGroup({ legend, hideLegend, hint, error, layout, className, ref, children }: {
  legend: ReactNode;
  /** The legend is for screen readers: a heading right above says the same. */
  hideLegend?: boolean;
  hint?: ReactNode;
  error?: ReactNode;
  /** "row": short choices side by side; "spaced": cards and choices with hints, apart from each other. */
  layout?: "row" | "spaced";
  /** For the place in a layout only. */
  className?: string;
  ref?: Ref<HTMLFieldSetElement>;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <fieldset
      ref={ref}
      tabIndex={ref || error ? -1 : undefined}
      className={["field-group", layout && `field-group-${layout}`, className].filter(Boolean).join(" ")}
      aria-invalid={error ? true : undefined}
      aria-describedby={[error && `${id}-error`, hint && `${id}-hint`].filter(Boolean).join(" ") || undefined}
    >
      <legend className={hideLegend ? "visually-hidden" : undefined}>{legend}</legend>
      {error && (
        <FieldError id={`${id}-error`} role="alert">
          {error}
        </FieldError>
      )}
      {hint && (
        <p id={`${id}-hint`} className="field-hint">
          {hint}
        </p>
      )}
      {children}
    </fieldset>
  );
}
