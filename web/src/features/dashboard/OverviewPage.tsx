import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { OverviewPeriod } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { EmptyState, ErrorState, PageHeading } from "../../ui/feedback";
import { coreErrorMessage } from "../../ui/coreErrors";
import { Skeleton } from "../../ui/Skeleton";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { loadFullCatalogue } from "../../i18n";
import { useMe } from "../identity/api";
import { useAgentQueues } from "../queues/api";
import { SetupBanner } from "../setup/SetupBanner";
import { useKeptFiles, useOverview, useWaitingItems } from "./api";
import { SHOWN, useAlertTexts, WaitingCard } from "./WaitingCard";
import { useOnDemand } from "./useOnDemand";
import { WORKING_POLL_MS, WorkingCard } from "./WorkingCard";
import "./dashboard.css";

const PATIENCE_MS = 3000;
const loadDetails = () => import("./details");

/**
 * Home (KIN-158, KIN-273, KIN-680). Open, what is needed at once: what waits for me, what runs now and the notices.
 * Folded into one stack, each with its summary in the heading: what failed or finished since my last visit, the Owner's capacity (open by itself while something is wrong), the period's metrics, agent
 * hours, tasks by state, the integrations that are fine (Owner) and recent activity. The choice is remembered per
 * person. An installation without projects shows the setup checklist instead of a grid of zeros.
 */
