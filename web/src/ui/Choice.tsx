import * as RadixCheckbox from "@radix-ui/react-checkbox";
import * as RadixRadio from "@radix-ui/react-radio-group";
import * as RadixSwitch from "@radix-ui/react-switch";
import { createContext, use, useId, type MouseEvent, type ReactNode, type Ref } from "react";
import { Icon } from "./Icon";
import { doneIcon } from "./icons";
import { FieldError } from "./FieldError";

// KIN-434: the boxes run on Radix primitives (MIT, the shadcn/ui pattern) restyled with our tokens (styles/controls.css). Each
// is a <button> with role checkbox, switch or radio; inside a form Radix adds a hidden input, so a form still submits it.
// None of them inserts a <style> element, which the CSP would refuse (KIN-432). They load with the pages that use them,
// never with the first visit (vite.config.ts, the "ui" chunk).

type Common = {
  id?: string;
  name?: string;
  /** Sent with the form while it is checked. */
  value?: string;
  disabled?: boolean;
  required?: boolean;
  /** Its change is being saved: presses do nothing, and unlike a disabled control it keeps the focus. */
  busy?: boolean;
  /** For the place in a layout only. */
  className?: string;
  "aria-describedby"?: string;
  "aria-labelledby"?: string;
  /** The gallery only: draws a state such as focus-visible (gallery/states.ts). */
  "data-show"?: string;
  ref?: Ref<HTMLButtonElement>;
} & (
  | {
      /** The visible name; the whole line takes the press. */
      children: ReactNode;
      /** Under the text; read as the description, not as a part of the name. */
      hint?: ReactNode;
      /** Like a hint, but inside the line, so it takes the press too: an option that is a card or a paragraph. */
      note?: ReactNode;
      error?: ReactNode;
      "aria-label"?: undefined;
    }
  // The box alone, named for screen readers: no room for a hint or an error.
  | { children?: undefined; "aria-label": string; hint?: undefined; note?: undefined; error?: undefined }
);

type Toggle = Common & {
  checked?: boolean;
  defaultChecked?: boolean;
  /** The new state after a press, Space, or a click on the line. */
  onCheckedChange?: (checked: boolean) => void;
};

type Wiring = { "aria-invalid"?: true; "aria-labelledby"?: string; "aria-describedby"?: string; "aria-disabled"?: true; onClick?: (e: MouseEvent) => void };

