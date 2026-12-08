import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { OverviewPeriod } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { EmptyState, ErrorState, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useMe } from "../identity/api";
import { StorageOverviewCard } from "../runners/StorageOverviewCard";
import { SetupBanner } from "../setup/SetupBanner";
import { FirstMergeCard } from "./FirstMergeCard";
import { ActivityFeed, AgentHoursChart, TasksByState } from "./Activity";
import { useOverview } from "./api";
import { CliLimitsCard } from "./CliLimitsCard";
import { IntegrationsCard } from "./IntegrationsCard";
import { KpiRow, KpiSkeleton } from "./KpiRow";
import "./dashboard.css";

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
  const { t } = useTranslation();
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
  // A failed metrics read shows its error at once; once shown, the content never goes back under the skeleton.
  const [revealed, setRevealed] = useState(false);
  if (!revealed && (q.isError || (!q.isPending && firstMergeSettled && setupSettled))) setRevealed(true);
  const ready = revealed;
  return (
    <>
      <PageHeading>{t("overview.title")}</PageHeading>
      {!ready && <OverviewSkeleton tiles={owner ? 7 : 6} />}
      <div hidden={!ready}>
        {me && <FirstMergeCard userId={me.id} onSettled={onFirstMerge} />}
        {owner && <SetupBanner onSettled={onSetup} />}
        {q.isError && !q.data ? (
          <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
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
            <fieldset className="segmented period-switch">
              <legend>{t("overview.period")}</legend>
              {PERIODS.map((p) => (
                <label key={p.id}>
                  <input type="radio" name="overview-period" value={p.id} checked={period === p.id} onChange={() => setPeriod(p.id)} />
                  {t("overview.days", { count: p.days })}
                </label>
              ))}
            </fieldset>
            {q.isError && q.data && (
              <div className="warning overview-stale">
                <p role="alert">{t("overview.stale", { error: errorMessage(t, q.error) })}</p>
                <Button size="sm" onClick={() => void q.refetch()}>{t("app.retry")}</Button>
              </div>
            )}
            {q.data && (
              <div aria-busy={q.isFetching && q.isPlaceholderData} className="overview-body">
                <KpiRow o={q.data} />
                <div className="overview-grid">
                  <AgentHoursChart o={q.data} />
                  <TasksByState o={q.data} />
                  <ActivityFeed o={q.data} />
                </div>
              </div>
            )}
          </>
        )}
        {owner && (
          <div className="overview-grid health">
            <CliLimitsCard />
            <StorageOverviewCard />
            <IntegrationsCard />
          </div>
        )}
      </div>
    </>
  );
}

/** The period switch, the KPI row and the three activity cards, in their real places and columns. */
function OverviewSkeleton({ tiles }: { tiles: 6 | 7 }) {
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
