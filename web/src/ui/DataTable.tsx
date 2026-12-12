import { Fragment, useId, useLayoutEffect, useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Skeleton } from "./Skeleton";
import { useMediaQuery } from "./useMediaQuery";

/** Without a measured width (no ResizeObserver) the viewport decides: below 768 px every row is a card. */
export const CARD_LAYOUT_QUERY = "(max-width: 767.98px)";
/** KIN-179: the default container width below which rows become cards: the phone layout's content width. */
export const DEFAULT_CARDS_BELOW = 736;
/**
 * KIN-182: cardsBelow of a list whose low-priority columns drop out first (Column.hideBelow): it stays a table in the
 * column beside the context panel (1440 px), on a tablet (834 px) and at 1024 px; only phones get cards.
 */
export const LIST_CARDS_BELOW = 600;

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
   * column (beside the context panel, on a tablet) keeps a table of the columns that matter. Cards show every column.
   */
  hideBelow?: number;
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
   * KIN-179: the table's own width (px) below which its columns no longer fit and every row becomes a card. The table
   * follows its container, not the viewport: next to the context panel a wide screen leaves it a narrow column.
   */
  cardsBelow?: number;
  /**
   * KIN-268: secondary facts of a row, behind a toggle at its end: a full-width line under the row (in a card, its last
   * field). `name` completes the toggle's accessible name ("Details: Signed in").
   */
  details?: { label: string; name: (row: T) => string; render: (row: T) => ReactNode };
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
 * when the table is narrower than `cardsBelow` (KIN-179: its own width, not the viewport's) every row becomes a card whose cells show their column label (data-label, drawn by the stylesheet).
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
  cardsBelow = DEFAULT_CARDS_BELOW,
  details,
}: Props<T>) {
  const { t } = useTranslation();
  const [chosenSort, setSort] = useState(initialSort);
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const id = useId();
  const [wrap, setWrap] = useState<HTMLDivElement | null>(null);
  const width = useWidth(wrap);
  const narrowViewport = useMediaQuery(CARD_LAYOUT_QUERY);
  const cards = width === undefined ? narrowViewport : width < cardsBelow;
  // Without a measured width every column shows; cards always show every field.
  // The first column (the row's link) never drops out.
  const shown =
    cards || width === undefined ? columns : columns.filter((c, i) => i === 0 || c.hideBelow === undefined || width >= c.hideBelow);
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
  const sortSelect = cards && sortable.length > 0 && sorted.length > 1 && (
    <SortSelect columns={sortable} sort={sort} onChange={setSort} />
  );

  // Explicit roles below are not redundant: the phone card layout changes the display of these elements (KIN-163).
  // They restate the native roles (the linter takes row/columnheader for interactive ones), changing nothing else.
  /* oxlint-disable jsx-a11y/no-redundant-roles, jsx-a11y/no-interactive-element-to-noninteractive-role */
  return (
    <div ref={setWrap} className={cards ? "table-wrap table-cards" : "table-wrap"}>
      {sortSelect}
      <table role="table" className={["data-table", className].filter(Boolean).join(" ")}>
        <caption className={showCaption ? "table-caption" : "visually-hidden"}>{caption}</caption>
        <thead role="rowgroup">
          <tr role="row">
            {shown.map((c) => {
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
            {details && (
              <th role="columnheader" scope="col">
                <span className="visually-hidden">{details.label}</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody role="rowgroup">
          {sorted.map((row) => {
            const key = rowKey(row);
            const expanded = open.has(key);
            const detailsId = `${id}-${key}`;
            return (
              <Fragment key={key}>
                <tr role="row" id={rowId?.(row)} className={rowHref ? "linked-row" : undefined}>
                  {shown.map((c, i) => (
                    <td role="cell" key={c.key} data-label={c.hideHeader ? undefined : c.header} className={c.className}>
                      {c.hideHeader ? (
                        content(c, row, i)
                      ) : (
                        // One box for the value, so the phone card layout keeps a label | value grid of two items.
                        <div className="cell-value">{content(c, row, i)}</div>
                      )}
                    </td>
                  ))}
                  {details && (
                    <td role="cell" className="cell-toggle">
                      <button type="button" className="details-toggle" aria-expanded={expanded} aria-controls={expanded ? detailsId : undefined} onClick={() => toggleDetails(key)}>
                        {details.label}
                        <span className="visually-hidden">: {details.name(row)}</span>
                        <svg className="details-chevron" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
                          <path d="m6 9 6 6 6-6" />
                        </svg>
                      </button>
                      {cards && expanded && <div id={detailsId} className="row-details">{details.render(row)}</div>}
                    </td>
                  )}
                </tr>
                {details && !cards && expanded && (
                  <tr role="row" className="details-row-line">
                    <td role="cell" id={detailsId} colSpan={shown.length + 1}>
                      <div className="row-details">{details.render(row)}</div>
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
