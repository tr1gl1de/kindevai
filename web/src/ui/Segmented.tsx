import { useId, type ReactNode, type Ref } from "react";

/** A choice of one from a few, all in view, that takes effect at once (KIN-270): a radio group drawn as one track (KIN-567). */
export function Segmented<V extends string | number | boolean>({ label, hideLegend, options, value, onChange, describedBy, className, fill, ref, onUnavailable }: {
  label: string;
  /** The legend is for screen readers: a title right beside it says the same. */
  hideLegend?: boolean;
  options: readonly { value: V; label: ReactNode; disabled?: boolean; /** Why it cannot be chosen now: it can be reached and says so (KIN-422). */ unavailable?: string }[];
  value: V;
  onChange: (value: V) => void;
  /** A place that is `unavailable` was pressed: the screen shows its reason. */
  onUnavailable?: (value: V) => void;
  /** The id of the text that explains the choice. */
  describedBy?: string;
  /** Spans its place in one row, with tight places: three words fit a narrow phone (KIN-422). */
  fill?: boolean;
  /** For the place in a layout only. */
  className?: string;
  ref?: Ref<HTMLFieldSetElement>;
}) {
  const name = useId();
  return (
    <fieldset ref={ref} className={["segmented", fill && "segmented-fill", className].filter(Boolean).join(" ")} aria-describedby={describedBy}>
      <legend className={hideLegend ? "visually-hidden" : undefined}>{label}</legend>
      <div className="segments">
        {options.map((o) => (
          <label key={String(o.value)}>
            <input type="radio" name={name} checked={o.value === value} disabled={o.disabled} aria-disabled={o.unavailable ? true : undefined}
              aria-describedby={o.unavailable ? `${name}-${String(o.value)}` : undefined}
              onChange={() => (o.unavailable ? onUnavailable?.(o.value) : onChange(o.value))} />
            {o.label}
            {o.unavailable && <span id={`${name}-${String(o.value)}`} hidden>{o.unavailable}</span>}
          </label>
        ))}
      </div>
    </fieldset>
  );
}
