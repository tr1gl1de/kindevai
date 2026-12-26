import { useEffect, useId, useLayoutEffect, useRef, useState, type Ref } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Blocker, TaskList, TaskListItem, WaitReason } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { DataTable, type Column, DENSE_LIST_BELOW } from "../../ui/DataTable";
import { SelectField } from "../../ui/Field";
import { EmptyState, ErrorState } from "../../ui/feedback";
import { FilterBar } from "../../ui/FilterBar";
import { Icon } from "../../ui/Icon";
import { integrationsIcon, projectsIcon } from "../../ui/icons";
import { Intro } from "../../ui/Intro";
import { RelationCount } from "../../ui/RelationCount";
import { StageTrack } from "../../ui/StageTrack";
import { PageHeader } from "../../ui/PageHeader";
import { Skeleton } from "../../ui/Skeleton";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { useCappedWait } from "../../ui/useCappedWait";
import { useUrlParams } from "../../ui/useUrlParams";
import { whatHolds } from "../blockers/who";
import { useMe } from "../identity/api";
import { useProjects } from "../projects/api";
import { useRequestLimits } from "../request/api";
import { RequestDialog } from "../request/RequestDialog";
import { BY_HOLD, useTaskPages, useTasks } from "./api";
import { AgentTimeValue, TaskStateBadge } from "./badges";
import { groupFromAddress, groupWord, inGroup, OWNER_STATES, ownerState } from "./ownerState";
import { stageOf } from "./stage";
import { useHolds } from "./useHolds";
import "./tasks.css";
import { RelativeTime } from "../../ui/RelativeTime";

/** KIN-277: what is not over — a failed task waits for someone to retry or cancel it, so it stays in view. */
const ACTIVE = "CREATED,ANALYZING,READY,AWAITING_APPROVAL,BLOCKED,RUNNING,VERIFYING,FAILED";
const ALL = "all";

/**
 * Tasks & Executions: the visible projects' tasks, filtered by project and state (kept in the URL). Without a state in
 * the address the list shows the active ones; a server state of an old address opens the group it belongs to.
 */
