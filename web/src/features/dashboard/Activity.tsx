import { useId, useState, type PointerEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Overview, OverviewActivity } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { formatHours } from "./format";
import { RelativeTime } from "../../ui/RelativeTime";
import { useMediaQuery } from "../../ui/useMediaQuery";

/**
 * Tasks by state as a bar list (dataviz: magnitude, one hue): every bar has its name and count in text, so the bar
 * only repeats what the row says; bars share one scale (the largest state).
 */
export function TasksByState({ o }: { o: Overview }) {
  const { t, i18n } = useTranslation();
  const max = Math.max(1, ...o.tasksByState.map((s) => s.count));
  return (
    <Card title={t("overview.tasksByState")} footer={<Link to="/tasks">{t("overview.openTasks")}</Link>}>
      {o.tasksByState.length === 0 ? (
        <p className="muted">{t("overview.noTasks")}</p>
      ) : (
        <ul className="state-bars" aria-label={t("overview.tasksByState")}>
          {o.tasksByState.map((s) => (
            <li key={s.state}>
              <span className="state-name">{t(`tasks.state_${s.state}`)}</span>
              <span className="state-track" aria-hidden="true">
                <span className="state-bar" style={{ width: `${(100 * s.count) / max}%` }} />
              </span>
              <span className="state-count">{new Intl.NumberFormat(i18n.language).format(s.count)}</span>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

const dayFormat = (lng: string) => new Intl.DateTimeFormat(lng, { day: "numeric", month: "short", timeZone: "UTC" });

/**
 * Agent hours per UTC day of the period: a single-series column chart in the accent hue with a baseline, a hover
 * tooltip per day, the summary as the image's name and every value in a table (dataviz: values in text).
 */
export function AgentHoursChart({ o }: { o: Overview }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const [hover, setHover] = useState<number | null>(null);
  const pts = o.agentSecondsByDay;
  const days = pts.length;
  const max = Math.max(...pts.map((p) => p.seconds), 0);
  const fmtDay = dayFormat(lng);
  const day = (iso: string) => fmtDay.format(new Date(`${iso}T00:00:00Z`));
  const peak = pts.reduce((a, p) => (p.seconds > a.seconds ? p : a), pts[0] ?? { day: "", seconds: 0 });
  const onMove = (e: PointerEvent<HTMLDivElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    if (r.width <= 0 || days === 0) return;
    setHover(Math.min(days - 1, Math.max(0, Math.floor(((e.clientX - r.left) / r.width) * days))));
  };
  const h = hover === null ? null : (pts[hover] ?? null);
  const gap = days > 14 ? 0.2 : 0.3; // fraction of a slot left as the surface gap between columns
  return (
    <Card title={t("overview.agentHoursTitle")} className="agent-hours">
      {max === 0 ? (
        <p className="muted">{t("overview.noAgentTime", { days })}</p>
      ) : (
        <figure className="hours-chart">
          <div className="hours-plot" onPointerMove={onMove} onPointerLeave={() => setHover(null)}>
            <svg
              viewBox={`0 0 ${days} 100`}
              preserveAspectRatio="none"
              role="img"
              focusable="false"
              aria-label={t("overview.agentHoursLabel", {
                total: formatHours(o.agentSeconds.current, lng),
                days,
                peakDay: day(peak.day),
                peak: formatHours(peak.seconds, lng),
              })}
            >
              <line className="baseline" x1="0" x2={days} y1="100" y2="100" vectorEffect="non-scaling-stroke" />
              {pts.map((p, i) => {
                const height = (100 * p.seconds) / max;
                return (
                  <rect
                    key={p.day}
                    className={`column${i === hover ? " active" : ""}`}
                    x={i + gap / 2}
                    width={1 - gap}
                    y={100 - height}
                    height={height}
                  />
                );
              })}
            </svg>
            {h && hover !== null && (
              <span className="chart-tooltip" style={{ left: `${Math.min(Math.max((100 * (hover + 0.5)) / days, 15), 85)}%` }} aria-hidden="true">
                {day(h.day)}: {formatHours(h.seconds, lng)}
              </span>
            )}
          </div>
          <figcaption className="hours-axis muted" aria-hidden="true">
            <span>{pts[0] && day(pts[0].day)}</span>
            <span>{t("overview.peak", { value: formatHours(max, lng) })}</span>
            <span>{pts[days - 1] && day(pts[days - 1]!.day)}</span>
          </figcaption>
          <details>
            <summary>{t("overview.showData")}</summary>
            <div className="table-wrap">
              <table>
                <caption className="visually-hidden">{t("overview.agentHoursTitle")}</caption>
                <thead>
                  <tr>
                    <th scope="col">{t("overview.colDay")}</th>
                    <th scope="col">{t("overview.agentHours")}</th>
                  </tr>
                </thead>
                <tbody>
                  {pts.map((p) => (
                    <tr key={p.day}>
                      <td>{day(p.day)}</td>
                      <td>{formatHours(p.seconds, lng)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </details>
        </figure>
      )}
    </Card>
  );
}

function ActivityItem({ a }: { a: OverviewActivity }) {
  const { t } = useTranslation();
  const kind =
    a.kind === "approval_decided" ? t(a.decision === "rejected" ? "overview.kind_approval_rejected" : "overview.kind_approval_approved")
    : t(`overview.kind_${a.kind}`);
  // KIN-179: one plan may ask for both scopes at once; naming the scope keeps the two entries apart.
  const label = a.scope && a.kind.startsWith("approval_") ? `${kind} · ${t(`approvals.scope_${a.scope}`)}` : kind;
  const subject =
    a.kind === "approval_requested" || a.kind === "approval_decided"
      ? <Link to={`/approvals/${encodeURIComponent(a.approvalId ?? "")}`}>{a.taskTitle}</Link>
      : <Link to={`/tasks/${encodeURIComponent(a.taskId)}`}>{a.taskTitle}</Link>;
  return (
    <li className={`activity activity-${a.kind}`}>
      <span className="activity-kind">
        <span className="activity-dot" aria-hidden="true" />
        {label}
      </span>
      <span className="activity-subject">
        {a.kind === "pr_merged" && a.url && /^https:\/\//.test(a.url) && (
          <>
            <a href={a.url} target="_blank" rel="noreferrer noopener">{t("overview.prLink", { number: a.number ?? 0 })}</a>
            {" · "}
          </>
        )}
        {subject}
      </span>
      <RelativeTime iso={a.at} className="muted" />
    </li>
  );
}

/** How many events the feed shows before "Show all" (KIN-185: keeps the overview short), fewer on a phone. */
const PREVIEW = 5;
const PREVIEW_PHONE = 3;

/** The newest merges, approval requests and decisions, and failures of the period, with links. */
export function ActivityFeed({ o }: { o: Overview }) {
  const { t } = useTranslation();
  const [all, setAll] = useState(false);
  const listId = useId();
  const preview = useMediaQuery("(max-width: 767.98px)") ? PREVIEW_PHONE : PREVIEW;
  const shown = all ? o.activity : o.activity.slice(0, preview);
  const more = o.activity.length > preview;
  return (
    <Card
      title={t("overview.activityTitle")}
      className="activity-card"
      actions={
        more && (
          <Button variant="ghost" aria-expanded={all} aria-controls={listId} onClick={() => setAll(!all)}>
            {all ? t("overview.activityFewer") : t("overview.activityAll", { count: o.activity.length })}
          </Button>
        )
      }
    >
      {/* Tells a screen reader that the list grew or shrank after the toggle. */}
      {more && (
        <p className="visually-hidden" aria-live="polite">
          {all ? t("overview.activityShownAll", { count: o.activity.length }) : t("overview.activityShownSome", { count: preview })}
        </p>
      )}
      {o.activity.length === 0 ? (
        <p className="muted">{t("overview.noActivity", { days: o.agentSecondsByDay.length })}</p>
      ) : (
        <ol className="activity-list" id={listId}>
          {shown.map((a, i) => (
            <ActivityItem key={`${a.kind}-${a.taskId}-${a.approvalId ?? ""}-${i}`} a={a} />
          ))}
        </ol>
      )}
    </Card>
  );
}
