import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { numberFormat } from "./intl";
import { Meter, meterTone } from "./Meter";
import { unitText, type Unit } from "./unit";

/**
 * The current use against its limit (KIN-407): a Meter whose figure says "12 of 60 msg (20%)". The tone comes from the
 * Meter thresholds (warning from 80%, danger from 95%, or the caller's), and near, at or over the limit a word says so
 * under the bar, so colour is never the only signal (WCAG 1.4.1, Carbon status indicators). An unknown use is a muted,
 * empty bar that says "Unknown", never zero; a limit of 0 or less means there is none. A use over the limit fills the bar.
 */
/** A figure from outside (an API): anything that is not a finite number is unknown. */
const known = (n: number | null | undefined): number | null => (typeof n === "number" && Number.isFinite(n) ? n : null);

export function LimitGauge({ label, value: rawValue, limit: rawLimit, unit, format, thresholds, size, children }: {
  label: string;
  /** The use now; null, undefined or not finite when unknown. */
  value: number | null | undefined;
  /** null, undefined or not finite when unknown; 0 or less: no limit. */
  limit: number | null | undefined;
  /** Short unit after the figures, from `ui.units.*` (callers translate it). */
  unit?: Unit;
  /** How a figure reads, unit included, for use and limit alike; default: the number, the unit after the limit. */
  format?: (n: number) => string;
  thresholds?: { warning?: number; danger?: number };
  size?: "default" | "compact";
  children?: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const figure = (n: number) => numberFormat(i18n.language, { maximumFractionDigits: 1 }).format(n);
  /** A figure with its unit; `bare` leaves the unit to the limit that follows ("12 of 60 msg"). */
  const fmt = (n: number, bare = false) => (format ? format(n) : unit && !bare ? `${figure(n)} ${unitText(unit, n)}` : figure(n));
  const value = known(rawValue);
  const limit = known(rawLimit);
  const limited = limit !== null && limit > 0;
  const percent = value !== null && limited ? (value / limit) * 100 : null;
  const tone = meterTone(percent, thresholds);
  let text: string;
  if (value === null) text = limited ? t("ui.gauge.valueUnknown", { limit: fmt(limit) }) : t("ui.gauge.unknown");
  else if (limit === null) text = t("ui.gauge.limitUnknown", { value: fmt(value) });
  else if (!limited) text = t("ui.gauge.noLimit", { value: fmt(value) });
  else text = t("ui.gauge.share", { text: t("ui.gauge.of", { value: fmt(value, true), limit: fmt(limit) }), percent: numberFormat(i18n.language, { style: "percent", maximumFractionDigits: 0 }).format(value / limit) });
  let state: string | null = null;
  if (percent !== null && percent > 100) state = t("ui.gauge.over");
  else if (percent !== null && percent >= 100) state = t("ui.gauge.at");
  else if (tone === "warning" || tone === "danger") state = t("ui.gauge.near");
  return (
    <Meter label={label} value={percent} valueText={text} tone={tone} size={size}>
      {(state || children) && (
        <span className="gauge-note">
          {state && <strong>{state}</strong>}
          {children}
        </span>
      )}
    </Meter>
  );
}
