import { useEffect, useId, useRef, useState, type FormEvent, type Ref } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import type { Project, TaskList, TaskListItem, TaskState } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { DataTable, type Column, DENSE_LIST_BELOW } from "../../ui/DataTable";
import { SelectField, TextField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { FilterBar } from "../../ui/FilterBar";
import { Icon } from "../../ui/Icon";
import { integrationsIcon, projectsIcon } from "../../ui/icons";
import { Intro } from "../../ui/Intro";
import { PageHeader } from "../../ui/PageHeader";
import { Skeleton } from "../../ui/Skeleton";
import { errorMessage, validationMessage } from "../../ui/errors";
import { focusFirstField, useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useUrlParams } from "../../ui/useUrlParams";
import { isApiError } from "../../api/client";
import { useMe } from "../identity/api";
import { useProjects } from "../projects/api";
import { useCreateTask, useTasks } from "./api";
import { RepositoryField } from "./RepositoryField";
import { AgentTimeValue, CalendarValue, TaskStateBadge } from "./badges";
import "./tasks.css";
import { RelativeTime } from "../../ui/RelativeTime";

export const taskStates: TaskState[] = ["CREATED", "ANALYZING", "READY", "AWAITING_APPROVAL", "RUNNING", "VERIFYING",
  "BLOCKED", "COMPLETED", "FAILED", "CANCELLED"];

/** KIN-277: what is not over — a failed task waits for someone to retry or cancel it, so it stays in view. */
const ACTIVE = taskStates.filter((s) => s !== "COMPLETED" && s !== "CANCELLED").join(",");
const ALL = "all";

/**
 * Tasks & Executions: the visible projects' tasks, filtered by project and state (kept in the URL). Without a state in
 * the address the list shows the active ones.
 */
export function TasksPage() {
  const { t } = useTranslation();
  const [params, changeParams] = useUrlParams();
  const projectId = params.get("projectId") ?? "";
  const rawState = params.get("state") ?? "";
  const state = rawState === ALL || (taskStates as string[]).includes(rawState) ? (rawState as TaskState | typeof ALL) : "";
  const projects = useProjects();
  const list = useTasks({ projectId, state: state === ALL ? "" : state || ACTIVE });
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
  // KIN-182: New task is the header's primary action; the form opens at the top of the page, not under the list.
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
      {creating && <CreateTask projects={manageable} preselect={projectId} onClose={close} />}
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
          {taskStates.map((s) => (
            <option key={s} value={s}>
              {t(`tasks.state_${s}`)}
            </option>
          ))}
        </SelectField>
      </FilterBar>}
      {list.isPending || (noActive && every.isLoading) ? (
        <Skeleton variant="table" columns={4} />
      ) : list.isError ? (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      ) : (
        <>
          {!empty && <AgentTimeSummary total={list.data.total} />}
          {list.data.tasks.length === 0 ? (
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
            <TaskTable items={list.data.tasks} names={names} />
          )}
        </>
      )}
    </>
  );
}

/** KIN-182: the filter's agent time as a compact summary line above the list (it was a card that pushed the list down). */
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

function TaskTable({ items, names }: { items: TaskListItem[]; names: Map<string, string> }) {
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
          <TaskStateBadge state={task.state} />
          {task.blockReason && <div className="muted small">{t(`tasks.block_${task.blockReason}`)}</div>}
        </>
      ),
      sortValue: (task) => taskStates.indexOf(task.state),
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

const fields = ["title"] as const;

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

/** Manual task in a project the user manages (Owner or project admin); it closes once created or cancelled. */
function CreateTask({ projects, preselect, onClose }: { projects: Project[]; preselect: string; onClose: (created: boolean) => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const create = useCreateTask();
  const navigate = useNavigate();
  const [title, setTitle] = useState("");
  const [projectId, setProjectId] = useState(projects.some((p) => p.id === preselect) ? preselect : (projects[0]?.id ?? ""));
  const [repository, setRepository] = useState("");
  const [formError, setFormError] = useState<string>();
  const { errors, show, clear, register } = useFieldErrors(fields);
  const formId = useId();
  useEffect(() => focusFirstField(formId), [formId]); // opened on demand: the title field takes focus

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setFormError(undefined);
    if (!title.trim()) {
      show({ title: t("form.required") });
      return;
    }
    create.mutate(
      { projectId, title: title.trim(), ...(repository && { repository }) },
      {
        onSuccess: (d) => {
          notify(t("tasks.created", { title: d.task.title }));
          onClose(true);
          void navigate(`/tasks/${d.task.id}`); // KIN-184: the next step (Plan with AI) is on the task page
        },
        onError: (err) => {
          const v = isApiError(err) && err.field === "title" ? validationMessage(t, err.detail) : undefined;
          if (v) show({ title: v });
          else setFormError(errorMessage(t, err));
        },
      },
    );
  };

  return (
    <Card title={t("tasks.createTitle")} className="form-card" id={formId}>
      <form onSubmit={submit} noValidate>
        <FormAlert message={formError} />
        <TextField
          ref={register("title")}
          label={t("tasks.taskTitle")}
          hint={t("tasks.taskTitleHint")}
          error={errors.title}
          value={title}
          maxLength={200}
          autoComplete="off"
          onChange={(e) => {
            setTitle(e.target.value);
            clear("title");
          }}
        />
        {projects.length > 1 && (
          <SelectField label={t("tasks.project")} value={projectId} onChange={(e) => {
              setProjectId(e.target.value);
              setRepository(""); // another project, other repositories
            }}>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </SelectField>
        )}
        <RepositoryField projectId={projectId} value={repository} onChange={setRepository} />
        <div className="form-actions">
          <Button type="submit" variant="primary" loading={create.isPending} loadingText={t("tasks.creating")}>
            {t("tasks.create")}
          </Button>
          <Button onClick={() => onClose(false)}>{t("tasks.createCancel")}</Button>
        </div>
      </form>
    </Card>
  );
}
