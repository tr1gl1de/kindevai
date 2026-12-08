import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { OverviewPeriod } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { EmptyState, ErrorState, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useMediaQuery } from "../../ui/useMediaQuery";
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
  const { t } = useTranslation();
  const me = useMe(false).data; // the signed-in user App already loaded; never refetched here
  const owner = me?.role === "owner";
  const [period, setPeriod] = useState<OverviewPeriod>("7d");
  const q = useOverview(period);
  const firstRun = q.data?.projects === 0;
  // KIN-185: on a phone the metrics come first once there are any; the success card and the setup checklist follow.
  const phone = useMediaQuery(PHONE);
  const notices = (
    <>
      {me && <FirstMergeCard userId={me.id} />}
      {owner && <SetupBanner />}
    </>
  );
  // Decided by the viewport alone (not by whether data arrived), so the cards never jump from above to below.
  const noticesAfterKpi = phone && !firstRun;
  return (
    <>
      <PageHeading>{t("overview.title")}</PageHeading>
      {!noticesAfterKpi && notices}
      {q.isError && !q.data ? (
        <>
          <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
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
              <p role="alert">{t("overview.stale", { error: errorMessage(t, q.error) })}</p>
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
            <>
              <KpiSkeleton />
              {noticesAfterKpi && notices}
            </>
          )}
        </>
      )}
      {owner && (
        <div className="overview-grid health">
          {/* KIN-185: limits and integrations pair up in one row; storage, a line per machine, spans the row under them. */}
          <CliLimitsCard />
          <IntegrationsCard />
          <StorageOverviewCard />
        </div>
      )}
    </>
  );
}
