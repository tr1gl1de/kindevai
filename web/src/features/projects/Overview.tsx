import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Blocker, Project, TaskListItem } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Section } from "../../ui/Card";
import { buttonClass } from "../../ui/Button";
import { DataTable, type Column } from "../../ui/DataTable";
import { DescriptionList, type DescriptionItem } from "../../ui/DescriptionList";
import { EmptyState, ErrorState } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import { StatTile, StatTiles } from "../../ui/StatTile";
import { useCappedWait } from "../../ui/useCappedWait";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useProjectAutonomy } from "../autonomy/api";
import { levelLabel } from "../autonomy/result";
import { useProjectIntegrations } from "../integrations/api";
import { useRunners } from "../runners/queries";
import { useTaskCounts, useTasks } from "../tasks/api";
import { AgentTimeValue, TaskStateBadge } from "../tasks/badges";
import { groupWord, type OwnerState } from "../tasks/ownerState";
import { useHolds } from "../tasks/useHolds";
import { useMembers } from "./api";

const RECENT = 5;
/** KIN-182: three short columns fit a card beside the context panel; only phones get cards. */
const RECENT_LIST_BELOW = 480;

/** The first names of a list that may be long; the page behind the link has them all. */
const short = (names: string[]) => names.slice(0, 4).join(", ") + (names.length > 4 ? ` +${names.length - 4}` : "");

/** The groups with a figure of their own; a closed task is in the list only. */
const COUNTED = ["waiting", "working", "preparing", "failed", "done"] as const;

/** The project in one look (KIN-315): its tasks in numbers, what is set up with the way to change it, the latest tasks. */
export function Overview({ project, owner, manages }: { project: Project; owner: boolean; manages: boolean }) {
  const { t } = useTranslation();
  const tasks = useTasks({ projectId: project.id, state: "" });
  const counted = useShownData(useTaskCounts(project.id));
  const read = useShownData(tasks);
  const list = read?.tasks;
  const holds = useHolds();
  // KIN-631: the latest tasks stand under what is set up: both come together, so neither moves the other.
  const reading = useCappedWait(useFirstLoad(tasks, useMembers(project.id, true), useProjectIntegrations(project.id, owner), useRunners(undefined, owner),
    useProjectAutonomy(project.id, manages)) || holds.loading);
  // KIN-627: the server counts every task of the project, with what holds it.
  const n = (state: OwnerState) => {
    const amount = counted && (counted.counts?.[state] ?? 0);
    return { amount, value: amount ?? "—" };
  };
  return (
    <div className="project-overview">
      <section aria-labelledby="project-glance" className="project-kpis">
        <h2 id="project-glance" className="visually-hidden">
          {t("projectPage.glance")}
        </h2>
        <StatTiles>
          {COUNTED.map((state) => <StatTile key={state} label={groupWord(t, state, owner)} {...n(state)} />)}
          <StatTile label={t("tasks.agentTime")} value={read ? <AgentTimeValue ms={read.total.ms} status={read.total.status} /> : "—"} />
        </StatTiles>
      </section>
      {reading ? (
        <Skeleton variant="card" lines={6} />
      ) : (
        <>
          <SetUp project={project} owner={owner} manages={manages} />
          <RecentTasks project={project} tasks={tasks} list={list} counted={counted?.tasks} holds={holds.byTask} manages={manages} />
        </>
      )}
    </div>
  );
}

