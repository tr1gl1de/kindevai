import { useId, type ReactNode, type Ref } from "react";
import { Checkbox, Radio } from "../../ui/Choice";

export interface Choice {
  id: string;
  title: string;
  /** More about it, read with the title. */
  note?: ReactNode;
  disabled?: boolean;
}

/**
 * A list to choose from, one (radio) or several (checkbox) at a time, that scrolls in its own frame when it is long
 * (KIN-322). What cannot be chosen stays in the list and says why in its note.
 */
export function ChoiceList({ label, kind, choices, selected, error, ref, onChange }: {
  label: string;
  kind: "radio" | "checkbox";
  choices: Choice[];
  selected: readonly string[];
  error?: string;
  /** Takes the focus after a failed save (ui/form). */
  ref?: Ref<HTMLFieldSetElement>;
  onChange: (id: string, on: boolean) => void;
}) {
  const id = useId();
  const Line = kind === "radio" ? Radio : Checkbox;
  return (
    <fieldset ref={ref} tabIndex={-1} className="choice-list" aria-describedby={error ? `${id}-error` : undefined}>
      <legend>{label}</legend>
      <div className="choice-list-items">
        {choices.map((c) => (
          <Line key={c.id} name={id} checked={selected.includes(c.id)} disabled={c.disabled} onChange={(e) => onChange(c.id, e.target.checked)}>
            {c.title} {c.note && <span className="muted small">{c.note}</span>}
          </Line>
        ))}
      </div>
      {error && (
        <p id={`${id}-error`} className="field-error" role="alert">
          {error}
        </p>
      )}
    </fieldset>
  );
}
