import { useEffect, useId, useRef, useState, type InputHTMLAttributes, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { Checkbox } from "./Choice";
import { Dialog } from "./Dialog";
import { TextField, type TextType } from "./Field";
import { Icon } from "./Icon";
import { filterIcon } from "./icons";
import { useMediaQuery } from "./useMediaQuery";
import { useWidth } from "./useWidth";

/**
 * The filters of a list (KIN-270): one line of fields that take effect at once, so there is no "Apply". On a phone the
 * line keeps `lead` and a "Filters" button with the number of those set; the fields open in a sheet over the list.
 * Keep the values in the URL (ui/useUrlParams), so that a filtered list can be shared and survives a reload.
 */
export function FilterBar({ label, lead, active = 0, onClear, named, collapseBelow, children }: {
  /** What is filtered: "Filter tasks". */
  label: string;
  /** Always in view: the one filter used most (a Segmented, the search). */
  lead?: ReactNode;
  /** How many of `children` are set. */
  active?: number;
  /** Clears every filter; offered while one is set. */
  onClear?: () => void;
  /** The set filters in words ("Actor: carol"), written under the button where the fields are not in view (KIN-634). */
  named?: string[];
  /**
   * The width under which the line itself is too short for the fields (a narrow pane): as on a phone (KIN-586). In px,
   * or in rem where the fields' own room is, so that larger text collapses the line sooner (KIN-634).
   */
  collapseBelow?: number | `${number}rem`;
  /** SelectField, FilterText, FilterCheck. */
  children?: ReactNode;
}) {
  const { t } = useTranslation();
  const [bar, setBar] = useState<HTMLFormElement | null>(null);
  const width = useWidth(collapseBelow === undefined ? null : bar);
  const least = typeof collapseBelow === "string" ? parseFloat(collapseBelow) * (parseFloat(getComputedStyle(document.documentElement).fontSize) || 16) : collapseBelow;
  const namesId = useId();
  const narrowWindow = useMediaQuery("(max-width: 767.98px)");
  const phone = narrowWindow || (width !== undefined && least !== undefined && width < least);
  const [open, setOpen] = useState(false);
  // The sheet goes with the narrow line (a widened window, a turned tablet): it must not reopen by itself later (KIN-634).
  if (open && !phone) setOpen(false);
  const clear = active > 0 && onClear && (
    <Button
      variant="ghost"
      onClick={(e) => {
        // The button goes away with the last filter: the focus stays with the fields.
        e.currentTarget.closest("dialog, form")?.querySelector<HTMLElement>("input, select")?.focus();
        onClear();
      }}
    >
      {t("ui.clearFilters")}
    </Button>
  );
  const close = () => {
    (document.activeElement as HTMLElement | null)?.blur(); // a FilterText still waiting applies now
    setOpen(false);
  };
  return (
    <form ref={setBar} aria-label={label} className="filter-bar" onSubmit={(e) => e.preventDefault()}>
      {lead}
      {children && !phone && (
        <>
          {children}
          {clear}
        </>
      )}
      {children && phone && (
        <Button icon={<Icon of={filterIcon} />} aria-haspopup="dialog" aria-describedby={named?.length ? namesId : undefined} onClick={() => setOpen(true)}>
          {active > 0 ? t("ui.filtersSet", { count: active }) : t("ui.filters")}
        </Button>
      )}
      {children && phone && named && named.length > 0 && (
        <p id={namesId} className="filter-named muted" title={named.join(" · ")}>
          {named.join(" · ")}
        </p>
      )}
      {phone && open && (
        <Dialog
          title={label}
          onClose={close}
          footer={
            <>
              {clear}
              <Button variant="primary" onClick={close}>
                {t("ui.showResults")}
              </Button>
            </>
          }
        >
          <div className="filter-sheet">{children}</div>
        </Dialog>
      )}
    </form>
  );
}

/** Typing waits for a pause, so a filter is not applied on every key. */
const PAUSE_MS = 300;

/**
 * A typed filter: text or a date (KIN-270). It applies after a pause, on Enter and when the field is left, and follows
 * `value` when that changes elsewhere (the Back button, "Clear filters").
 */
export function FilterText({ value, onChange, ...field }: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  hint?: string;
  error?: string;
  type?: TextType;
} & Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "value" | "onChange" | "onBlur" | "onKeyDown">) {
  const [draft, setDraft] = useState(value);
  const [seen, setSeen] = useState(value);
  const [sent, setSent] = useState(value);
  const timer = useRef<number | undefined>(undefined);
  if (value !== seen) {
    setSeen(value);
    // What this field sent comes back later, when more may be typed: only another value replaces the text.
    if (value !== sent) {
      setSent(value);
      setDraft(value);
    }
  }
  // Not applied on the way out: the address may already be another page's.
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const apply = (text: string) => {
    window.clearTimeout(timer.current);
    timer.current = undefined;
    setSent(text.trim());
    onChange(text.trim());
  };
  return (
    <TextField
      measure="short"
      autoComplete="off"
      {...field}
      value={draft}
      onChange={(e) => {
        const text = e.target.value;
        setDraft(text);
        window.clearTimeout(timer.current);
        timer.current = window.setTimeout(() => apply(text), PAUSE_MS);
      }}
      onBlur={() => timer.current !== undefined && apply(draft)}
      onKeyDown={(e) => e.key === "Enter" && apply(draft)}
    />
  );
}

/** The two dates of a period: one line holds both or neither (KIN-632). */
export const FilterRange = ({ children }: { children: ReactNode }) => <div className="filter-range">{children}</div>;

/** A yes/no filter. */
export function FilterCheck({ label, checked, onChange }: { label: string; checked: boolean; onChange: (checked: boolean) => void }) {
  return (
    <Checkbox checked={checked} onCheckedChange={(on) => onChange(on)}>
      {label}
    </Checkbox>
  );
}
