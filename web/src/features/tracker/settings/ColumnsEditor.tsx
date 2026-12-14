import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { ColumnCategory } from "../../../api/types";
import { Button, IconButton } from "../../../ui/Button";
import { SelectField, TextField } from "../../../ui/Field";
import { CATEGORIES, columnName, MAX_COLUMNS, MAX_NAME, moved, type ColumnDraft } from "./model";
import { useCategoryName } from "./useCategoryName";

export interface ColumnErrors {
  name?: string;
  wip?: string;
}

const icon = (d: string) => (
  <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
    <path d={d} />
  </svg>
);
const UP = icon("m6 15 6-6 6 6");
const DOWN = icon("m6 9 6 6 6-6");
const BIN = icon("M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5");
const PLUS = icon("M12 5v14M5 12h14");

/**
 * The board's columns in order. Reordering is by buttons, so it works alike with a keyboard, a screen reader and on a
 * phone: focus stays with the moved column and the new place is announced. Nothing changes before the form is saved.
 */
export function ColumnsEditor({ columns, counts, errors, error, onChange, onFixed }: {
  columns: ColumnDraft[];
  /** Cards per saved column (live, not part of the draft). */
  counts: Record<string, number>;
  errors: Record<string, ColumnErrors>;
  error?: string;
  onChange: (columns: ColumnDraft[]) => void;
  onFixed: (uid: string) => void;
}) {
  const { t } = useTranslation();
  const categoryName = useCategoryName();
  const list = useRef<HTMLOListElement>(null);
  const added = useRef(0);
  const [said, setSaid] = useState("");
  // Where focus goes after the list changed: a control (data-focus) of the column with this uid.
  const [focus, setFocus] = useState<{ uid: string; to: ("up" | "down" | "name")[] }>();

  useEffect(() => {
    if (!focus) return;
    const row = [...(list.current?.children ?? [])].find((li) => (li as HTMLElement).dataset.uid === focus.uid);
    for (const to of focus.to) {
      const el = row?.querySelector<HTMLElement>(to === "name" ? "input" : `[data-move="${to}"]:not(:disabled)`);
      if (el) {
        el.focus();
        return;
      }
    }
  }, [focus]);

  const shown = (c: ColumnDraft) => columnName(c, categoryName).trim() || t("trackerSettings.unnamed");
  const patch = (c: ColumnDraft, p: Partial<ColumnDraft>) => {
    onChange(columns.map((x) => (x.uid === c.uid ? { ...x, ...p } : x)));
    onFixed(c.uid);
  };
  const move = (c: ColumnDraft, from: number, dir: "up" | "down") => {
    const to = from + (dir === "up" ? -1 : 1);
    onChange(moved(columns, from, to));
    setSaid(t("trackerSettings.moved", { name: shown(c), n: to + 1, total: columns.length }));
    setFocus({ uid: c.uid, to: [dir, dir === "up" ? "down" : "up"] });
  };
  const remove = (c: ColumnDraft, at: number) => {
    const next = columns.filter((x) => x.uid !== c.uid);
    onChange(next);
    onFixed(c.uid);
    setSaid(t("trackerSettings.deleted", { name: shown(c) }));
    const neighbour = next[Math.min(at, next.length - 1)];
    if (neighbour) setFocus({ uid: neighbour.uid, to: ["name"] });
  };
  const add = () => {
    const uid = `new-${++added.current}`;
    onChange([...columns, { uid, name: "", category: "todo", wip: "" }]);
    setFocus({ uid, to: ["name"] });
  };

  return (
    <fieldset className="tracker-fieldset">
      <legend>{t("trackerSettings.columnsTitle")}</legend>
      <p className="muted">{t("trackerSettings.columnsHint")}</p>
      {error && (
        <p className="field-error tracker-columns-error" role="alert" tabIndex={-1}>
          {error}
        </p>
      )}
      <ol className="tracker-columns" ref={list}>
        {columns.map((c, i) => {
          const name = shown(c);
          const count = c.id ? (counts[c.id] ?? 0) : 0;
          const e = errors[c.uid] ?? {};
          return (
            <li key={c.uid} data-uid={c.uid} className="tracker-column" aria-label={t("trackerSettings.columnLabel", { n: i + 1, name })}>
              <TextField
                label={t("trackerSettings.name")}
                measure="full"
                error={e.name}
                maxLength={MAX_NAME}
                autoComplete="off"
                value={columnName(c, categoryName)}
                onChange={(ev) => patch(c, { name: ev.target.value })}
              />
              <SelectField
                label={t("trackerSettings.category")}
                measure="full"
                value={c.category}
                // The name stays as shown: a default name does not change with the category.
                onChange={(ev) => patch(c, { name: columnName(c, categoryName), category: ev.target.value as ColumnCategory })}
              >
                {CATEGORIES.map((x) => (
                  <option key={x} value={x}>
                    {categoryName(x)}
                  </option>
                ))}
              </SelectField>
              <TextField
                label={t("trackerSettings.wip")}
                measure="full"
                error={e.wip}
                inputMode="numeric"
                autoComplete="off"
                placeholder="—"
                value={c.wip}
                onChange={(ev) => patch(c, { wip: ev.target.value })}
              />
              <div className="tracker-column-side">
                <span className="muted tracker-column-count">
                  {c.id ? t("trackerSettings.cards", { count }) : t("trackerSettings.newColumn")}
                </span>
                <IconButton data-move="up" label={t("trackerSettings.moveUp", { name })} icon={UP} disabled={i === 0} onClick={() => move(c, i, "up")} />
                <IconButton
                  data-move="down"
                  label={t("trackerSettings.moveDown", { name })}
                  icon={DOWN}
                  disabled={i === columns.length - 1}
                  onClick={() => move(c, i, "down")}
                />
                <IconButton label={t("trackerSettings.delete", { name })} icon={BIN} disabled={count > 0} onClick={() => remove(c, i)} />
              </div>
            </li>
          );
        })}
      </ol>
      <p className="visually-hidden" aria-live="polite">
        {said}
      </p>
      <div className="tracker-add">
        <Button icon={PLUS} onClick={add} disabled={columns.length >= MAX_COLUMNS}>
          {t("trackerSettings.add")}
        </Button>
        {columns.length >= MAX_COLUMNS && <span className="muted">{t("trackerSettings.tooMany", { max: MAX_COLUMNS })}</span>}
      </div>
    </fieldset>
  );
}