/** The wiring of a box (its ids, state and the press it ignores while busy) and the line around it: name, note, hint, error. */
function useLine(kind: "check" | "switch", props: Common): [Wiring, (box: ReactNode) => ReactNode] {
  const id = useId();
  const { children, hint, note, error, busy, className, "aria-describedby": more, "aria-labelledby": labelledBy } = props;
  const canFail = "error" in props;
  const wiring: Wiring = {
    "aria-invalid": error ? true : undefined,
    "aria-labelledby": note ? `${id}-name` : labelledBy,
    "aria-disabled": busy || undefined,
    "aria-describedby": [error && `${id}-error`, note && `${id}-note`, hint && `${id}-hint`, more].filter(Boolean).join(" ") || undefined,
    // Radix toggles in its own click handler unless this one prevented it.
    onClick: busy ? (e) => e.preventDefault() : undefined,
  };
  const wrap = (box: ReactNode) => {
    if (children === undefined) return box;
    const place = className ? ` ${className}` : "";
    const line = (outer: string) => (
      <label className={kind + outer}>
        {box}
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
    // A control that can fail keeps its block while it is right: another wrapper would be a new box, without the focus.
    if (!hint && !canFail) return line(place);
    return (
      <div className={`check-block${place}`}>
        {line("")}
        {error && (
          <FieldError id={`${id}-error`}>
            {error}
          </FieldError>
        )}
        {hint && (
          <p id={`${id}-hint`} className="field-hint">
            {hint}
          </p>
        )}
      </div>
    );
  };
  return [wiring, wrap];
}

const boxProps = ({ id, name, value, disabled, required, ref, ...p }: Common) => ({ id, name, value, disabled, required, ref, "aria-label": p["aria-label"], "data-show": p["data-show"] });

/** Yes or no, saved with the rest of the form. */
export function Checkbox(p: Toggle) {
  const [wiring, wrap] = useLine("check", p);
  return wrap(
    <RadixCheckbox.Root {...boxProps(p)} {...wiring} className="checkbox" checked={p.checked} defaultChecked={p.defaultChecked}
      onCheckedChange={p.busy ? undefined : (c) => p.onCheckedChange?.(c === true)}>
      <RadixCheckbox.Indicator className="checkbox-mark">
        <Icon of={doneIcon} size={16} />
      </RadixCheckbox.Indicator>
    </RadixCheckbox.Root>,
  );
}

/** On or off, at once: the thumb's place shows the state, not the colour alone. */
export function Switch(p: Toggle) {
  const [wiring, wrap] = useLine("switch", p);
  return wrap(
    <RadixSwitch.Root {...boxProps(p)} {...wiring} className="switch-track" checked={p.checked} defaultChecked={p.defaultChecked}
      onCheckedChange={p.busy ? undefined : p.onCheckedChange}>
      <RadixSwitch.Thumb className="switch-thumb" />
    </RadixSwitch.Root>,
  );
}

/** Set by RadioGroup: a Radio without it would fail deep inside Radix with a name of Radix's. */
const InRadioGroup = createContext(false);

/**
 * One of a few (KIN-434, Radix radio group): the question as a legend, its hint and error, then the Radio options. Tab
 * reaches the chosen option, the arrow keys move and choose (WAI-ARIA APG radio group). `ref` takes the focus after a
 * failed save (ui/form). Values are strings; the owner maps them back.
 */
export function RadioGroup<V extends string>({ legend, hideLegend, hint, error, layout, className, name, value, onValueChange, disabled, required, ref, children }: {
  legend: ReactNode;
  /** The legend is for screen readers: a heading right above says the same. */
  hideLegend?: boolean;
  hint?: ReactNode;
  error?: ReactNode;
  /** "row": short choices side by side; "spaced": cards and choices with hints, apart from each other. */
  layout?: "row" | "spaced";
  /** For the place in a layout only. */
  className?: string;
  name?: string;
  value: V | undefined;
  onValueChange: (value: V) => void;
  disabled?: boolean;
  required?: boolean;
  ref?: Ref<HTMLFieldSetElement>;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <InRadioGroup value>
      <RadixRadio.Root asChild name={name} value={value ?? ""} onValueChange={(v) => onValueChange(v as V)} disabled={disabled} required={required}>
        <fieldset
          // No tabIndex of ours: Radix makes the group one Tab stop that hands the focus to the chosen option, which is where
          // the focus after a failed save goes too (WAI: the first wrong field).
          ref={ref}
          className={["field-group", layout && `field-group-${layout}`, className].filter(Boolean).join(" ")}
          aria-labelledby={`${id}-legend`}
          aria-invalid={error ? true : undefined}
          aria-describedby={[error && `${id}-error`, hint && `${id}-hint`].filter(Boolean).join(" ") || undefined}
        >
          <legend id={`${id}-legend`} className={hideLegend ? "visually-hidden" : undefined}>
            {legend}
          </legend>
          {/* No role="alert": the group's description reads it already, like ui/Field (a form's summary is the alert). */}
          {error && (
            <FieldError id={`${id}-error`}>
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
      </RadixRadio.Root>
    </InRadioGroup>
  );
}

/**
 * An option of a RadioGroup; `value` is what the group gets when it is chosen. Only inside a RadioGroup, which holds the
 * value and the keyboard: alone it throws at render. A yes/no without a group is a Checkbox or a Switch.
 */
export function Radio(p: Common & { value: string }) {
  if (!use(InRadioGroup)) throw new Error("ui/Radio must be inside a ui/RadioGroup, which holds its value (KIN-434)");
  const [wiring, wrap] = useLine("check", p);
  return wrap(
    <RadixRadio.Item {...boxProps(p)} {...wiring} value={p.value} className="radio">
      <RadixRadio.Indicator className="radio-dot" />
    </RadixRadio.Item>,
  );
}
