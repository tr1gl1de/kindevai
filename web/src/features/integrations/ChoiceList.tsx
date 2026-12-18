import { useId, type ReactNode, type Ref } from "react";
import { Checkbox, Radio, RadioGroup } from "../../ui/Choice";
import { FieldGroup } from "../../ui/FieldGroup";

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
  const items = choices.map((c) => {
    const text = <>{c.title} {c.note && <span className="muted small">{c.note}</span>}</>;
    return kind === "radio" ? (
      <Radio key={c.id} value={c.id} disabled={c.disabled}>
        {text}
      </Radio>
    ) : (
      <Checkbox key={c.id} name={id} checked={selected.includes(c.id)} disabled={c.disabled} onCheckedChange={(on) => onChange(c.id, on)}>
        {text}
      </Checkbox>
    );
  });
  const list = <div className="choice-list-items">{items}</div>;
  return kind === "radio" ? (
    <RadioGroup ref={ref} legend={label} error={error} name={id} value={selected[0]} onValueChange={(v) => onChange(v, true)}>
      {list}
    </RadioGroup>
  ) : (
    <FieldGroup ref={ref} legend={label} error={error}>
      {list}
    </FieldGroup>
  );
}
