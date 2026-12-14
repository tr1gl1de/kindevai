import { useId, type ReactNode } from "react";

/** A choice of one from a few, all in view, that takes effect at once (KIN-270): a radio group drawn as pills. */
export function Segmented<V extends string | number | boolean>({ label, options, value, onChange, describedBy }: {
  label: string;
  options: readonly { value: V; label: ReactNode; disabled?: boolean }[];
  value: V;
  onChange: (value: V) => void;
  /** The id of the text that explains the choice. */
  describedBy?: string;
}) {
  const name = useId();
  return (
    <fieldset className="segmented" aria-describedby={describedBy}>
      <legend>{label}</legend>
      {options.map((o) => (
        <label key={String(o.value)}>
          <input type="radio" name={name} checked={o.value === value} disabled={o.disabled} onChange={() => onChange(o.value)} />
          {o.label}
        </label>
      ))}
    </fieldset>
  );
}
