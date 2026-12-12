import { useCallback, useEffect, useState, type ComponentType } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { KeptAttachments, OverviewPeriod } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { EmptyState, ErrorState, PageHeading } from "../../ui/feedback";
import { coreErrorMessage } from "../../ui/coreErrors";
import { useMediaQuery } from "../../ui/useMediaQuery";
import { loadFullCatalogue } from "../../i18n";
import { useMe } from "../identity/api";
import { StorageOverviewCard } from "../runners/StorageOverviewCard";
import { GHRunnersTile } from "../ghRunners/GHRunnersTile";
import { SetupBanner } from "../setup/SetupBanner";
import { FirstMergeCard } from "./FirstMergeCard";
import { ActivityFeed, AgentHoursChart, TasksByState } from "./Activity";
import { useKeptFiles, useOverview } from "./api";
import { CliLimitsCard } from "./CliLimitsCard";
import { IntegrationsCard } from "./IntegrationsCard";
import { KpiRow, KpiSkeleton } from "./KpiRow";
import "./dashboard.css";

/** Phones (ux.md breakpoints): the KPI row before the notices. */
const PHONE = "(max-width: 767.98px)";

const PERIODS: { id: OverviewPeriod; days: number }[] = [
  { id: "7d", days: 7 },
  { id: "30d", days: 30 },
];

/**
 * Home dashboard (KIN-158): what the AI delivered in the period against the one before (KPI row with trends), where
 * the work stands (tasks by state, agent hours per day, recent activity) and, for the Owner, the platform's health
 * (compact storage, integrations). The CLI usage limits tile (KIN-172) joins once a runner reports its usage.
 */
export function OverviewPage() {
  const { t, i18n } = useTranslation();
  const me = useMe(false).data; // the signed-in user App already loaded; never refetched here
  const owner = me?.role === "owner";
  const [period, setPeriod] = useState<OverviewPeriod>("7d");
  const q = useOverview(period);
  const firstRun = q.data?.projects === 0;
  // KIN-187: the content shows in one step, once the metrics and the cards above them (first merge, setup banner)
  // are known; until then a skeleton of the whole page holds the place, so nothing moves while it loads.
  const [firstMergeSettled, setFirstMergeSettled] = useState(!me);
  const [setupSettled, setSetupSettled] = useState(!owner);
  const onFirstMerge = useCallback(() => setFirstMergeSettled(true), []);
  const onSetup = useCallback(() => setSetupSettled(true), []);
  const kept = useKeptFiles(me !== undefined);
  const keptFiles = (kept.data?.files ?? 0) > 0;
  // KIN-297: only for the weeks after an upgrade from a version without retention, so the notice and its strings are not
  // in the first load; null: they did not arrive, and the page goes on without them.
  const [KeptNotice, setKeptNotice] = useState<ComponentType<{ kept: KeptAttachments }> | null>();
  useEffect(() => {
    if (!keptFiles) return;
    Promise.all([import("./KeptFilesNotice"), loadFullCatalogue(i18n)]).then(
      ([m]) => setKeptNotice(() => m.KeptFilesNotice),
      () => setKeptNotice(null),
    );
  }, [keptFiles, i18n]);
  const keptSettled = !me || kept.isError || (kept.data !== undefined && (!keptFiles || KeptNotice !== undefined));
  // A failed metrics read shows its error at once; once shown, the content never goes back under the skeleton.
  const [revealed, setRevealed] = useState(false);
  if (!revealed && (q.isError || (!q.isPending && firstMergeSettled && setupSettled && keptSettled))) setRevealed(true);
  const ready = revealed;
  // KIN-185: on a phone the metrics come first; the success card and the setup checklist follow the KPI row. The
  // content is revealed in one step (above), so the order never changes in front of the user.
  const phone = useMediaQuery(PHONE);
  const noticesAfterKpi = phone && !firstRun;
  const notices = (
    <>
      {me && <FirstMergeCard userId={me.id} onSettled={onFirstMerge} />}
      {owner && <SetupBanner onSettled={onSetup} />}
      {kept.data && KeptNotice && <KeptNotice kept={kept.data} />}
    </>
  );
  return (
    <>
      <PageHeading>{t("overview.title")}</PageHeading>
      {!ready && <OverviewSkeleton tiles={owner ? 8 : 7} />}
      <div hidden={!ready}>
        {!noticesAfterKpi && notices}
        {q.isError && !q.data ? (
          <>
            <ErrorState message={coreErrorMessage(t, q.error)} onRetry={() => void q.refetch()} />
            {noticesAfterKpi && notices}
          </>
        ) : firstRun ? (
          <EmptyState title={t("overview.noProjectsTitle")}>
            {owner ? (
              <>
                <p>{t("overview.noProjectsOwner")}</p>
                <Link className={buttonClass("secondary")} to="/setup">
                  {t("overview.openSetup")}
                </Link>
              </>
            ) : (
              <p>{t("overview.noProjectsMember")}</p>
            )}
          </EmptyState>
        ) : (
          <>
            <div className="overview-toolbar">
              <fieldset className="segmented period-switch">
                <legend className="visually-hidden">{t("overview.period")}</legend>
                {PERIODS.map((p) => (
                  <label key={p.id}>
                    <input type="radio" name="overview-period" value={p.id} checked={period === p.id} onChange={() => setPeriod(p.id)} />
                    {t("overview.days", { count: p.days })}
                  </label>
                ))}
              </fieldset>
              {/* KIN-185: the comparison is named once here, so every tile's delta stays one short line. */}
              <p className="trend-note muted">{t("overview.trendNote", { days: PERIODS.find((p) => p.id === period)!.days })}</p>
            </div>
            {q.isError && q.data && (
              <div className="warning overview-stale">
                <p role="alert">{t("overview.stale", { error: coreErrorMessage(t, q.error) })}</p>
                <Button size="sm" onClick={() => void q.refetch()}>{t("app.retry")}</Button>
              </div>
            )}
            {q.data ? (
              <div aria-busy={q.isFetching && q.isPlaceholderData} className="overview-body">
                <KpiRow o={q.data} />
                {noticesAfterKpi && notices}
                <div className="overview-grid">
                  <AgentHoursChart o={q.data} />
                  <TasksByState o={q.data} />
                  <ActivityFeed o={q.data} />
                </div>
              </div>
            ) : (
              noticesAfterKpi && notices
            )}
          </>
        )}
        {owner && (
          <div className="overview-grid health">
            {/* KIN-185: limits and integrations pair up in one row; storage, a line per machine, spans the row under them. */}
            <CliLimitsCard />
            <IntegrationsCard />
            <GHRunnersTile />
            <StorageOverviewCard />
          </div>
        )}
      </div>
    </>
  );
}

/** The period switch, the KPI row and the three activity cards, in their real places and columns. */
function OverviewSkeleton({ tiles }: { tiles: 7 | 8 }) {
  return (
    <>
      <div className="period-switch-skeleton skeleton-block" aria-hidden="true" />
      <KpiSkeleton tiles={tiles} />
      <div className="overview-grid" aria-hidden="true">
        <div className="card skeleton-card overview-chart-skeleton" />
        <div className="card skeleton-card overview-chart-skeleton" />
        <div className="card skeleton-card activity-card overview-activity-skeleton" />
      </div>
    </>
  );
}
