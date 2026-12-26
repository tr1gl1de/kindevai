import { useState } from "react";
import { ChartFrame, type ChartData } from "./ChartFrame";

export interface ChartColumn {
  key: string;
  label: string;
  value: number;
  /** The value in words, for the tooltip and the table. */
  text: string;
}

/**
 * One series of amounts as thin columns from zero, the tallest in the accent colour (KIN-270, KIN-675): for a short run of equal steps, such as
 * days. The tallest column fills the plot, so name its value in `middle`.
 */
export function ColumnChart({ columns, label, middle, data }: {
  columns: ChartColumn[];
  label: string;
  middle?: string;
  data: Omit<ChartData, "rows">;
}) {
  const [hover, setHover] = useState<number | null>(null);
  const n = columns.length;
  const max = Math.max(...columns.map((c) => c.value), 0) || 1;
  const gap = n > 14 ? 0.4 : 0.5; // of a slot: the surface seen between columns
  const active = hover === null ? undefined : columns[hover];
  return (
    <ChartFrame
      kind="columns"
      width={n}
      label={label}
      axis={[columns[0]?.label, middle, columns.at(-1)?.label]}
      tooltip={active && { at: (hover! + 0.5) / n, text: `${active.label}: ${active.text}` }}
      onPoint={(at) => setHover(at === null ? null : Math.min(n - 1, Math.floor(at * n)))}
      data={{ ...data, rows: columns.map((c) => [c.label, c.text]) }}
    >
      <line className="chart-baseline" x1="0" x2={n} y1="100" y2="100" vectorEffect="non-scaling-stroke" />
      {columns.map((c, i) => {
        const height = (100 * c.value) / max;
        return <rect key={c.key} className={i === hover ? "chart-column active" : c.value === max ? "chart-column peak" : "chart-column"} x={i + gap / 2} width={1 - gap} y={100 - height} height={height} />;
      })}
    </ChartFrame>
  );
}
