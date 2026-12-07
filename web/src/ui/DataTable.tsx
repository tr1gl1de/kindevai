import { useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Skeleton } from "./Skeleton";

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
 * below 768 px every row becomes a card whose cells show their column label (data-label, drawn by the stylesheet) and
 * the header row is hidden (its sort buttons leave the Tab order).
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

  return (
    <div className="table-wrap">
      <table className={["data-table", className].filter(Boolean).join(" ")}>
        <caption className={showCaption ? "table-caption" : "visually-hidden"}>{caption}</caption>
        <thead>
          <tr>
            {columns.map((c) => {
              const dir = sort?.key === c.key ? sort.dir : undefined;
              return (
                <th
                  key={c.key}
                  scope="col"
                  className={c.className}
                  aria-sort={dir ? (dir === "asc" ? "ascending" : "descending") : undefined}
                >
                  {c.hideHeader ? (
                    <span className="visually-hidden">{c.header}</span>
                  ) : c.sortValue ? (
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
        <tbody>
          {sorted.map((row) => (
            <tr key={rowKey(row)} id={rowId?.(row)} className={rowHref ? "linked-row" : undefined}>
              {columns.map((c, i) => (
                <td key={c.key} data-label={c.hideHeader ? undefined : c.header} className={c.className}>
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
}