export function OverviewPage() {
  const { t, i18n } = useTranslation();
  const me = useMe(false).data; // the signed-in user App already loaded; never refetched here
  const owner = me?.role === "owner";
  const [period, setPeriod] = useState<OverviewPeriod>("7d");
  const q = useOverview(period);
  const firstRun = q.data?.projects === 0;
  const waiting = useWaitingItems(owner);
  const hasAlert = waiting.items.slice(0, SHOWN).some((i) => i.alert);
  const alertText = useAlertTexts(hasAlert);
  const queues = useAgentQueues(WORKING_POLL_MS);
  const [since, setSince] = useState<string>(); // KIN-584: what waits since then is marked new
  const [newsSettled, setNewsSettled] = useState(!me);
  const onNews = useCallback(() => setNewsSettled(true), []);

  // KIN-187: the content shows in one step, once what decides its height is known; until then a skeleton of the whole
  // page holds the place, so nothing moves while it loads.
  const [firstMergeSettled, setFirstMergeSettled] = useState(!me);
  const [setupSettled, setSetupSettled] = useState(!owner);
  const [capacitySettled, setCapacitySettled] = useState(!owner);
  const [integrationsSettled, setIntegrationsSettled] = useState(!owner);
  const [startsSettled, setStartsSettled] = useState(!owner);
  const onFirstMerge = useCallback(() => setFirstMergeSettled(true), []);
  const onSetup = useCallback(() => setSetupSettled(true), []);
  const onCapacity = useCallback(() => setCapacitySettled(true), []);
  const onIntegrations = useCallback(() => setIntegrationsSettled(true), []);
  const onStarts = useCallback(() => setStartsSettled(true), []);
  const listsLoading = useFirstLoad(waiting.approvals, waiting.blockers, waiting.alerts, queues);
  const kept = useKeptFiles(me !== undefined);
  const keptFiles = (kept.data?.files ?? 0) > 0;
  // KIN-297: only for the weeks after an upgrade from a version without retention, so the notice and its strings are not
  // in the first load; null: they did not arrive, and the page goes on without them.
  const loadNotice = useCallback(() => Promise.all([import("./KeptFilesNotice"), loadFullCatalogue(i18n)]).then(([m]) => m), [i18n]);
  const notice = useOnDemand(loadNotice, keptFiles).got;
  const keptSettled = !me || kept.isError || (kept.data !== undefined && (!keptFiles || notice !== undefined));
  const details = useOnDemand(loadDetails);
  const missing = details.got === null && <ErrorState message={t("errors.network")} onRetry={details.retry} />;
  const settled =
    setupSettled && ((firstMergeSettled && capacitySettled && integrationsSettled && startsSettled) || details.got === null) && keptSettled && !listsLoading && (newsSettled || firstRun || details.got === null) &&
    details.got !== undefined && (!hasAlert || alertText !== undefined);
  // A failed metrics read shows its error at once; once shown, the content never goes back under the skeleton.
  const [ready, setReady] = useState(false);
  if (!ready && (q.isError || (!q.isPending && settled))) setReady(true);
  // One slow answer does not hold back the rest for long: its card shows its own placeholder.
  useEffect(() => {
    const id = setTimeout(() => setReady(true), PATIENCE_MS);
    return () => clearTimeout(id);
  }, []);

  /** A block of the stack: folded, the person's choice remembered. */
  const fold = (name: string) => ({ rememberAs: me ? `overview.${name}.${me.id}` : undefined });

  const setup = (
    <SetupBanner
      onSettled={onSetup}
      primary={firstRun || waiting.items.length === 0}
      fallback={firstRun && <NoProjects owner />}
    />
  );
  return (
    <>
      {/* Not a PageHeader: the heading's action arrives with the content, the heading stays the same element. */}
      <div className="page-head">
        <PageHeading>{t("overview.title")}</PageHeading>
        {ready && details.got && <details.got.ProjectChatEntry />}
      </div>
      {!ready && <OverviewSkeleton owner={owner} />}
      <div className="overview" hidden={!ready}>
        {firstRun && (owner ? setup : <NoProjects />)}
        {(!firstRun || waiting.items.length > 0) && (
          <WaitingCard waiting={waiting} owner={owner} alertText={alertText} since={since} primary={!firstRun} />
        )}
        {!firstRun && <WorkingCard />}
        {/* The checklist and the notices come after what waits and runs, on every screen. */}
        {!firstRun && owner && setup}
        {!firstRun && owner && details.got && <details.got.IntegrationsCard part="attention" onSettled={onIntegrations} />}
        {me && details.got && <details.got.FirstMergeCard userId={me.id} onSettled={onFirstMerge} />}
        {owner && details.got && <details.got.MemberStartsNotice onSettled={onStarts} />}
        {kept.data && notice && <notice.KeptFilesNotice kept={kept.data} />}
        {firstRun ? (
          owner && (
            <>
              {details.got && <details.got.CapacityCard onSettled={onCapacity} optional />}
              {details.got ? <details.got.IntegrationsCard onSettled={onIntegrations} /> : missing}
            </>
          )
        ) : (
          <>
            {/* KIN-643: what is read now and then; each block says in its heading whether it is worth opening. */}
            <div className="section-stack">
              {me && details.got && (
                <details.got.SinceVisit userId={me.id} waiting={waiting} shown={ready} onSince={setSince} onSettled={onNews} />
              )}
              {owner && details.got && <details.got.CapacityCard onSettled={onCapacity} fold={fold("capacity")} />}
              {details.got && (
                <details.got.KpiCard period={period} onPeriod={setPeriod} busy={q.isFetching && q.isPlaceholderData} o={q.data} failed={q.isError} fold={fold("metrics")}>
                  {q.isError && !q.data && <ErrorState message={coreErrorMessage(t, q.error)} onRetry={() => void q.refetch()} />}
                  {q.isError && q.data && (
                    <div className="warning overview-stale">
                      <p role="alert">{t(q.notApplied ? "app.notApplied" : "overview.stale", { error: coreErrorMessage(t, q.error) })}</p>
                      <Button size="sm" onClick={() => void q.refetch()}>{t("app.retry")}</Button>
                    </div>
                  )}
                  {q.data && <details.got.KpiRow o={q.data} />}
                </details.got.KpiCard>
              )}
              {q.data && details.got && <details.got.AgentHoursChart o={q.data} quiet={q.notApplied} fold={fold("hours")} />}
              {q.data && details.got && <details.got.TasksByState o={q.data} quiet={q.notApplied} fold={fold("states")} />}
              {owner && details.got && <details.got.IntegrationsCard part="healthy" fold={fold("integrations")} />}
              {q.data && details.got && <details.got.ActivityFeed o={q.data} quiet={q.notApplied} fold={fold("activity")} />}
            </div>
            {missing}
          </>
        )}
      </div>
    </>
  );
}

/** No project yet: the Owner's way to the setup guide, or whom a member asks. */
function NoProjects({ owner }: { owner?: boolean }) {
  const { t } = useTranslation();
  return (
    <EmptyState title={t("overview.noProjectsTitle")}>
      <p>{t(owner ? "overview.noProjectsOwner" : "overview.noProjectsMember")}</p>
      {owner && <Link className={buttonClass("primary")} to="/setup">{t("overview.openSetup")}</Link>}
    </EmptyState>
  );
}

/** The blocks in their places: waiting, working and the stack of folded ones. */
function OverviewSkeleton({ owner }: { owner: boolean }) {
  const { t } = useTranslation();
  return (
    <div className="overview" aria-busy="true">
      <p className="visually-hidden">{t("overview.loadingMetrics")}</p>
      <Skeleton variant="card" lines={6} />
      <Skeleton variant="card" lines={5} />
      <Skeleton variant="card" lines={owner ? 6 : 4} />
    </div>
  );
}
