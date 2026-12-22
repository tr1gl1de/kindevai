import { useId, type ReactNode } from "react";
import { Progress } from "./Progress";

/** Fill colour of a meter: ok (success), warning, danger, or muted (unknown or stale data) — the Badge tones. */
export type MeterTone = "ok" | "warning" | "danger" | "muted";

/** Default thresholds (KIN-143): warning from 80%, danger from 95%. */
export const METER_WARNING = 80;
export const METER_DANGER = 95;

/** The tone of a percentage against the thresholds; null (unknown) is muted. */
export function meterTone(percent: number | null, { warning = METER_WARNING, danger = METER_DANGER } = {}): MeterTone {
  if (percent === null) return "muted";
  if (percent >= danger) return "danger";
  if (percent >= warning) return "warning";
  return "ok";
}

/**
 * One ratio against a limit (dataviz "meter"; KIN-143, shared with the Overview of KIN-158): a label and its figure
 * on one row, the bar under them so a narrow column keeps its width. The bar is a native `progress` (role
 * progressbar) named by the label with the figure as its value text — unknown draws no bar, only the words (KIN-573); the fill carries the tone over a lighter track of the same colour. Colour is
 * never the only signal — pair a warning or danger tone with a Badge or text. "mini" draws only the bar (still named), for
 * table cells; "bar" does the same across the width of its place. `children` is a detail line under the bar (e.g. when the window resets).
 */
export function Meter({
  label,
  value,
  valueText,
  tone,
  active,
  planned,
  size = "default",
  className,
  children,
}: {
  label: string;
  /** Percent 0..100; null when unknown. */
  value: number | null;
  valueText: string;
  tone: MeterTone;
  /** The work it measures goes on right now (ui/Progress). */
  active?: boolean;
  /** A promise, not a measurement: hatched, so it never reads as usage. */
  planned?: boolean;
  size?: "default" | "compact" | "mini" | "bar";
  className?: string;
  children?: ReactNode;
}) {
  const id = useId();
  const width = value === null ? null : Math.min(100, Math.max(0, value));
  const bare = size === "mini" || size === "bar";
  // KIN-573: without data there is no gauge (an empty one reads as a small figure), only the words that say so.
  if (width === null && bare) return <span className="visually-hidden">{`${label}: ${valueText}`}</span>;
  const classes = ["meter", `meter-${tone}`, size !== "default" && `meter-${size}`, planned && "meter-planned", className].filter(Boolean).join(" ");
  return (
    <div className={classes}>
      {!bare && (
        <div className="meter-head">
          <span id={id} className="meter-label">
            {label}
          </span>
          <span className="meter-value" aria-hidden={width === null ? undefined : true}>
            {valueText}
          </span>
        </div>
      )}
      {width !== null && <Progress {...(bare ? { "aria-label": label } : { "aria-labelledby": id })} max={100} value={width} aria-valuetext={valueText} active={active} />}
      {children && <div className="muted tiny">{children}</div>}
    </div>
  );
}
