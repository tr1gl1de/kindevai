import type { ProgressHTMLAttributes } from "react";

/**
 * The bar of a share that is done or used (ui/Meter adds the label and the figure). `active`: work goes on right now, and
 * a sheen passes over the bar, so a figure that stands still does not look stuck; leave it out once the work has ended.
 */
export function Progress({ value, active, ...rest }: Omit<ProgressHTMLAttributes<HTMLProgressElement>, "value" | "className"> & {
  /** null when unknown: an empty bar, as an indeterminate one would be announced as busy. */
  value: number | null;
  active?: boolean;
} & ({ "aria-label": string } | { "aria-labelledby": string })) {
  const bar = <progress className="meter-track" value={value ?? 0} {...rest} />;
  return active ? <span className="progress-active">{bar}</span> : bar;
}
