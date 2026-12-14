import { useId, type InputHTMLAttributes, type ReactNode, type Ref } from "react";

type Props = Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "children" | "className"> & {
  ref?: Ref<HTMLInputElement>;
  /** Its change is being saved: presses do nothing, and unlike a disabled control it keeps the focus. */
  busy?: boolean;
  /** For the place in a layout only. */
  className?: string;
} & (
  | {
      /** The visible name; the whole line takes the press. */
      children: ReactNode;
      /** Under the text; read as the description, not as a part of the name. */
      hint?: ReactNode;
      error?: ReactNode;
    }
  // The box alone, named for screen readers: no room for a hint or an error.
  | { children?: undefined; "aria-label": string; hint?: undefined; error?: undefined }
);

function Choice({ kind, children, hint, error, busy, className, onChange, onClick, "aria-describedby": more, ...input }: Props & { kind: "checkbox" | "radio" | "switch" }) {
  const id = useId();
  const control = (
    <input
      type={kind === "radio" ? "radio" : "checkbox"}
      role={kind === "switch" ? "switch" : undefined}
      aria-invalid={error ? true : undefined}
      aria-disabled={busy || undefined}
      aria-describedby={[error && `${id}-error`, hint && `${id}-hint`, more].filter(Boolean).join(" ") || undefined}
      {...input}
      // With `checked` React puts the box back by itself; one that keeps its own value must not toggle at all.
      onClick={busy && input.checked === undefined ? (e) => e.preventDefault() : onClick}
      onChange={busy ? () => {} : onChange}
    />
  );
  if (!children) return control;
  const place = className ? ` ${className}` : "";
  const line = (outer: string) => (
    <label className={(kind === "switch" ? "switch" : "check") + outer}>
      {control}
      <span>{children}</span>
    </label>
  );
  if (!hint && !error) return line(place);
  return (
    <div className={`check-block${place}`}>
      {line("")}
      {error && (
        <p id={`${id}-error`} className="field-error">
          {error}
        </p>
      )}
      {hint && (
        <p id={`${id}-hint`} className="field-hint">
          {hint}
        </p>
      )}
    </div>
  );
}

/** Yes or no, saved with the rest of the form. */
export const Checkbox = (p: Props) => <Choice kind="checkbox" {...p} />;

/** One of a few: give the group a shared `name` and a fieldset with a legend. */
export const Radio = (p: Props) => <Choice kind="radio" {...p} />;

/** On or off, at once: the thumb's place shows the state, not the colour alone. */
export const Switch = (p: Props) => <Choice kind="switch" {...p} />;
