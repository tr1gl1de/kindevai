import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { Overview, OverviewPeriod, OverviewTrend } from "../../api/types";
import { Card } from "../../ui/Card";
import { Segmented } from "../../ui/Segmented";
import { formatDuration } from "../../ui/format";
import { formatCount, formatHours, signed } from "./format";

/** good: up is better; bad: up is worse; neutral: the direction carries no judgement. */
type Polarity = "good" | "bad" | "neutral";

/**
 * A stat tile (dataviz: label, value, delta vs a named period). The delta is always text with its sign or words, so
 * the colour only repeats what the text says; text keeps the text inks, the arrow alone wears the status colour.
 */
function StatTile({ label, value, none, delta }: {
  label: string;
  value: string;
  /** The value is words for "no data yet", not a figure: they wrap at the text size instead of being cut (KIN-268). */
  none?: boolean;
  delta?: Delta;
}) {
  const id = useId();
  return (
    <li className="stat-tile">
      <article aria-labelledby={id}>
        <p id={id} className="stat-label">{label}</p>
        <p className={none ? "stat-value stat-none" : "stat-value"}>{value}</p>
        {delta && (
          <p className={`stat-delta delta-${delta.tone}`}>
            <span className="delta-arrow" aria-hidden="true">{delta.dir > 0 ? "▲" : delta.dir < 0 ? "▼" : "–"}</span>
            <span>
              {delta.text}
              {/* KIN-185: the period is named once over the row; screen readers hear it with every delta. */}
              <span className="visually-hidden"> {delta.vs}</span>
            </span>
          </p>
        )}
      </article>
    </li>
  );
}

/** A short delta ("+3", "No change") that fits one line of a tile, and the comparison it makes, in words. */
interface Delta {
  text: string;
  vs: string;
  dir: -1 | 0 | 1;
  tone: "good" | "bad" | "neutral";
}

function useDelta(days: number) {
  const { t } = useTranslation();
  return (tr: OverviewTrend, polarity: Polarity, fmt: (n: number) => string): Delta => {
    const diff = tr.current - tr.previous;
    const dir = Math.sign(diff) as -1 | 0 | 1;
    const tone = polarity === "neutral" || dir === 0 ? "neutral" : (dir > 0) === (polarity === "good") ? "good" : "bad";
    const text = dir === 0 ? t("overview.deltaSame") : signed(diff, fmt(Math.abs(diff)));
    return { text, vs: t("overview.deltaVs", { days }), dir, tone };
  };
}

/** A lead-time change in whole minutes once it is a minute or more ("+57 min", not "+56 min 30 s"). */
const roundedSeconds = (s: number) => (s >= 60 ? Math.round(s / 60) * 60 : s);

const PERIODS: { id: OverviewPeriod; days: number }[] = [
  { id: "7d", days: 7 },
  { id: "30d", days: 30 },
];

/** The metrics' title with the period they are for, in sight while the figures load or fail (KIN-273). */
export function KpiCard({ period, onPeriod, busy, children }: { period: OverviewPeriod; onPeriod: (p: OverviewPeriod) => void; busy?: boolean; children: ReactNode }) {
  const { t } = useTranslation();
  return (
    <Card
      title={t("overview.kpiTitle")}
      className="kpi-section"
      actions={
        <>
          {/* KIN-185: the comparison is named once here, so every tile's delta stays one short line. */}
          <p className="trend-note muted">{t("overview.trendNote", { days: PERIODS.find((p) => p.id === period)!.days })}</p>
          <Segmented label={t("overview.period")} value={period} onChange={onPeriod}
            options={PERIODS.map((p) => ({ value: p.id, label: t("overview.days", { count: p.days }) }))} />
        </>
      }
    >
      <div aria-busy={busy} className="overview-body">{children}</div>
    </Card>
  );
}

/** What was delivered in the period against the one before. */
export function KpiRow({ o }: { o: Overview }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const days = o.agentSecondsByDay.length;
  const delta = useDelta(days);
  const count = (n: number) => formatCount(n, lng);
  const hours = (s: number) => formatHours(s, lng);
  const duration = (s: number) => formatDuration(s * 1000, lng);
  const lead = o.leadTimeSeconds;
  let leadDelta: Delta | undefined;
  if (lead.current !== null && lead.previous !== null && lead.current !== lead.previous) {
    const faster = lead.current < lead.previous;
    leadDelta = {
      text: signed(faster ? -1 : 1, duration(roundedSeconds(Math.abs(lead.current - lead.previous)))),
      vs: t(faster ? "overview.leadFaster" : "overview.leadSlower", { days }),
      dir: faster ? -1 : 1,
      tone: faster ? "good" : "bad",
    };
  }
  return (
      <ul className="kpi-row">
        <StatTile label={t("overview.tasksCompleted")} value={count(o.tasksCompleted.current)} delta={delta(o.tasksCompleted, "good", count)} />
        <StatTile label={t("overview.prsMerged")} value={count(o.prsMerged.current)} delta={delta(o.prsMerged, "good", count)} />
        <StatTile label={t("overview.agentHours")} value={hours(o.agentSeconds.current)} delta={delta(o.agentSeconds, "neutral", hours)} />
        <StatTile
          label={t("overview.leadTime")}
          value={lead.current === null ? t("overview.leadNone") : duration(lead.current)}
          none={lead.current === null}
          delta={leadDelta}
        />
      </ul>
  );
}