export function TasksPage() {
  const { t } = useTranslation();
  const [params, changeParams] = useUrlParams();
  const projectId = params.get("projectId") ?? "";
  const rawState = params.get("state") ?? "";
  const state = rawState === ALL ? ALL : groupFromAddress(rawState);
  const projects = useProjects();
  // KIN-627: a group is picked by the server from every task, with what holds it.
  const list = useTaskPages(state && state !== ALL ? { projectId, state: "", group: state } : { projectId, state: state === ALL ? "" : ACTIVE });
  const { byTask: holds, loading: holdsLoading, known } = useHolds();
  const byHold = BY_HOLD.includes(state); // what they hold is told by the blockers alone
  // KIN-631: what holds a task is a second line in its row, and the projects name it: the rows come with both, or without
  // the one that is late.
  const late = useCappedWait(holdsLoading || (projects.isPending && projects.errorUpdateCount === 0));
  const shown = list.data?.tasks ?? [];
  // The next page's failure is said beside its button, not as a list that may be out of date.
  const listFailed = useLoadFailed({ ...list, notApplied: list.isFetchNextPageError });
  const older = useOlderPages(list, `${projectId} ${state}`);
  // No active task: is this the very first one, or are the others finished?
  const noActive = state === "" && list.data?.tasks.length === 0;
  const every = useTasks({ projectId, state: "" }, false, noActive);
  const finished = noActive && (every.data?.tasks.length ?? 0) > 0;
  const names = new Map((projects.data ?? []).map((p) => [p.id, p.name]));
  const owner = useMe(false).data?.role === "owner"; // the signed-in user App already loaded
  const manageable = (projects.data ?? []).filter((p) => p.canStartAgent ?? (p.myRole === "owner" || p.myRole === "project_admin")); // KIN-384

  const setFilter = (key: "projectId" | "state", value: string) => changeParams((p) => (value ? p.set(key, value) : p.delete(key)));
  const filtered = projectId !== "" || (state !== "" && state !== ALL);
  const canCreate = manageable.length > 0;
  useRequestLimits(); // so that the form opens at once
  // KIN-182: New task is the header's primary action; the form is a dialog, the same one as on the board (KIN-369).
  // The palette's "New task" (KIN-283) asks for it in the address.
  const [opened, setCreating] = useState(false);
  const asked = params.has("new");
  const creating = opened || (asked && canCreate);
  const empty = !filtered && !finished && list.data?.tasks.length === 0; // the empty state offers New task itself
  const newButton = useRef<HTMLButtonElement>(null); // the header's button, or the empty state's
  // When the form closes (created or cancelled), focus returns to New task: the empty state's button may give way to the
  // header's once the first task arrives, so it waits for whichever is there.
  const returnFocus = useRef<"created" | "cancelled" | null>(null);
  const close = (created: boolean) => {
    returnFocus.current = created ? "created" : "cancelled";
    setCreating(false);
    if (asked) changeParams((p) => p.delete("new"));
  };
  useEffect(() => {
    if (!returnFocus.current || creating || !newButton.current) return;
    newButton.current.focus();
    if (returnFocus.current === "cancelled" || empty === false) returnFocus.current = null;
  }, [creating, empty]);

  return (
    <>
      <PageHeader
        title={t("tasks.title")}
        action={
          canCreate && !creating && !empty && (
            <Button ref={newButton} variant="primary" onClick={() => setCreating(true)}>
              {t("tasks.new")}
            </Button>
          )
        }
      />
      <Intro text={t("tasks.intro")} more={t("tasks.totalHint")} />
      {!canCreate && !!projects.data?.length && <p className="muted">{t("tasks.createAsk")}</p>}
      {creating && (
        <RequestDialog target={{ kind: "task", projects: manageable, projectId: projectId || undefined }} onClose={close} />
      )}
      {/* With no task at all there is nothing to filter or to add up (Carbon, empty states). */}
      {!empty && <div className="task-filters"><FilterBar
        label={t("tasks.filters")}
        named={[names.get(projectId), state && (state === ALL ? t("tasks.allStates") : groupWord(t, state, owner))].filter((x) => !!x) as string[]}
        active={[projectId, state].filter(Boolean).length}
        onClear={() => changeParams((p) => ["projectId", "state"].forEach((k) => p.delete(k)))}
      >
        <SelectField label={t("tasks.filterProject")} value={projectId} onChange={(e) => setFilter("projectId", e.target.value)}>
          <option value="">{t("tasks.allProjects")}</option>
          {(projects.data ?? []).map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </SelectField>
        <SelectField label={t("tasks.filterState")} value={state} onChange={(e) => setFilter("state", e.target.value)}>
          <option value="">{t("tasks.activeStates")}</option>
          <option value={ALL}>{t("tasks.allStates")}</option>
          {OWNER_STATES.map((s) => (
            <option key={s} value={s}>
              {groupWord(t, s, owner)}
            </option>
          ))}
        </SelectField>
      </FilterBar>
        {list.data && !listFailed && list.data.total.status !== "none" && <AgentTimeSummary total={list.data.total} />}
      </div>}
      {list.isPending || late || (byHold && holdsLoading) || (noActive && every.isLoading) ? (
        <Skeleton variant="table" columns={4} />
      ) : listFailed || !list.data ? (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      ) : (
        <>
          {byHold && !known && <p className="muted">{t("tasks.holdsUnknown")}</p>}
          {shown.length === 0 ? (
            finished ? (
              <EmptyState title={t("tasks.emptyActive")} action={<Button onClick={() => setFilter("state", ALL)}>{t("tasks.showAll")}</Button>}>
                <p>{t("tasks.emptyActiveText")}</p>
              </EmptyState>
            ) : (
              <EmptyState
                title={t(filtered ? "tasks.emptyFiltered" : "tasks.emptyAll")}
                action={
                  !filtered && !creating && (
                    <NoTasksActions canCreate={canCreate} owner={owner} newRef={newButton} onNew={() => setCreating(true)} />
                  )
                }
              >
                <p>{t(filtered ? "tasks.emptyFilteredText" : creating ? "tasks.emptyCreating" : owner && manageable.length === 0 ? "tasks.emptyNoProject" : "tasks.emptyAllText")}</p>
              </EmptyState>
            )
          ) : (
            <div ref={older.listRef}>
              <TaskTable items={shown} names={names} holds={holds} />
            </div>
          )}
          <output className="visually-hidden">
            {older.added > 0 ? t("tasks.added", { count: older.added }) : ""}
          </output>
          {list.hasNextPage && (
            <div className="section stack">
              <p className="muted">{t("tasks.truncated", { count: shown.length })}</p>
              {older.error !== null && <ErrorState message={errorMessage(t, older.error)} />}
              <div>
                <Button loading={list.isFetchingNextPage} onClick={() => void older.more()}>
                  {t("tasks.showMore")}
                </Button>
              </div>
            </div>
          )}
        </>
      )}
    </>
  );
}

/**
 * "Show older tasks" (KIN-627): the focus goes on to the first task it brought, the button may be gone; how many came
 * is said. A failure stays until a retry succeeds or the filter changes: a poll of the first page does not put it away.
 */
function useOlderPages(list: ReturnType<typeof useTaskPages>, filter: string) {
  const [last, setLast] = useState<{ filter: string; added: string[]; error: unknown }>({ filter, added: [], error: null });
  const listRef = useRef<HTMLDivElement>(null);
  const focusOn = useRef<string | null>(null);
  if (last.filter !== filter) setLast({ filter, added: [], error: null }); // another filter: nothing of the old one is said
  useLayoutEffect(() => {
    if (!focusOn.current) return;
    const link = listRef.current?.querySelector<HTMLElement>(`a[href$="/tasks/${encodeURIComponent(focusOn.current)}"]`);
    if (!link) return; // not drawn yet
    focusOn.current = null;
    link.focus();
  });
  const more = async () => {
    const before = new Set(list.data?.tasks.map((x) => x.id));
    const r = await list.fetchNextPage();
    if (r.isError) {
      setLast({ filter, added: [], error: r.error });
      return;
    }
    const added = (r.data?.tasks ?? []).map((x) => x.id).filter((id) => !before.has(id));
    focusOn.current = added[0] ?? null;
    setLast({ filter, added, error: null });
  };
  return { listRef, more, added: last.added.length, error: last.error };
}

/** KIN-182, KIN-684: the filter's agent time, at the end of the filters' own row; nothing where no agent worked. */
function AgentTimeSummary({ total }: { total: TaskList["total"] }) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <section className="task-total" aria-labelledby={id}>
      <p className="task-total-line">
        <span id={id} className="task-total-label">
          {t("tasks.totalTitle")}
        </span>{" "}
        <span className="task-total-value">
          <AgentTimeValue ms={total.ms} status={total.status} />
        </span>
      </p>
      {total.status === "incomplete" && <p className="small">{t("tasks.incompleteHint")}</p>}
    </section>
  );
}

