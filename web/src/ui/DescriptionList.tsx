import type { ReactNode } from "react";

export interface DescriptionItem {
  label: ReactNode;
  value: ReactNode;
  /** Keys, fingerprints, paths: monospace and wrapping anywhere. */
  mono?: boolean;
  key?: string;
}

/** Label/value pairs of a detail page (KIN-156), two columns from 481 px, stacked on phones. */
export function DescriptionList({ items, className }: { items: DescriptionItem[]; className?: string }) {
  return (
    <dl className={["details", className].filter(Boolean).join(" ")}>
      {items.map((item, i) => (
        <div key={item.key ?? (typeof item.label === "string" ? item.label : i)} className="details-row">
          <dt>{item.label}</dt>
          <dd className={item.mono ? "mono-value" : undefined}>{item.value}</dd>
        </div>
      ))}
    </dl>
  );
}
