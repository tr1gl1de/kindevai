import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Overview, OverviewActivity } from "../../api/types";
import { Button } from "../../ui/Button";
import { Badge } from "../../ui/Badge";
import { Section, type SectionFold } from "../../ui/Card";
import { ExternalLink } from "../../ui/ExternalLink";
import { ColumnChart } from "../../ui/chart/ColumnChart";
import { Skeleton } from "../../ui/Skeleton";
import { useMe } from "../identity/api";
import { countGroups, groupWord } from "../tasks/ownerState";
import { useHolds } from "../tasks/useHolds";
import { formatHours } from "./format";
import { RelativeTime } from "../../ui/RelativeTime";
import { useMediaQuery } from "../../ui/useMediaQuery";
import { dateFormat, numberFormat } from "../../ui/intl";

/** `quiet`: the figures are of a period that is no longer chosen, so nothing is said about an empty one (KIN-600). */
type Props = { o: Overview; quiet?: boolean; fold?: SectionFold };

/**
 * Tasks by state as a bar list (dataviz: magnitude, one hue): every bar has its name and count in text, so the bar
 * only repeats what the row says; bars share one scale (the largest state).
 */
export function TasksByState({ o, quiet, fold }: Props) {
  const { t, i18n } = useTranslation();
  const { blockers, loading, known } = useHolds();
  const owner = useMe(false).data?.role === "owner";
  const { groups, unknown } = countGroups(o.tasksByState, blockers, known);
  const rows = groups.map((s) => ({ key: s.state as string, name: groupWord(t, s.state, owner), count: s.count }));
  if (unknown > 0) rows.push({ key: "unknown", name: t("overview.stateUnknown"), count: unknown });
  const max = Math.max(1, ...rows.map((s) => s.count));
  const total = o.tasksByState.reduce((n, s) => n + s.count, 0);
  const failed = o.tasksByState.find((s) => s.state === "FAILED")?.count ?? 0;
  const summary = !quiet && (
    <>
      <span>{t("overview.summaryTasks", { count: total })}</span>{" "}
      {failed > 0 && <Badge tone="danger">{t("overview.summaryFailed", { count: failed })}</Badge>}
    </>
  );
  return (
    <Section title={t("overview.tasksByState")} fold={fold && { ...fold, summary }} actions={<Link to="/tasks?state=all">{t("overview.openTasks")}</Link>}>
      {loading ? <Skeleton lines={4} /> : rows.length === 0 ? (
        !quiet && <p className="muted">{t("overview.noTasks")}</p>
      ) : (
        <ul className="plain-list state-bars" aria-label={t("overview.tasksByState")}>
          {rows.map((s) => (
            <li key={s.key}>
              <span className="state-name">{s.name}</span>
              <span className="state-track" aria-hidden="true">
                <span className="state-bar" style={{ width: `${(100 * s.count) / max}%` }} />
              </span>
              <span className="state-count">{numberFormat(i18n.language).format(s.count)}</span>
            </li>
          ))}
        </ul>
      )}
      {!loading && !known && rows.length > 0 && <p className="muted small">{t("tasks.holdsUnknown")}</p>}
    </Section>
  );
}

const dayFormat = (lng: string) => dateFormat(lng, { day: "numeric", month: "short", timeZone: "UTC" });

/** Agent hours per UTC day of the period. */
export function AgentHoursChart({ o, quiet, fold }: Props) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const fmtDay = dayFormat(lng);
  const columns = o.agentSecondsByDay.map((p) => ({
    key: p.day,
    label: fmtDay.format(new Date(`${p.day}T00:00:00Z`)),
    value: p.seconds,
    text: formatHours(p.seconds, lng),
  }));
  const days = columns.length;
  const peak = columns.reduce<(typeof columns)[number] | undefined>((a, c) => (a && a.value >= c.value ? a : c), undefined);
  return (
    <Section title={t("overview.agentHoursTitle")} className="agent-hours" fold={fold && { ...fold, summary: !quiet && formatHours(o.agentSeconds.current, lng) }}>
      {!peak?.value ? (
        !quiet && <p className="muted">{t("overview.noAgentTime", { days })}</p>
      ) : (
        <ColumnChart
          columns={columns}
          label={t("overview.agentHoursLabel", { total: formatHours(o.agentSeconds.current, lng), days, peakDay: peak.label, peak: peak.text })}
          middle={t("overview.peak", { value: peak.text })}
          data={{ toggle: t("overview.showData"), caption: t("overview.agentHoursTitle"), columns: [t("overview.colDay"), t("overview.agentHours")] }}
        />
      )}
    </Section>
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
      <span className="activity-subject touch-links">
        {a.kind === "pr_merged" && a.url && /^https:\/\//.test(a.url) && (
          <>
            <ExternalLink href={a.url}>{t("overview.prLink", { number: a.number ?? 0 })}</ExternalLink>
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
export function ActivityFeed({ o, quiet, fold }: Props) {
  const { t } = useTranslation();
  const [all, setAll] = useState(false);
  const listId = useId();
  const preview = useMediaQuery("(max-width: 767.98px)") ? PREVIEW_PHONE : PREVIEW;
  const shown = all ? o.activity : o.activity.slice(0, preview);
  const more = o.activity.length > preview;
  return (
    <Section
      title={t("overview.activityTitle")}
      className="activity-card"
      fold={fold && { ...fold, summary: !quiet && t("overview.summaryEvents", { count: o.activity.length }) }}
      actions={
        more && (
          <Button variant="ghost" size="sm" aria-expanded={all} aria-controls={listId} onClick={() => setAll(!all)}>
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
        !quiet && <p className="muted">{t("overview.noActivity", { days: o.agentSecondsByDay.length })}</p>
      ) : (
        <ol className="plain-list activity-list" id={listId}>
          {shown.map((a, i) => (
            <ActivityItem key={`${a.kind}-${a.taskId}-${a.approvalId ?? ""}-${i}`} a={a} />
          ))}
        </ol>
      )}
    </Section>
  );
}