function TaskTable({ items, names, holds }: { items: TaskListItem[]; names: Map<string, string>; holds: ReadonlyMap<string, Blocker[]> }) {
  const { t } = useTranslation();
  const columns: Column<TaskListItem>[] = [
    {
      key: "task",
      header: t("tasks.colTask"),
      linkText: (task) => task.title,
      render: (task) => keyLine(t, task, holds.get(task.id)),
      sortValue: (task) => task.title,
      className: "cell-main",
    },
    {
      key: "project",
      inList: "facts",
      className: "cell-clip",
      header: t("tasks.colProject"),
      render: (task) => names.get(task.projectId) ?? task.projectId,
      sortValue: (task) => names.get(task.projectId) ?? task.projectId,
    },
    {
      key: "state",
      inList: "status",
      header: t("tasks.colState"),
      render: (task) => (
        <>
          <TaskStateBadge state={task.state} reason={task.blockReason} holds={holds.get(task.id)} group={task.group} />
          <WhyWaits reason={task.blockReason} holds={holds.get(task.id)} />
          <RowStage task={task} holds={holds.get(task.id)} />
        </>
      ),
      sortValue: (task) => OWNER_STATES.indexOf(inGroup(ownerState(task.state, { reason: task.blockReason, holds: holds.get(task.id) }), task.group).state),
    },
    // KIN-684: the plan's version and the calendar time are on the task's page.
    {
      key: "agentTime",
      className: "cell-nowrap",
      header: t("tasks.colAgentTime"),
      render: (task) => (task.time.agentStatus === "none" ? <Nothing name={t("tasks.work_none")} />
        : <AgentTimeValue ms={task.time.agentMs} status={task.time.agentStatus} />),
      sortValue: (task) => task.time.agentMs,
    },
    {
      key: "created",
      inList: "facts",
      hideBelow: 880,
      className: "cell-nowrap",
      header: t("tasks.colCreated"),
      render: (task) => <RelativeTime iso={task.createdAt} />,
      sortValue: (task) => task.createdAt,
    },
  ];
  return (
    <div className="section">
      <DataTable
        caption={t("tasks.title")}
        columns={columns}
        rows={items}
        rowKey={(task) => task.id}
        rowHref={(task) => `/tasks/${encodeURIComponent(task.id)}`}
        listBelow={DENSE_LIST_BELOW}
      />
    </div>
  );
}

