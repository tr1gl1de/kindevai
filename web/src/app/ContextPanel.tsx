import { lazy, Suspense, type ReactNode, type Ref } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { StorageLevel } from "../api/types";
import { AvailabilityBadge } from "../features/runners/AvailabilityBadge";
import { useRunners, useStorageOverview } from "../features/runners/queries";
import { useTask } from "../features/tasks/api";
import { currentRun, type CurrentRun } from "../features/tasks/currentRun";
import { LevelBadge } from "../ui/Badge";
import { Loading } from "../ui/feedback";
import { Name } from "../ui/CliText";
import { agentLabel } from "../features/demo/labels";

// CLI limits (KIN-143) load with the panel's first runner, not with the app shell (bundle budget, KIN-161).
const CliUsageCompact = lazy(() => import("../features/runners/CliUsage").then((m) => ({ default: m.CliUsageCompact })));
const UsageIndicator = lazy(() => import("../features/runners/CliUsage").then((m) => ({ default: m.UsageIndicator })));

/** How often the runner card refreshes runner liveness while it is shown. */
const RUNNER_REFRESH_MS = 30_000;

/**
 * The context panel (KIN-136): what the page puts there (ContextPanelContent) and, always, the runner status of the
 * current task — or an overview of the runners when no task is open. The shell decides where it shows.
 */
export function ContextPanel({ taskId, isOwner, children, ref, slotRef }: {
  taskId: string | null;
  isOwner: boolean;
  children?: ReactNode;
  ref?: Ref<HTMLElement>;
  /** Receives the slot element; the shell provides it to the page (ContextPanelSlotContext) so pages can portal in. */
  slotRef?: Ref<HTMLDivElement>;
}) {
    const { t } = useTranslation();
    return (
      <aside ref={ref} id="context-panel" className="context-panel" aria-label={t("workspace.panel")} tabIndex={-1}>
        {children}
        <div ref={slotRef} className="context-slot" />
        <RunnerStatusCard taskId={taskId} isOwner={isOwner} />
      </aside>
    );
}

function RunnerStatusCard({ taskId, isOwner }: { taskId: string | null; isOwner: boolean }) {
  const { t } = useTranslation();
  return (
    <section className="card runner-status" aria-labelledby="runner-status-title">
      <h2 id="runner-status-title" className="panel-title">
        {t("workspace.runnerStatus")}
      </h2>
      {taskId ? (
        <TaskRunner taskId={taskId} isOwner={isOwner} />
      ) : isOwner ? (
        <RunnersOverview />
      ) : (
        <p className="muted small">{t("workspace.pickTask")}</p>
      )}
    </section>
  );
}

function TaskRunner({ taskId, isOwner }: { taskId: string; isOwner: boolean }) {
  const { t } = useTranslation();
  const task = useTask(taskId);
  if (task.isPending) return <Loading />;
  if (task.isError) return <p className="muted small">{t("workspace.taskError")}</p>;
  const run = task.data ? currentRun(task.data) : null;
  if (!run) return <p className="muted small">{t("workspace.notStarted")}</p>;
  return (
    <dl className="runner-facts">
      <dt>{t("workspace.runner")}</dt>
      <dd>{isOwner ? <OwnerRunner id={run.runnerId} /> : <code>{run.runnerId}</code>}</dd>
      <dt>{t("workspace.attempt")}</dt>
      <dd>{t(run.live ? "workspace.attemptLive" : "workspace.attemptN", { n: run.attempt })}</dd>
      {run.step && (
        <>
          <dt>{t("workspace.step")}</dt>
          <dd>{run.step}</dd>
        </>
      )}
      {run.agent && (
        <>
          <dt>{t("workspace.cli")}</dt>
          <dd>{agentLabel(t, cliLabel(run) ?? "")}</dd>
        </>
      )}
      {isOwner && (
        <>
          <dt>{t("workspace.disk")}</dt>
          <dd>
            <DiskLevel runnerId={run.runnerId} />
          </dd>
          <dt>{t("cliUsage.panelLabel")}</dt>
          <dd>
            <RunnerLimits id={run.runnerId} cli={run.agent} />
          </dd>
        </>
      )}
    </dl>
  );
}

const cliLabel = (run: CurrentRun) => (run.model ? `${run.agent} · ${run.model}` : run.agent);

/** Runner details are an Owner-only API: name with a link and the liveness badge. */
function OwnerRunner({ id }: { id: string }) {
  const runners = useRunners(RUNNER_REFRESH_MS);
  const r = runners.data?.find((x) => x.id === id);
  if (!r) return <code>{id}</code>;
  return (
    <span className="runner-name">
      <Link to={`/runners/${encodeURIComponent(r.id)}`}><Name>{r.hostname || r.id}</Name></Link> <AvailabilityBadge availability={r.availability} />
    </span>
  );
}

/** The runner's CLI limits (KIN-143), from the Owner-only runner list the card already polls. */
function RunnerLimits({ id, cli }: { id: string; cli?: string }) {
  const { t } = useTranslation();
  const runners = useRunners(RUNNER_REFRESH_MS);
  const r = runners.data?.find((x) => x.id === id);
  if (!r) return <span className="muted">{t("cliUsage.none")}</span>;
  return (
    <Suspense fallback={null}>
      <CliUsageCompact snapshots={r.usage ?? []} cli={cli} />
    </Suspense>
  );
}

const LEVEL_ORDER: StorageLevel[] = ["ok", "warning", "high", "critical"];

/** The worst storage level of the runner's volumes (Storage Overview, Owner only). */
function DiskLevel({ runnerId }: { runnerId: string }) {
  const { t } = useTranslation();
  const overview = useStorageOverview(true);
  const volumes = overview.data?.machines.find((m) => m.kind === "runner" && m.id === runnerId)?.volumes ?? [];
  if (!volumes.length) return <span className="muted">{t("workspace.diskUnknown")}</span>;
  const worst = volumes.reduce<StorageLevel>(
    (w, v) => (LEVEL_ORDER.indexOf(v.level) > LEVEL_ORDER.indexOf(w) ? v.level : w),
    "ok",
  );
  return <LevelBadge level={worst}>{t(`storage.level_${worst}`)}</LevelBadge>;
}

/** No task open: how many runners are online, each with its badge (Owner). */
function RunnersOverview() {
  const { t } = useTranslation();
  const runners = useRunners(RUNNER_REFRESH_MS);
  if (runners.isPending) return <Loading />;
  const list = (runners.data ?? []).filter((r) => r.status === "approved");
  if (!list.length) return <p className="muted small">{t("workspace.noRunners")}</p>;
  const online = list.filter((r) => r.availability === "online").length;
  return (
    <>
      <p className="small">{t("workspace.runnersOnline", { online, total: list.length })}</p>
      <ul className="runner-list">
        {list.map((r) => (
          // KIN-179: name and status on one line, CLI limits under them, aligned from row to row.
          <li key={r.id}>
            <Link className="runner-name" to={`/runners/${encodeURIComponent(r.id)}`}><Name>{r.hostname || r.id}</Name></Link>
            <AvailabilityBadge availability={r.availability} />
            <span className="runner-usage">
              <Suspense fallback={null}>
                <UsageIndicator snapshots={r.usage} spellNone />
              </Suspense>
            </span>
          </li>
        ))}
      </ul>
    </>
  );
}
