import { useState, type ReactNode } from "react";
import { ChartFrame, type ChartData } from "./ChartFrame";

export interface LinePoint {
  /** Milliseconds. */
  at: number;
  /** 0–100 of the plot's height. */
  percent: number;
}

/** A level worth comparing with: a dashed line with its label at the plot's end, so its colour is never alone. */
export interface LineGuide {
  percent: number;
  label: string;
  tone: "warning" | "danger";
}

/**
 * A percentage over time as a line (KIN-270), from `start` to the last point. Points further apart than `maxGap` are
 * not joined: nothing was measured between them. The pointer gets the nearest point with a crosshair.
 */
export function LineChart({ points, start, maxGap, guides = [], label, axis, describe, note, data }: {
  points: LinePoint[];
  start: number;
  maxGap: number;
  guides?: LineGuide[];
  label: string;
  /** Labels of the start and the end. */
  axis: [string, string];
  /** The tooltip of the point with this index. */
  describe: (index: number) => string;
  note?: ReactNode;
  data: ChartData;
}) {
  const [hover, setHover] = useState<number | null>(null);
  const last = points.at(-1);
  if (!last) return null;
  const span = last.at - start || 1;
  const x = (at: number) => (100 * (at - start)) / span;
  const path = points
    .map((p, i) => {
      const before = points[i - 1];
      return `${before && p.at - before.at <= maxGap ? "L" : "M"}${x(p.at).toFixed(3)},${(100 - p.percent).toFixed(3)}`;
    })
    .join("");
  const nearest = (at: number) => {
    const ms = start + at * span;
    return points.reduce((best, p, i) => (Math.abs(p.at - ms) < Math.abs(points[best]!.at - ms) ? i : best), 0);
  };
  const active = hover === null ? undefined : points[hover];
  return (
    <ChartFrame
      kind="line"
      label={label}
      axis={axis}
      tooltip={active && { at: x(active.at) / 100, text: describe(hover!) }}
      onPoint={(at) => setHover(at === null ? null : nearest(at))}
      note={note}
      data={data}
      overlay={
        <>
          <span className="chart-dot" style={{ left: `${x(last.at)}%`, top: `${100 - last.percent}%` }} aria-hidden="true" />
          {guides.map((g) => (
            <span key={g.percent} className="chart-guide-label" style={{ top: `${100 - g.percent}%` }} aria-hidden="true">
              {g.label}
            </span>
          ))}
        </>
      }
    >
      {[0, 25, 50, 100].map((p) => (
        <line key={p} className="chart-grid" x1="0" x2="100" y1={p} y2={p} vectorEffect="non-scaling-stroke" />
      ))}
      {guides.map((g) => (
        <line key={g.percent} className="chart-guide" data-tone={g.tone} x1="0" x2="100" y1={100 - g.percent} y2={100 - g.percent} vectorEffect="non-scaling-stroke" />
      ))}
      <path className="chart-line" d={path} vectorEffect="non-scaling-stroke" />
      {active && <line className="chart-crosshair" x1={x(active.at)} x2={x(active.at)} y1="0" y2="100" vectorEffect="non-scaling-stroke" />}
    </ChartFrame>
  );
}
