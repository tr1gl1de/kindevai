import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Overview, OverviewTrend } from "../../api/types";
import { formatDuration } from "../../ui/format";
import { useBlockerSummary } from "./api";
import { formatCount, formatHours, signed } from "./format";

/** good: up is better; bad: up is worse; neutral: the direction carries no judgement. */
type Polarity = "good" | "bad" | "neutral";

/**
 * A stat tile (dataviz: label, value, delta vs a named period). The delta is always text with its sign or words, so
 * the colour only repeats what the text says; text keeps the text inks, the arrow alone wears the status colour.
 */
function StatTile({ label, value, none, delta, tone, footer }: {
  label: string;
  value: string;
  /** The value is words for "no data yet", not a figure: they wrap at the text size instead of being cut (KIN-268). */
  none?: boolean;
  delta?: Delta;
  tone?: "warn";
  footer?: ReactNode;
}) {
  const id = useId();
  return (
    <li className={["stat-tile", tone].filter(Boolean).join(" ")}>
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
        {footer && <p className="stat-footer">{footer}</p>}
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

/** The KPI row: what was delivered in the period, and what needs attention now. */
export function KpiRow({ o }: { o: Overview }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const days = o.agentSecondsByDay.length;
  const delta = useDelta(days);
  const blockers = useBlockerSummary().data;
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
    <section className="kpi-section" aria-labelledby="kpi-title">
      <h2 id="kpi-title" className="visually-hidden">{t("overview.kpiTitle")}</h2>
      <ul className="kpi-row" data-tiles={o.runners ? 8 : 7}>
        <StatTile label={t("overview.tasksCompleted")} value={count(o.tasksCompleted.current)} delta={delta(o.tasksCompleted, "good", count)} />
        <StatTile label={t("overview.prsMerged")} value={count(o.prsMerged.current)} delta={delta(o.prsMerged, "good", count)} />
        <StatTile label={t("overview.agentHours")} value={hours(o.agentSeconds.current)} delta={delta(o.agentSeconds, "neutral", hours)} />
        <StatTile
          label={t("overview.leadTime")}
          value={lead.current === null ? t("overview.leadNone") : duration(lead.current)}
          none={lead.current === null}
          delta={leadDelta}
        />
        {o.runners && (
          <StatTile
            label={t("overview.runnersOnline")}
            value={`${o.runners.online} / ${o.runners.total}`}
            tone={o.runners.online === 0 ? "warn" : undefined}
            footer={<Link to="/runners">{t("overview.openRunners")}</Link>}
          />
        )}
        <StatTile
          label={t("overview.blockers")}
          value={blockers ? count(blockers.total) : "—"}
          tone={blockers && blockers.mine > 0 ? "warn" : undefined}
          footer={
            <Link to={blockers && blockers.mine > 0 ? "/blockers?mine=1" : "/blockers"}>
              {blockers && blockers.mine > 0 ? t("overview.blockersMine", { count: blockers.mine }) : t("overview.openBlockers")}
            </Link>
          }
        />
        <StatTile
          label={t("overview.approvalsWaiting")}
          value={count(o.approvalsWaiting)}
          tone={o.approvalsWaiting > 0 ? "warn" : undefined}
          footer={<Link to="/approvals">{t("overview.reviewApprovals")}</Link>}
        />
        <StatTile
          label={t("overview.openAlerts")}
          value={count(o.openAlerts)}
          tone={o.openAlerts > 0 ? "warn" : undefined}
          footer={<Link to="/alerts">{t("overview.openAlertsLink")}</Link>}
        />
      </ul>
    </section>
  );
}

/**
 * Placeholder tiles while the first response is on its way, in the real row's container and tile count (8 for the
 * Owner, who also sees runners), so the container queries give the same columns and nothing moves when data arrives.
 */
export function KpiSkeleton({ tiles }: { tiles: 7 | 8 }) {
  const { t } = useTranslation();
  return (
    <div className="kpi-section">
      <ul className="kpi-row" data-tiles={tiles} aria-busy="true" aria-label={t("overview.loadingMetrics")}>
        {Array.from({ length: tiles }, (_, i) => (
          <li key={i} className="stat-tile skeleton-tile" aria-hidden="true">
            <span className="skeleton-block skeleton-line short" />
            <span className="skeleton-block skeleton-figure" />
            <span className="skeleton-block skeleton-line" />
          </li>
        ))}
      </ul>
    </div>
  );
}
