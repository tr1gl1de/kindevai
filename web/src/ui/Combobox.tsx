import { Command, CommandEmpty, CommandInput, CommandItem, CommandList, defaultFilter } from "cmdk";
import { useId, useState } from "react";
import { BareButton } from "./Button";
import { Field, type Measure } from "./Field";
import { Icon } from "./Icon";
import { openIcon } from "./icons";
import { Popover } from "./Popover";

/** Typing finds an option by its label and hint only: its value is an id the person never sees. */
const byWords = (_value: string, search: string, keywords?: string[]) => defaultFilter((keywords ?? []).join(" "), search);

export interface ComboboxOption<V extends string> {
  value: V;
  /** What the field shows once chosen, and what typing finds. */
  label: string;
  /** More about it on its line (a role, a state); typing finds it too. */
  hint?: string;
  disabled?: boolean;
}

/**
 * One of many, found by typing (KIN-434, the shadcn/ui Combobox: a non-modal Radix popover with a cmdk list, both MIT and
 * CSP-clean). The field is a button with role combobox, named by its label and described by its hint and error; it opens
 * a panel whose search moves through the options with the arrows; Enter or a click takes one, Escape keeps the value,
 * and both give the focus back to the field. For a few options a native ui/Select or a RadioGroup is simpler: a phone
 * shows its own picker for a <select>. Its code loads with the page that uses it, never with the first visit.
 */
export function ComboboxField<V extends string>({ label, hint, error, measure, id, options, value, onValueChange, placeholder, searchLabel, emptyText }: {
  label: string;
  hint?: string;
  error?: string;
  measure?: Measure;
  id?: string;
  options: readonly ComboboxOption<V>[];
  value: V | undefined;
  onValueChange: (value: V) => void;
  /** Shown in the field while nothing is chosen. */
  placeholder: string;
  /** The name and the placeholder of the search box. */
  searchLabel: string;
  /** Shown when no option matches what was typed. */
  emptyText: string;
}) {
  const [open, setOpen] = useState(false);
  const panel = useId();
  const chosen = options.find((o) => o.value === value);
  return (
    <Field {...{ label, hint, error, measure, id }} keepHint>
      {(c) => (
        <Popover
          label={label}
          open={open}
          onOpenChange={setOpen}
          className="combobox-panel"
          id={panel}
          trigger={
            <BareButton
              id={c.id}
              className="combobox-trigger"
              // ARIA 1.2 combobox whose popup is a dialog (Radix adds aria-haspopup="dialog"): the panel with the search.
              // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a <select> cannot hold a search; an <input> here would be typed into before the list opens
              role="combobox"
              aria-expanded={open}
              aria-controls={panel}
              aria-invalid={c.invalid || undefined}
              aria-describedby={c["aria-describedby"]}
            >
              <span className={chosen ? undefined : "combobox-placeholder"}>{chosen?.label ?? placeholder}</span>
              <Icon of={openIcon} size={16} />
            </BareButton>
          }
        >
          {/* cmdk names its search by the label of the Command. */}
          <Command label={searchLabel} vimBindings={false} defaultValue={value} loop filter={byWords}>
            <CommandInput className="combobox-search" placeholder={searchLabel} />
            <CommandList className="combobox-list">
              <CommandEmpty className="combobox-empty">{emptyText}</CommandEmpty>
              {options.map((o) => (
                <CommandItem key={o.value} value={o.value} keywords={[o.label, o.hint ?? ""]} disabled={o.disabled} className="combobox-option"
                  onSelect={() => {
                    onValueChange(o.value);
                    setOpen(false);
                  }}>
                  <span>{o.label}</span>
                  {o.hint && <span className="field-hint">{o.hint}</span>}
                </CommandItem>
              ))}
            </CommandList>
          </Command>
        </Popover>
      )}
    </Field>
  );
}
