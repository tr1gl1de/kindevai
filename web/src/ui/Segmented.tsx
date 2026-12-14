import { useId, type ReactNode, type Ref } from "react";

/** A choice of one from a few, all in view, that takes effect at once (KIN-270): a radio group drawn as pills. */
export function Segmented<V extends string | number | boolean>({ label, hideLegend, options, value, onChange, describedBy, dotless, className, ref }: {
  label: string;
  /** The legend is for screen readers: a title right beside it says the same. */
  hideLegend?: boolean;
  options: readonly { value: V; label: ReactNode; disabled?: boolean }[];
  value: V;
  onChange: (value: V) => void;
  /** The id of the text that explains the choice. */
  describedBy?: string;
  /** Without the radio dots, for a row that scrolls. */
  dotless?: boolean;
  /** For the place in a layout only. */
  className?: string;
  ref?: Ref<HTMLFieldSetElement>;
}) {
  const name = useId();
  return (
    <fieldset ref={ref} className={className ? `segmented ${className}` : "segmented"} aria-describedby={describedBy}>
      <legend className={hideLegend ? "visually-hidden" : undefined}>{label}</legend>
      {options.map((o) => (
        <label key={String(o.value)}>
          <input type="radio" className={dotless ? "visually-hidden" : undefined} name={name} checked={o.value === value} disabled={o.disabled} onChange={() => onChange(o.value)} />
          {o.label}
        </label>
      ))}
    </fieldset>
  );
}
