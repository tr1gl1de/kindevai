import type { PointerEvent, ReactNode } from "react";
import { Disclosure } from "../Disclosure";

export interface ChartData {
  /** The disclosure's label ("Show data") and the table's caption. */
  toggle: string;
  caption: string;
  columns: string[];
  /** A cell per column; the first one names the row. */
  rows: string[][];
}

/**
 * What every chart shares (KIN-270): a stretching plot that is one image with a text name, a tooltip that follows the
 * pointer, the axis line under it and every value as a table, so nothing is told by the picture alone. Labels are HTML:
 * they keep their size on any width.
 */
export function ChartFrame({ kind, width = 100, label, axis, tooltip, onPoint, overlay, note, data, children }: {
  kind: "columns" | "line";
  /** Width of the plot's coordinate system; the height is 100. */
  width?: number;
  /** The whole chart in a sentence. */
  label: string;
  /** Start, end, and optionally what is between them. */
  axis: ReactNode[];
  /** At a place of 0–1 across the plot. */
  tooltip?: { at: number; text: string };
  /** The pointer's place of 0–1 across the plot; null when it left. */
  onPoint: (at: number | null) => void;
  /** HTML drawn over the plot: labels, dots. */
  overlay?: ReactNode;
  note?: ReactNode;
  data: ChartData;
  children: ReactNode;
}) {
  const onMove = (e: PointerEvent<HTMLDivElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    if (r.width > 0) onPoint(Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)));
  };
  const [head, ...cells] = data.columns;
  return (
    <figure className="chart" data-kind={kind}>
      <div className="chart-plot" onPointerMove={onMove} onPointerLeave={() => onPoint(null)}>
        <svg viewBox={`0 0 ${width} 100`} preserveAspectRatio="none" role="img" focusable="false" aria-label={label}>
          {children}
        </svg>
        {overlay}
        {tooltip && (
          <span className="chart-tooltip" style={{ left: `${Math.min(Math.max(100 * tooltip.at, 20), 80)}%` }} aria-hidden="true">
            {tooltip.text}
          </span>
        )}
      </div>
      <figcaption className="chart-axis muted" aria-hidden="true">
        {axis.map((x, i) => (
          <span key={i}>{x}</span>
        ))}
      </figcaption>
      {note}
      <Disclosure title={data.toggle}>
        <div className="table-wrap">
          <table>
            <caption className="visually-hidden">{data.caption}</caption>
            <thead>
              <tr>
                <th scope="col">{head}</th>
                {cells.map((c) => (
                  <th key={c} scope="col">{c}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {data.rows.map(([name, ...values], i) => (
                <tr key={i}>
                  <th scope="row">{name}</th>
                  {values.map((v, j) => (
                    <td key={j}>{v}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Disclosure>
    </figure>
  );
}
