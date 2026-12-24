import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { Overview, OverviewPeriod, OverviewTrend } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Section, type SectionFold } from "../../ui/Card";
import { Segmented } from "../../ui/Segmented";
import { StatTile, StatTiles, type StatDelta } from "../../ui/StatTile";
import { formatDuration } from "../../ui/format";
import { formatCount, formatHours, signed } from "./format";

/** good: up is better; bad: up is worse; neutral: the direction carries no judgement. */
type Polarity = "good" | "bad" | "neutral";

function useDelta(days: number) {
  const { t } = useTranslation();
  return (tr: OverviewTrend, polarity: Polarity, fmt: (n: number) => string): StatDelta => {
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
export function KpiCard({ period, onPeriod, busy, o, failed, fold, children }: {
  period: OverviewPeriod;
  onPeriod: (p: OverviewPeriod) => void;
  busy?: boolean;
  o?: Overview;
  /** The last read failed: the block opens with what happened and a retry. */
  failed?: boolean;
  fold?: SectionFold;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const summary = failed ? (
    <Badge tone={o ? "warning" : "danger"}>{t(o ? "overview.summaryOutOfDate" : "overview.integration_unknown")}</Badge>
  ) : (
    o && (
      <>
        <span>{t("overview.days", { count: o.agentSecondsByDay.length })}</span>{" "}
        <span>{t("overview.summaryTasksDone", { count: o.tasksCompleted.current })}</span>{" "}
        <span>{t("overview.summaryPrsMerged", { count: o.prsMerged.current })}</span>
      </>
    )
  );
  return (
    <Section
      title={t("overview.kpiTitle")}
      className="kpi-section"
      block={!fold}
      fold={fold && { ...fold, summary, defaultOpen: failed }}
      actions={
        <>
          {/* KIN-185: the comparison is named once here, so every tile's delta stays one short line. */}
          <p className="trend-note muted">{t("overview.trendNote", { days: PERIODS.find((p) => p.id === period)!.days })}</p>
          <Segmented hideLegend label={t("overview.period")} value={period} onChange={onPeriod}
            options={PERIODS.map((p) => ({ value: p.id, label: t("overview.days", { count: p.days }) }))} />
        </>
      }
    >
      <div aria-busy={busy} className="overview-body">{children}</div>
    </Section>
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
  let leadDelta: StatDelta | undefined;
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
    <StatTiles>
      <StatTile label={t("overview.tasksCompleted")} amount={o.tasksCompleted.current} value={count(o.tasksCompleted.current)} delta={delta(o.tasksCompleted, "good", count)} />
      <StatTile label={t("overview.prsMerged")} amount={o.prsMerged.current} value={count(o.prsMerged.current)} delta={delta(o.prsMerged, "good", count)} />
      <StatTile label={t("overview.agentHours")} amount={o.agentSeconds.current} value={hours(o.agentSeconds.current)} delta={delta(o.agentSeconds, "neutral", hours)} />
      <StatTile
        label={t("overview.leadTime")}
        amount={lead.current ?? undefined}
        value={lead.current === null ? t("overview.leadNone") : duration(lead.current)}
        words={lead.current === null}
        delta={leadDelta}
      />
    </StatTiles>
  );
}
