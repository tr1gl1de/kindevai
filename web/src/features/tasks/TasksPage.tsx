import { useEffect, useId, useRef, useState, type Ref } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { AgentTime, Blocker, TaskList, TaskListItem, WaitReason } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { DataTable, type Column, DENSE_LIST_BELOW } from "../../ui/DataTable";
import { SelectField } from "../../ui/Field";
import { EmptyState, ErrorState } from "../../ui/feedback";
import { FilterBar } from "../../ui/FilterBar";
import { Icon } from "../../ui/Icon";
import { integrationsIcon, projectsIcon } from "../../ui/icons";
import { Intro } from "../../ui/Intro";
import { PageHeader } from "../../ui/PageHeader";
import { Skeleton } from "../../ui/Skeleton";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { useUrlParams } from "../../ui/useUrlParams";
import { whatHolds } from "../blockers/who";
import { useMe } from "../identity/api";
import { useProjects } from "../projects/api";
import { useRequestLimits } from "../request/api";
import { RequestDialog } from "../request/RequestDialog";
import { useTasks } from "./api";
import { AgentTimeValue, CalendarValue, TaskStateBadge } from "./badges";
import { groupFromAddress, groupWord, OWNER_STATES, ownerState, SERVER_STATES } from "./ownerState";
import { useHolds } from "./useHolds";
import "./tasks.css";
import { RelativeTime } from "../../ui/RelativeTime";

/** KIN-277: what is not over — a failed task waits for someone to retry or cancel it, so it stays in view. */
const ACTIVE = [...new Set(OWNER_STATES.filter((s) => s !== "done" && s !== "closed").flatMap((s) => SERVER_STATES[s]))].join(",");
const ALL = "all";
/** The groups whose tasks the server's state alone does not tell: what holds a task decides (KIN-590). */
const BY_HOLD: readonly string[] = ["preparing", "waiting", "working"];

/** The agent time of the tasks shown, for a filter the server cannot add up. */
function totalOf(tasks: TaskListItem[]): AgentTime {
  const has = (s: AgentTime["status"]) => tasks.some((x) => x.time.agentStatus === s);
  return {
    ms: tasks.reduce((sum, x) => sum + x.time.agentMs, 0),
    status: has("incomplete") ? "incomplete" : has("running") ? "running" : has("complete") ? "complete" : "none",
  };
}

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
  const list = useTasks({ projectId, state: state === ALL ? "" : state ? SERVER_STATES[state].join(",") : ACTIVE });
  const { byTask: holds, loading: holdsLoading, known } = useHolds();
  const byHold = BY_HOLD.includes(state);
  const shown = (list.data?.tasks ?? []).filter((x) => !byHold || ownerState(x.state, { reason: x.blockReason, holds: holds.get(x.id) }).state === state);
  const listFailed = useLoadFailed(list);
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
      {!empty && <FilterBar
        label={t("tasks.filters")}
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
      </FilterBar>}
      {list.isPending || (byHold && holdsLoading) || (noActive && every.isLoading) ? (
        <Skeleton variant="table" columns={4} />
      ) : listFailed || !list.data ? (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      ) : (
        <>
          {!empty && <AgentTimeSummary total={byHold ? totalOf(shown) : list.data.total} partial={byHold && (list.data.truncated || !known)} />}
          {/* The group is picked from what the server listed: what that leaves out is said, never silently missing. */}
          {list.data.truncated && (
            <p className="muted">
              {t(byHold ? "tasks.truncatedGroup" : "tasks.truncated", { count: list.data.tasks.length })}{" "}
              {state === "waiting" && <Link to="/inbox" className="tap-link">{t("nav.inbox")}</Link>}
            </p>
          )}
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
            <TaskTable items={shown} names={names} holds={holds} />
          )}
        </>
      )}
    </>
  );
}

/** `partial`: the list may miss tasks of the filter, so the time is of those shown only. */
/** KIN-182: the filter's agent time as a compact summary line above the list (it was a card that pushed the list down). */
function AgentTimeSummary({ total, partial }: { total: TaskList["total"]; partial?: boolean }) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <section className="task-total" aria-labelledby={id}>
      <p className="task-total-line">
        <span id={id} className="task-total-label">
          {t(partial ? "tasks.totalShown" : "tasks.totalTitle")}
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
      render: (task) => task.youtrackIssue && <div className="muted">{task.youtrackIssue}</div>,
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
          <TaskStateBadge state={task.state} reason={task.blockReason} holds={holds.get(task.id)} />
          <WhyWaits reason={task.blockReason} holds={holds.get(task.id)} />
        </>
      ),
      sortValue: (task) => OWNER_STATES.indexOf(ownerState(task.state, { reason: task.blockReason, holds: holds.get(task.id) }).state),
    },
    // KIN-182: beside the context panel (1440 px) and on a tablet the plan, created and calendar columns drop out first.
    { key: "revision", header: t("tasks.colRevision"), render: (task) => task.planRevision || "—", hideBelow: 1000, className: "cell-nowrap" },
    {
      key: "agentTime",
      className: "cell-nowrap",
      header: t("tasks.colAgentTime"),
      render: (task) => <AgentTimeValue ms={task.time.agentMs} status={task.time.agentStatus} />,
      sortValue: (task) => task.time.agentMs,
    },
    { key: "calendar", header: t("tasks.colCalendar"), render: (task) => <CalendarValue time={task.time} />, hideBelow: 1100, className: "cell-nowrap" },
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