/** No value: a dash to look past, and what it means for a screen reader. */
function Nothing({ name }: { name: string }) {
  return (
    <span className="muted">
      <span aria-hidden="true">—</span>
      <span className="visually-hidden">{name}</span>
    </span>
  );
}

/** Under the title: the issue the task came from and how many cards it is linked with; nothing when there is neither. */
function keyLine(t: TFunction, task: TaskListItem, holds?: Blocker[]) {
  // The cards the line under the state already names are not counted again (the board's cards do the same).
  const named = whatHolds(t, holds).lead?.kind === "dependency";
  const links = task.relations && { ...task.relations, blockedBy: named ? undefined : task.relations.blockedBy };
  const linked = !!links && !!(links.parent || links.blockedBy || links.blocks || links.subtasks?.total);
  if (!task.youtrackIssue && !linked) return undefined;
  return (
    <div className="muted">
      {task.youtrackIssue}
      {linked && <> <RelationCount {...links} /></>}
    </div>
  );
}

/** Where the task is, short. A finished one is the state's word alone; how it goes there is the badge's to say. */
function RowStage({ task, holds }: { task: TaskListItem; holds?: Blocker[] }) {
  const stage = stageOf(task, holds);
  if (!stage || stage === "done") return null;
  return (
    <div className="task-row-stage">
      <StageTrack compact at={stage} />
    </div>
  );
}

/** What a task waits for, under its state: what holds it, or the reason alone. */
function WhyWaits({ reason, holds }: { reason?: WaitReason; holds?: Blocker[] }) {
  const { t } = useTranslation();
  const what = whatHolds(t, holds).what || (reason && t(`tasks.block_${reason}`));
  return what ? <div className="muted small">{what}</div> : null;
}

/** The empty task list's next steps (KIN-162): create a task here, connect YouTrack, or first create a project. */
function NoTasksActions({ canCreate, owner, newRef, onNew }: {
  canCreate: boolean;
  owner: boolean;
  newRef: Ref<HTMLButtonElement>;
  onNew: () => void;
}) {
  const { t } = useTranslation();
  return (
    <>
      {canCreate && (
        <Button ref={newRef} variant="primary" onClick={onNew}>
          {t("tasks.emptyNew")}
        </Button>
      )}
      {owner && !canCreate && (
        <Link className={buttonClass("primary")} to="/projects">
          <Icon of={projectsIcon} />
          {t("tasks.emptyCreateProject")}
        </Link>
      )}
      {owner && canCreate && (
        <Link className={buttonClass()} to="/integrations">
          <Icon of={integrationsIcon} />
          {t("tasks.emptyYouTrack")}
        </Link>
      )}
    </>
  );
}
