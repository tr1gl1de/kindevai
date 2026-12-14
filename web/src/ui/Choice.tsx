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
      /** Like a hint, but inside the line, so it takes the press too: an option that is a card or a paragraph. */
      note?: ReactNode;
      error?: ReactNode;
    }
  // The box alone, named for screen readers: no room for a hint or an error.
  | { children?: undefined; "aria-label": string; hint?: undefined; note?: undefined; error?: undefined }
);

function Choice({ kind, canFail, children, hint, note, error, busy, className, onChange, onClick, "aria-describedby": more, ...input }: Props & { kind: "checkbox" | "radio" | "switch"; canFail: boolean }) {
  const id = useId();
  const control = (
    <input
      type={kind === "radio" ? "radio" : "checkbox"}
      role={kind === "switch" ? "switch" : undefined}
      aria-invalid={error ? true : undefined}
      aria-labelledby={note ? `${id}-name` : undefined}
      aria-disabled={busy || undefined}
      aria-describedby={[error && `${id}-error`, note && `${id}-note`, hint && `${id}-hint`, more].filter(Boolean).join(" ") || undefined}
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
      {note ? (
        <span>
          <span id={`${id}-name`}>{children}</span>
          <span id={`${id}-note`} className="field-hint">
            {note}
          </span>
        </span>
      ) : (
        <span>{children}</span>
      )}
    </label>
  );
  // A control that can fail keeps its block while it is right: another wrapper would be a new input, without the focus.
  if (!hint && !canFail) return line(place);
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
export const Checkbox = (p: Props) => <Choice kind="checkbox" canFail={"error" in p} {...p} />;

/** One of a few: give the group a shared `name` and a fieldset with a legend. */
export const Radio = (p: Props) => <Choice kind="radio" canFail={"error" in p} {...p} />;

/** On or off, at once: the thumb's place shows the state, not the colour alone. */
export const Switch = (p: Props) => <Choice kind="switch" canFail={"error" in p} {...p} />;
