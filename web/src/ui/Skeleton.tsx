import type { CSSProperties } from "react";
import { useTranslation } from "react-i18next";

export type SkeletonVariant = "text" | "tile" | "table" | "card" | "page";

// Varying widths read as text rather than bars; deterministic so the layout never jumps between renders.
const WIDTHS = ["92%", "78%", "85%", "64%", "88%", "71%"];
const width = (i: number): CSSProperties => ({ width: WIDTHS[i % WIDTHS.length] });
const range = (n: number) => Array.from({ length: Math.max(0, n) }, (_, i) => i);

const Lines = ({ n }: { n: number }) =>
  range(n).map((i) => <span key={i} className="skeleton-block skeleton-line" style={width(i)} />);

const Card = ({ lines }: { lines: number }) => (
  <div className="card skeleton-card">
    <span className="skeleton-block skeleton-title" />
    <Lines n={lines} />
  </div>
);

/**
 * A placeholder in the shape of the content that is loading (KIN-161): text lines, stat tiles, table rows, a card, or
 * a whole page (heading and a card) while a route's code loads. It is busy, says "Loading…" to screen readers, and
 * draws only decorative shapes: no heading and no focus stop, so keyboard focus never lands on it.
 */
export function Skeleton({
  variant = "text",
  lines = 3,
  count = 3,
  rows = 5,
  columns = 3,
  label,
}: {
  variant?: SkeletonVariant;
  /** Text lines (text, card). */
  lines?: number;
  /** Tiles (tile). */
  count?: number;
  /** Table rows and columns (table). */
  rows?: number;
  columns?: number;
  label?: string;
}) {
  const { t } = useTranslation();
  return (
    <div className="skeleton" data-variant={variant} aria-busy="true">
      {/* Plain text, not a live region: a page may hold several skeletons, and repeated "Loading…" announcements are
          noise. The busy wrapper and this text say what the region is when a screen reader reaches it. */}
      <span className="visually-hidden">{label ?? t("app.loading")}</span>
      <div className="skeleton-shapes" aria-hidden="true">
        {variant === "text" && <Lines n={lines} />}
        {variant === "card" && <Card lines={lines} />}
        {variant === "tile" &&
          range(count).map((i) => (
            <div key={i} className="card skeleton-tile">
              <span className="skeleton-block skeleton-line" style={width(i + 1)} />
              <span className="skeleton-block skeleton-figure" />
            </div>
          ))}
        {variant === "table" &&
          range(rows).map((r) => (
            <div key={r} className="skeleton-row">
              {range(columns).map((c) => (
                <span key={c} className="skeleton-block skeleton-cell" style={width(r + c)} />
              ))}
            </div>
          ))}
        {variant === "page" && (
          <>
            <span className="skeleton-block skeleton-heading" />
            <Card lines={4} />
          </>
        )}
      </div>
    </div>
  );
}