/** What is set for the project. A member sees who is in it: the rest is read by those who manage the project. */
function SetUp({ project, owner, manages }: { project: Project; owner: boolean; manages: boolean }) {
  const { t } = useTranslation();
  const base = `/projects/${encodeURIComponent(project.id)}`;
  const members = useMembers(project.id, true);
  const integrations = useProjectIntegrations(project.id, owner);
  const runners = useRunners(undefined, owner);
  const autonomy = useProjectAutonomy(project.id, manages);
  const loading = useFirstLoad(members, integrations, runners, autonomy);

  const row = <T,>(key: string, label: string, q: { data: T | undefined; isError: boolean }, value: (data: T) => ReactNode): DescriptionItem => ({
    key,
    label,
    value: q.data === undefined ? <span className="muted">{q.isError ? t("projectPage.notLoaded") : "—"}</span> : value(q.data),
  });
  const items = [
    ...(owner
      ? [
          row("repositories", t("projectPage.repositories"), integrations, (d) => (
            <Link className="tap-link" to={`${base}/repositories`}>
              {short(d.repositories.map((r) => r.fullName)) || t("projectPage.noRepositories")}
            </Link>
          )),
          row("machines", t("projectPage.machines"), runners, (all) => {
            const allowed = all.filter((r) => r.status === "approved" && r.projects.some((x) => x.id === project.id));
            if (allowed.length === 0) {
              return (
                <Link className="tap-link" to="/machines">
                  {t("projectPage.noMachines")}
                </Link>
              );
            }
            return (
              <span className="project-machines">
                {allowed.map((r) => (
                  <Link key={r.id} className="tap-link" to={`/machines/${encodeURIComponent(r.id)}?tab=access`}>
                    {r.hostname}
                  </Link>
                ))}
              </span>
            );
          }),
        ]
      : []),
    ...(manages
      ? [
          row("autonomy", t("projectPage.tab_autonomy"), autonomy, (a) => (
            <span className="project-machines">
              <Link className="tap-link" to={`${base}/autonomy`}>
                {levelLabel(t, a.project)}
              </Link>
              {a.pause && <Badge tone="warning">{t("autonomy.pausedBadge")}</Badge>}
            </span>
          )),
        ]
      : []),
    row("members", t("projectPage.members"), members, (m) => (
      <Link className="tap-link" to={`${base}/members`}>
        {short(m.map((x) => x.login)) || t("members.empty")}
      </Link>
    )),
  ];
  if (loading) return <Skeleton variant="card" lines={owner ? 6 : 2} />;
  return (
    <Section title={t("projectPage.setUp")} className="project-setup">
      <DescriptionList items={items} />
    </Section>
  );
}

function RecentTasks({ project, tasks, list, counted, holds, manages }: { counted: TaskListItem[] | undefined; holds: ReadonlyMap<string, Blocker[]>; project: Project; tasks: ReturnType<typeof useTasks>; list: TaskListItem[] | undefined; manages: boolean }) {
  const { t } = useTranslation();
  // The group the figures counted the task in, unless it has moved on since they were read.
  const group = (x: TaskListItem) => counted?.find((c) => c.id === x.id && c.state === x.state && c.blockReason === x.blockReason)?.group;
  const recent = list && [...list].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt)).slice(0, RECENT);
  const columns: Column<TaskListItem>[] = [
    {
      key: "task",
      header: t("tasks.colTask"),
      linkText: (x) => x.title,
      render: (x) => x.youtrackIssue && <div className="muted">{x.youtrackIssue}</div>,
      className: "cell-main",
    },
    { key: "state", inList: "status", header: t("tasks.colState"), render: (x) => <TaskStateBadge state={x.state} reason={x.blockReason} holds={holds.get(x.id)} group={group(x)} /> },
    { key: "updated", inList: "facts", header: t("projectPage.updated"), render: (x) => <RelativeTime iso={x.updatedAt} />, className: "cell-nowrap" },
  ];
  return (
    <Section title={t("projectPage.recentTasks")}>
      <DataTable
        caption={t("projectPage.recentTasks")}
        columns={columns}
        rows={recent}
        rowKey={(x) => x.id}
        rowHref={(x) => `/tasks/${encodeURIComponent(x.id)}`}
        listBelow={RECENT_LIST_BELOW}
        error={tasks.isError && !list ? <ErrorState message={errorMessage(t, tasks.error)} onRetry={() => void tasks.refetch()} /> : undefined}
        empty={
          <EmptyState title={t("projectPage.noTasks")} mood="none" level={3}
            action={manages && <Link className={buttonClass("secondary", "sm")} to={`/tasks?new=1&projectId=${encodeURIComponent(project.id)}`}>{t("projectPage.newTask")}</Link>} />
        }
      />
      <p>
        <Link to={`/tasks?projectId=${encodeURIComponent(project.id)}&state=all`} className="tap-link">
          {t("projectPage.allTasks")}
        </Link>
      </p>
    </Section>
  );
}
