import { Fragment, useId, useLayoutEffect, useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { DataList } from "./DataList";
import { DescriptionList } from "./DescriptionList";
import { Icon } from "./Icon";
import { openIcon } from "./icons";
import { Select } from "./Input";
import { Skeleton } from "./Skeleton";
import type { ListMotion } from "./motion/useListMotion";
import { useMediaQuery } from "./useMediaQuery";

/** Without a measured width (no ResizeObserver) the viewport decides: below 768 px the rows are a list. */
export const LIST_LAYOUT_QUERY = "(max-width: 767.98px)";
/** KIN-179: the container width below which columns give way to list rows: the phone layout's content width. */
export const DEFAULT_LIST_BELOW = 736;
/**
 * KIN-182: listBelow of a table whose low-priority columns drop out first (Column.hideBelow): it stays a table in the
 * column beside the context panel (1440 px), on a tablet (834 px) and at 1024 px; only phones get list rows.
 */
export const DENSE_LIST_BELOW = 600;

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
  /**
   * KIN-182 (never on the first column): a column of lower priority: the table's own width (px) below which it drops out of the table, so a narrow
   * column (beside the context panel, on a tablet) keeps a table of the columns that matter. It does not change list rows.
   */
  hideBelow?: number;
  /**
   * KIN-270: the column's place in a list row (a phone): "title" (the first column by default), "status" (a badge) and
   * "facts" on the line under it, short and few: those without room are not shown, "actions" at the row's end (the default with hideHeader), "lead"
   * before the title (a checkbox), "below" whole under all of that (a warning with its button). A column without a place is read on the record's page (rowHref) or opens under the row.
   */
  inList?: "title" | "status" | "facts" | "actions" | "lead" | "below";
}

export interface RowDetails<T> {
  label: string;
  /** Completes the toggle's accessible name ("Details: Signed in"). */
  name: (row: T) => string;
  render: (row: T) => ReactNode;
  /** KIN-276: columns that dropped out of the table (Column.hideBelow) open here first; for a `render` that does not tell them itself. */
  withDropped?: boolean;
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
  /**
   * KIN-179: the table's own width (px) below which its columns no longer fit and the rows become a list. The table
   * follows its container, not the viewport: next to the context panel a wide screen leaves it a narrow column.
   */
  listBelow?: number;
  /**
   * KIN-268: secondary facts of a row, behind a toggle at its end: a full-width line under the row.
   */
  details?: RowDetails<T>;
  /** KIN-272: rows slide to their places after the user's own change (ui/motion/useListMotion). */
  motion?: ListMotion;
}

