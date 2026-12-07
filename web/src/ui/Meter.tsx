import { useId, type ReactNode } from "react";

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
 * progressbar) named by the label with the figure as its value text — unknown is an empty bar whose value text says so; the fill carries the tone over a lighter track of the same colour. Colour is
 * never the only signal — pair a warning or danger tone with a Badge or text. "mini" draws only the bar (still named), for
 * table cells. `children` is a detail line under the bar (e.g. when the window resets).
 */
export function Meter({
  label,
  value,
  valueText,
  tone,
  size = "default",
  className,
  children,
}: {
  label: string;
  /** Percent 0..100; null when unknown. */
  value: number | null;
  valueText: string;
  tone: MeterTone;
  size?: "default" | "compact" | "mini";
  className?: string;
  children?: ReactNode;
}) {
  const id = useId();
  const width = value === null ? 0 : Math.min(100, Math.max(0, value));
  const classes = ["meter", `meter-${tone}`, size !== "default" && `meter-${size}`, className].filter(Boolean).join(" ");
  return (
    <div className={classes}>
      {size !== "mini" && (
        <div className="meter-head">
          <span id={id} className="meter-label">
            {label}
          </span>
          <span className="meter-value" aria-hidden="true">
            {valueText}
          </span>
        </div>
      )}
      <progress
        className="meter-track"
        aria-labelledby={size !== "mini" ? id : undefined}
        aria-label={size === "mini" ? label : undefined}
        max={100}
        // Unknown is an empty determinate bar (an indeterminate one would be announced as busy); the text says so.
        value={value === null ? 0 : width}
        aria-valuetext={valueText}
      />
      {children && <div className="meter-detail">{children}</div>}
    </div>
  );
}
