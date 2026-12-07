import { useId, useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Skeleton } from "./Skeleton";
import { useMediaQuery } from "./useMediaQuery";

/** Below this width every row is a card (styles.css); keep the two in step. */
export const CARD_LAYOUT_QUERY = "(max-width: 767.98px)";

export interface Column<T> {
  key: string;
  header: string;
  render: (row: T) => ReactNode;
  /** Makes the column sortable by this value. */
  sortValue?: (row: T) => string | number;
  /** Header shown only to assistive technology (e.g. an actions column). */
  hideHeader?: boolean;
  className?: string;
  /** First column of a linked table: the link text, with `render` rendered under the link (e.g. a muted key). */
  linkText?: (row: T) => ReactNode;
}

export type SortDir = "asc" | "desc";

interface Props<T> {
  caption: string;
  /** The caption names the table for assistive technology; show it only where the page has no heading for it. */
  showCaption?: boolean;
  columns: Column<T>[];
  /** Undefined while loading. */
  rows: T[] | undefined;
  rowKey: (row: T) => string;
  /** Links the first column's content; the whole row becomes the link's click target. */
  rowHref?: (row: T) => string;
  rowId?: (row: T) => string;
  initialSort?: { key: string; dir: SortDir };
  loading?: ReactNode;
  /** Shown instead of the table, e.g. an ErrorState with retry. */
  error?: ReactNode;
  /** Shown instead of an empty table; without it an empty list renders the header only. */
  empty?: ReactNode;
  className?: string;
}

const compare = (a: string | number, b: string | number) =>
  typeof a === "number" && typeof b === "number" ? a - b : String(a).localeCompare(String(b), undefined, { numeric: true });

/**
 * A list of records (KIN-156): sortable headers (aria-sort), an optional row link, loading/error/empty slots, and
 * below 768 px every row becomes a card whose cells show their column label (data-label, drawn by the stylesheet).
 * There the header row is read only by screen readers and holds plain text, and a "Sort by" select sorts (KIN-163).
 * The card layout changes the display of table elements, which drops table semantics in some screen readers
 * (Safari/VoiceOver), so every table element states its role explicitly.
 * In a linked row only links, buttons, form controls and tooltips stay clickable above the stretched row link.
 */
export function DataTable<T>({
  caption,
  showCaption,
  columns,
  rows,
  rowKey,
  rowHref,
  rowId,
  initialSort,
  loading,
  error,
  empty,
  className,
}: Props<T>) {
  const { t } = useTranslation();
  const [sort, setSort] = useState(initialSort);
  const cards = useMediaQuery(CARD_LAYOUT_QUERY);
  const sorted = useMemo(() => {
    if (!rows || !sort) return rows;
    const col = columns.find((c) => c.key === sort.key);
    if (!col?.sortValue) return rows;
    const by = col.sortValue;
    const sign = sort.dir === "desc" ? -1 : 1;
    return [...rows].sort((a, b) => sign * compare(by(a), by(b))); // stable: ties keep the server order both ways
  }, [rows, columns, sort]);

  if (error) return <>{error}</>;
  if (!sorted) return <>{loading ?? <Skeleton variant="table" columns={columns.length} />}</>;
  if (sorted.length === 0 && empty) return <>{empty}</>;

  const content = (c: Column<T>, row: T, i: number) =>
    i === 0 && rowHref ? (
      <>
        <Link className="row-link" to={rowHref(row)}>
          {c.linkText ? c.linkText(row) : c.render(row)}
        </Link>
        {c.linkText && c.render(row)}
      </>
    ) : (
      c.render(row)
    );

  const toggle = (key: string) =>
    setSort((s) => (s?.key === key ? { key, dir: s.dir === "asc" ? "desc" : "asc" } : { key, dir: "asc" }));

  const sortable = columns.filter((c) => c.sortValue && !c.hideHeader);
  const sortSelect = cards && sortable.length > 0 && sorted.length > 1 && (
    <SortSelect columns={sortable} sort={sort} onChange={setSort} />
  );

  // Explicit roles below are not redundant: the phone card layout changes the display of these elements (KIN-163).
  // They restate the native roles (the linter takes row/columnheader for interactive ones), changing nothing else.
  /* oxlint-disable jsx-a11y/no-redundant-roles, jsx-a11y/no-interactive-element-to-noninteractive-role */
  return (
    <div className="table-wrap">
      {sortSelect}
      <table role="table" className={["data-table", className].filter(Boolean).join(" ")}>
        <caption className={showCaption ? "table-caption" : "visually-hidden"}>{caption}</caption>
        <thead role="rowgroup">
          <tr role="row">
            {columns.map((c) => {
              const dir = sort?.key === c.key ? sort.dir : undefined;
              return (
                <th
                  key={c.key}
                  role="columnheader"
                  scope="col"
                  className={c.className}
                  aria-sort={dir ? (dir === "asc" ? "ascending" : "descending") : undefined}
                >
                  {c.hideHeader ? (
                    <span className="visually-hidden">{c.header}</span>
                  ) : c.sortValue && !cards ? (
                    <button type="button" className="sort-button" onClick={() => toggle(c.key)}>
                      {c.header}
                      <span className="sort-icon" aria-hidden="true">
                        {dir === "asc" ? "▲" : dir === "desc" ? "▼" : "↕"}
                      </span>
                      {!dir && <span className="visually-hidden">{t("ui.sortable")}</span>}
                    </button>
                  ) : (
                    c.header
                  )}
                </th>
              );
            })}
          </tr>
        </thead>
        <tbody role="rowgroup">
          {sorted.map((row) => (
            <tr role="row" key={rowKey(row)} id={rowId?.(row)} className={rowHref ? "linked-row" : undefined}>
              {columns.map((c, i) => (
                <td role="cell" key={c.key} data-label={c.hideHeader ? undefined : c.header} className={c.className}>
                  {c.hideHeader ? (
                    content(c, row, i)
                  ) : (
                    // One box for the value, so the phone card layout keeps a label | value grid of two items.
                    <div className="cell-value">{content(c, row, i)}</div>
                  )}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
  /* oxlint-enable jsx-a11y/no-redundant-roles, jsx-a11y/no-interactive-element-to-noninteractive-role */
}

/** Sorting for the phone card layout, where the header row with its sort buttons is not shown. */
function SortSelect<T>({
  columns,
  sort,
  onChange,
}: {
  columns: Column<T>[];
  sort: { key: string; dir: SortDir } | undefined;
  onChange: (sort: { key: string; dir: SortDir } | undefined) => void;
}) {
  const { t } = useTranslation();
  const id = useId();
  const value = sort && columns.some((c) => c.key === sort.key) ? `${sort.key}:${sort.dir}` : "";
  return (
    <div className="table-sort">
      <label htmlFor={id}>{t("ui.sortBy")}</label>
      <select
        id={id}
        value={value}
        onChange={(e) => {
          const v = e.target.value;
          const at = v.lastIndexOf(":");
          onChange(v ? { key: v.slice(0, at), dir: v.slice(at + 1) as SortDir } : undefined);
        }}
      >
        <option value="">{t("ui.sortDefault")}</option>
        {columns.flatMap((c) =>
          (["asc", "desc"] as const).map((dir) => (
            <option key={`${c.key}:${dir}`} value={`${c.key}:${dir}`}>
              {t(dir === "asc" ? "ui.sortAscending" : "ui.sortDescending", { column: c.header })}
            </option>
          )),
        )}
      </select>
    </div>
  );
}