/** The element's content width, following resizes; undefined until measured or without ResizeObserver (jsdom). */
function useWidth(el: HTMLElement | null): number | undefined {
  const [width, setWidth] = useState<number>();
  useLayoutEffect(() => {
    if (!el || typeof ResizeObserver === "undefined") return;
    const measured = el.clientWidth; // the observer's content width: the wrapper has no padding or border
    // Measuring layout before the first paint is what a layout effect is for: the table never flashes the wrong layout.
    // oxlint-disable-next-line react/set-state-in-effect
    if (measured > 0) setWidth(measured);
    const ro = new ResizeObserver((entries) => {
      const w = entries.at(-1)?.contentRect.width;
      if (w) setWidth(w);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return width;
}

/** The main column's text, for the title of a link the dense layout may cut with an ellipsis (KIN-182). */
function plainText<T>(c: Column<T>, row: T): string | undefined {
  const text = c.linkText ? c.linkText(row) : c.render(row);
  return typeof text === "string" ? text : undefined;
}

const compare = (a: string | number, b: string | number) =>
  typeof a === "number" && typeof b === "number" ? a - b : String(a).localeCompare(String(b), undefined, { numeric: true });

/**
 * A list of records (KIN-156): sortable headers (aria-sort), an optional row link, loading/error/empty slots, and
 * when the table is narrower than `listBelow` (KIN-179: its own width, not the viewport's) list rows instead of columns
 * (ui/DataList, KIN-270), where a "Sort by" select sorts (KIN-163).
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
  listBelow = DEFAULT_LIST_BELOW,
  details,
  motion,
}: Props<T>) {
  const { t } = useTranslation();
  const [chosenSort, setSort] = useState(initialSort);
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const id = useId();
  const [wrap, setWrap] = useState<HTMLDivElement | null>(null);
  const width = useWidth(wrap);
  const narrowViewport = useMediaQuery(LIST_LAYOUT_QUERY);
  const list = width === undefined ? narrowViewport : width < listBelow;
  // Without a measured width every column shows; a list sorts by any of them.
  // The first column (the row's link) never drops out.
  const shown =
    list || width === undefined ? columns : columns.filter((c, i) => i === 0 || c.hideBelow === undefined || width >= c.hideBelow);
  const dropped = details?.withDropped ? columns.filter((c) => !shown.includes(c) && !c.hideHeader) : [];
  // A sort by a column that dropped out is not applied: the table would be ordered by something it does not show.
  const sort = chosenSort && shown.some((c) => c.key === chosenSort.key) ? chosenSort : undefined;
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
        <Link className="row-link" to={rowHref(row)} title={c.className?.includes("cell-main") ? plainText(c, row) : undefined}>
          {c.linkText ? c.linkText(row) : c.render(row)}
        </Link>
        {c.linkText && c.render(row)}
      </>
    ) : (
      c.render(row)
    );

  const toggle = (key: string) =>
    setSort((s) => (s?.key === key ? { key, dir: s.dir === "asc" ? "desc" : "asc" } : { key, dir: "asc" }));

  const toggleDetails = (key: string) =>
    setOpen((s) => {
      const next = new Set(s);
      if (!next.delete(key)) next.add(key);
      return next;
    });

  const sortable = columns.filter((c) => c.sortValue && !c.hideHeader);
  const sortSelect = list && sortable.length > 0 && sorted.length > 1 && (
    <SortSelect columns={sortable} sort={sort} onChange={setSort} />
  );

  if (list) {
    return (
      <div ref={setWrap} className="table-wrap">
        {sortSelect}
        <DataList {...{ caption, columns, rowKey, rowHref, rowId, details, open, motion }} rows={sorted} onToggle={toggleDetails} />
      </div>
    );
  }
  return (
    <div ref={setWrap} className="table-wrap">
      <table className={["data-table", className].filter(Boolean).join(" ")}>
        <caption className={showCaption ? "table-caption" : "visually-hidden"}>{caption}</caption>
        <thead>
          <tr>
            {shown.map((c) => {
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
            {details && (
              <th scope="col">
                <span className="visually-hidden">{details.label}</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody ref={motion?.ref}>
          {sorted.map((row) => {
            const key = rowKey(row);
            const expanded = open.has(key);
            const detailsId = `${id}-${key}`;
            return (
              <Fragment key={key}>
                <tr id={rowId?.(row)} className={rowHref ? "linked-row" : undefined}>
                  {shown.map((c, i) => (
                    <td key={c.key} className={c.className}>
                      {/* One box for the value: what the main and clipped columns cut with an ellipsis. */}
                      {c.hideHeader ? content(c, row, i) : <div className="cell-value">{content(c, row, i)}</div>}
                    </td>
                  ))}
                  {details && (
                    <td className="cell-toggle">
                      <button type="button" className="details-toggle" aria-expanded={expanded} aria-controls={expanded ? detailsId : undefined} onClick={() => toggleDetails(key)}>
                        {details.label}
                        <span className="visually-hidden">: {details.name(row)}</span>
                        <Icon of={openIcon} className="details-chevron" size={16} />
                      </button>
                    </td>
                  )}
                </tr>
                {details && expanded && (
                  <tr className="details-row-line">
                    <td id={detailsId} colSpan={shown.length + 1}>
                      <div className="row-details">
                        {dropped.length > 0 && <DescriptionList items={dropped.map((c) => ({ key: c.key, label: c.header, value: c.render(row) }))} />}
                        {details.render(row)}
                      </div>
                    </td>
                  </tr>
                )}
              </Fragment>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** Sorting for list rows, which have no header row with sort buttons. */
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
      <Select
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
      </Select>
    </div>
  );
}
