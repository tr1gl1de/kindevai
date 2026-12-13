import { useTranslation } from "react-i18next";
import type { StorageSample } from "../../api/types";
import { LineChart, type LineGuide } from "../../ui/chart/LineChart";
import { formatBytes, formatDateTime } from "../../ui/format";
import { dateFormat } from "../../ui/intl";
import "./runners.css";

const HOUR = 3_600_000;
/** The levels of KB KIN-A-26. */
const LEVELS: LineGuide[] = [
  { percent: 75, label: "75%", tone: "warning" },
  { percent: 85, label: "85%", tone: "warning" },
  { percent: 95, label: "95%", tone: "danger" },
];

const usedPercent = (s: StorageSample) => (s.totalBytes > 0 ? (100 * s.usedBytes) / s.totalBytes : 0);

/**
 * Fill history of one volume (KIN-55): used % over the window with the 75/85/95% levels; a gap over 2 h (the machine
 * was off) breaks the line. The table holds the last sample of each day, newest first.
 */
export function HistoryChart({ samples, days, role }: { samples: StorageSample[]; days: number; role: string }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const points = samples.map((s) => ({ at: Date.parse(s.at), percent: usedPercent(s) }));
  const first = points[0];
  const last = points.at(-1);
  if (!first || !last) return null;
  const start = last.at - days * 24 * HOUR;
  const free = (s: StorageSample) => formatBytes(s.totalBytes - s.usedBytes, lng);
  const byDay = new Map(samples.map((s) => [s.at.slice(0, 10), s]));
  const day = dateFormat(lng, { dateStyle: "medium", timeZone: "UTC" });
  return (
    <div className="storage-history">
      <LineChart
        points={points}
        start={start}
        maxGap={2 * HOUR}
        guides={LEVELS}
        label={t("storagePage.chartLabel", { role, count: days, from: Math.round(first.percent), to: Math.round(last.percent) })}
        axis={[formatDateTime(new Date(start).toISOString(), lng), formatDateTime(new Date(last.at).toISOString(), lng)]}
        describe={(i) =>
          t("storagePage.tooltip", { date: formatDateTime(samples[i]!.at, lng), percent: Math.round(points[i]!.percent), free: free(samples[i]!) })
        }
        note={<p className="muted small">{t("storagePage.levelsLegend")}</p>}
        data={{
          toggle: t("storagePage.showData"),
          caption: t("storagePage.dataTable", { role }),
          columns: [t("storagePage.colDay"), t("storagePage.colUsed"), t("storagePage.colFree")],
          rows: [...byDay.values()].reverse().map((s) => [day.format(new Date(s.at)), `${Math.round(usedPercent(s))}%`, free(s)]),
        }}
      />
    </div>
  );
}
