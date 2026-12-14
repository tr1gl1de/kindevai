import { Fragment, useId, type ReactNode } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { DescriptionList } from "./DescriptionList";
import type { Column, RowDetails } from "./DataTable";
import { Icon } from "./Icon";
import { openIcon } from "./icons";
import type { ListMotion } from "./motion/useListMotion";

/** A value worth a place in the line of facts: not what a column renders for "nothing". */
const present = (x: ReactNode) => x !== null && x !== undefined && x !== false && x !== "";

/**
 * KIN-270: the rows of a DataTable that has no room for columns: the title, then the state and one line of facts, and
 * the row's actions at its end (Column.inList says what goes where). The other columns are on the record's own page;
 * for rows without one they open under the row, with the table's `details`.
 */
export function DataList<T>({ caption, columns, rows, rowKey, rowHref, rowId, details, open, onToggle, motion }: {
  caption: string;
  columns: Column<T>[];
  rows: T[];
  rowKey: (row: T) => string;
  rowHref?: (row: T) => string;
  rowId?: (row: T) => string;
  details?: RowDetails<T>;
  open: ReadonlySet<string>;
  onToggle: (key: string) => void;
  motion?: ListMotion;
}) {
  const { t } = useTranslation();
  const id = useId();
  const title = columns.find((c) => c.inList === "title") ?? columns.find((c) => !c.hideHeader && !c.inList);
  const at = (place: Column<T>["inList"]) => columns.filter((c) => c !== title && (c.inList ?? (c.hideHeader ? "actions" : undefined)) === place);
  const [lead, status, facts, below, actions, rest] = [at("lead"), at("status"), at("facts"), at("below"), at("actions"), rowHref ? [] : at(undefined)];
  // What opens under a row without a page: also the facts, as the line shows only those it has room for.
  const more = rest.length > 0 || (details && !rowHref) ? columns.filter((c) => facts.includes(c) || rest.includes(c)) : [];

  return (
    // The stylesheet takes the bullets away, and with them the list for VoiceOver: the role keeps it.
    // oxlint-disable-next-line jsx-a11y/no-redundant-roles
    <ul ref={motion?.ref} role="list" className="data-list" aria-label={caption}>
      {rows.map((row) => {
        const key = rowKey(row);
        const expanded = open.has(key);
        const [titleId, toggleId, detailsId] = [`${id}-t-${key}`, `${id}-b-${key}`, `${id}-d-${key}`];
        // Under a link text a title column renders something more, such as the key: the first fact here.
        const extra = title?.linkText && title.render(row);
        const line = facts.map((c) => ({ c, value: c.render(row) })).filter((x) => present(x.value));
        return (
          <li key={key} id={rowId?.(row)} className={rowHref ? "data-list-row linked-row" : "data-list-row"}>
            {lead.map((c) => (
              <Fragment key={c.key}>{c.render(row)}</Fragment>
            ))}
            <div className="data-list-main">
              <div className="data-list-title" id={titleId}>
                {title &&
                  (rowHref ? (
                    <Link className="row-link" to={rowHref(row)}>
                      {title.linkText ? title.linkText(row) : title.render(row)}
                    </Link>
                  ) : (
                    (title.linkText?.(row) ?? title.render(row))
                  ))}
              </div>
              {(status.length > 0 || line.length > 0 || present(extra)) && (
                <div className="data-list-line">
                  {status.map((c) => (
                    <div key={c.key} className="data-list-status">
                      <span className="visually-hidden">{c.header}: </span>
                      {c.render(row)}
                    </div>
                  ))}
                  <div className="data-list-facts muted">
                    {present(extra) && <div className="data-list-fact">{extra}</div>}
                    {line.map(({ c, value }) => (
                      <div key={c.key} className="data-list-fact">
                        <span className="visually-hidden">{c.header}: </span>
                        {value}
                      </div>
                    ))}
                  </div>
                </div>
              )}
              {below.map((c) => (
                <div key={c.key} className="data-list-below">
                  <span className="visually-hidden">{c.header}: </span>
                  {c.render(row)}
                </div>
              ))}
            </div>
            {actions.length > 0 && (
              <div className="data-list-actions">
                {actions.map((c) => (
                  <Fragment key={c.key}>{c.render(row)}</Fragment>
                ))}
              </div>
            )}
            {(details || rest.length > 0) && (
              <button
                type="button"
                id={toggleId}
                className="button ghost icon-button data-list-toggle"
                aria-expanded={expanded}
                aria-controls={expanded ? detailsId : undefined}
                aria-label={details ? `${details.label}: ${details.name(row)}` : t("ui.details")}
                aria-labelledby={details ? undefined : `${toggleId} ${titleId}`}
                onClick={() => onToggle(key)}
              >
                <Icon of={openIcon} className="details-chevron" size={16} />
              </button>
            )}
            {expanded && (details || rest.length > 0) && (
              <div id={detailsId} className="row-details">
                {more.length > 0 && <DescriptionList items={more.map((c) => ({ key: c.key, label: c.header, value: c.render(row) }))} />}
                {details?.render(row)}
              </div>
            )}
          </li>
        );
      })}
    </ul>
  );
}
