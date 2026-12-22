import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Figure } from "./Figure";
import { Icon } from "./Icon";
import { trendFlatIcon, trendUpIcon } from "./icons";

/** A short change ("+3", "No change") that fits one line of a tile, and the comparison it makes, in words. */
export interface StatDelta {
  text: string;
  vs: string;
  dir: -1 | 0 | 1;
  tone: "good" | "bad" | "neutral";
}

/** Figures side by side: two to a row in a narrow place, all in one row in a wide one. */
export const StatTiles = ({ children }: { children: ReactNode }) => (
  <div className="stats">
    <ul className="plain-list stat-tiles">{children}</ul>
  </div>
);

/**
 * A stat tile (dataviz: label, value, delta vs a named period). The delta is always text with its sign or words, so
 * the colour only repeats what the text says; text keeps the text inks, the arrow alone wears the status colour.
 */
export function StatTile({ label, value, amount, words, delta }: {
  label: string;
  value: ReactNode;
  /** The value as a number, so a change shows where it went (ui/Figure); left out while it is not known. */
  amount?: number;
  /** The value is words for "no data yet", not a figure: they wrap at the text size instead of being cut (KIN-268). */
  words?: boolean;
  delta?: StatDelta;
}) {
  const id = useId();
  const { t } = useTranslation();
  return (
    <li className="stat-tile">
      <article aria-labelledby={id}>
        <p id={id} className="muted small">{label}</p>
        <p className={words ? "stat-value stat-words" : "stat-value"}>{amount !== undefined && (typeof value === "string" || typeof value === "number") ? <Figure value={amount}>{value}</Figure> : value}</p>
        {delta && (
          <p className={`stat-delta delta-${delta.tone}`}>
            {/* One shape for both ways: a fall is the rise upside down (cards.css). */}
            <Icon of={delta.dir ? trendUpIcon : trendFlatIcon} className={delta.dir < 0 ? "delta-arrow delta-down" : "delta-arrow"} size={16} />
            <span>
              {delta.dir !== 0 && <span className="visually-hidden">{t(delta.dir > 0 ? "ui.deltaUp" : "ui.deltaDown")} </span>}
              {delta.text}
              {/* KIN-185: the period is named once over the row; screen readers hear it with every delta. */}
              <span className="visually-hidden"> {delta.vs}</span>
            </span>
          </p>
        )}
      </article>
    </li>
  );
}
