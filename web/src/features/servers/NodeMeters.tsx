import { useTranslation } from "react-i18next";
import { Meter, meterTone } from "../../ui/Meter";
import { numberFormat } from "../../ui/intl";
import "./servers.css";

/** Percent text of a meter, "—" when unknown. */
export function percentText(v: number | null, lng: string): string {
  if (v === null) return "—";
  return numberFormat(lng, { style: "percent", maximumFractionDigits: 0 }).format(v / 100);
}

/**
 * One live reading of a node (CPU, memory, a disk) as a meter: unknown is an empty muted bar saying "—", never 0;
 * a stale sample is muted too, so an old number is not read as a current one.
 */
export function UsageMeter({
  label,
  percent,
  detail,
  stale = false,
  size = "default",
}: {
  label: string;
  percent: number | null;
  detail?: string;
  stale?: boolean;
  size?: "default" | "compact" | "mini";
}) {
  const { i18n } = useTranslation();
  if (size === "mini") {
    // A table cell: the column header names it, so only the bar (named for assistive tech) and its figure show.
    const figure = percent === null ? "—" : percentText(percent, i18n.language);
    return (
      <div className="line server-cell-meter">
        <Meter label={label} value={percent} valueText={detail && percent !== null ? `${figure} · ${detail}` : figure} tone={stale ? "muted" : meterTone(percent)} size="mini" />
        <span aria-hidden="true">{figure}</span>
      </div>
    );
  }
  const text = percent === null ? "—" : detail ? `${percentText(percent, i18n.language)} · ${detail}` : percentText(percent, i18n.language);
  return <Meter label={label} value={percent} valueText={text} tone={stale ? "muted" : meterTone(percent)} size={size} />;
}
