import { numberFormat } from "../../ui/intl";
/** Hours with one decimal in the UI language, e.g. "12.5 hr" / "12,5 ч". */
export function formatHours(seconds: number, lng: string): string {
  return numberFormat(lng, { style: "unit", unit: "hour", unitDisplay: "short", maximumFractionDigits: 1 }).format(seconds / 3600);
}

/** A count in the UI language, compacted from 10 000 on (12.9K / 12,9 тыс.). */
export function formatCount(n: number, lng: string): string {
  return numberFormat(lng, n >= 10_000 ? { notation: "compact", maximumFractionDigits: 1 } : {}).format(n);
}

/** A signed difference: "+3", "−2" (a true minus sign), "0". */
export function signed(diff: number, value: string): string {
  return diff > 0 ? `+${value}` : diff < 0 ? `−${value}` : value;
}
