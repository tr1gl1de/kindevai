import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useSearchParams } from "react-router";
import type { Project, TaskListItem, TaskState } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { DataTable, type Column, WIDE_TABLE } from "../../ui/DataTable";
import { SelectField, TextField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert, PageHeading } from "../../ui/feedback";
import { Skeleton } from "../../ui/Skeleton";
import { errorMessage, validationMessage } from "../../ui/errors";
import { focusFirstField, useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { isApiError } from "../../api/client";
import { useMe } from "../identity/api";
import { useProjects } from "../projects/api";
import { useCreateTask, useTasks } from "./api";
import { AgentTimeValue, CalendarValue, TaskStateBadge } from "./badges";
import "./tasks.css";
import { RelativeTime } from "../../ui/RelativeTime";

export const taskStates: TaskState[] = ["CREATED", "ANALYZING", "READY", "AWAITING_APPROVAL", "RUNNING", "VERIFYING",
  "BLOCKED", "COMPLETED", "FAILED", "CANCELLED"];

/** Tasks & Executions: the visible projects' tasks, filtered by project and state (kept in the URL). */
export function TasksPage() {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const projectId = params.get("projectId") ?? "";
  const rawState = params.get("state") ?? "";
  const state = (taskStates as string[]).includes(rawState) ? (rawState as TaskState) : "";
  const projects = useProjects();
  const list = useTasks({ projectId, state });
  const names = new Map((projects.data ?? []).map((p) => [p.id, p.name]));
  const owner = useMe(false).data?.role === "owner"; // the signed-in user App already loaded
  const manageable = (projects.data ?? []).filter((p) => p.myRole === "owner" || p.myRole === "project_admin");

  const setFilter = (key: "projectId" | "state", value: string) => {
    const next = new URLSearchParams(params);
    if (value) next.set(key, value);
    else next.delete(key);
    setParams(next, { replace: true });
  };
  const filtered = projectId !== "" || state !== "";

  return (
    <>
      <PageHeading>{t("tasks.title")}</PageHeading>
      <p className="muted">{t("tasks.intro")}</p>
      <div className="task-filters">
        <SelectField label={t("tasks.filterProject")} value={projectId} onChange={(e) => setFilter("projectId", e.target.value)}>
          <option value="">{t("tasks.allProjects")}</option>
          {(projects.data ?? []).map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </SelectField>
        <SelectField label={t("tasks.filterState")} value={state} onChange={(e) => setFilter("state", e.target.value)}>
          <option value="">{t("tasks.allStates")}</option>
          {taskStates.map((s) => (
            <option key={s} value={s}>
              {t(`tasks.state_${s}`)}
            </option>
          ))}
        </SelectField>
      </div>
      {list.isPending ? (
        <Skeleton variant="table" columns={4} />
      ) : list.isError ? (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      ) : (
        <>
          <Card title={t("tasks.totalTitle")} className="task-total">
            <p className="task-total-value">
              <AgentTimeValue ms={list.data.total.ms} status={list.data.total.status} />
            </p>
            <p className="muted">{t("tasks.totalHint")}</p>
            {list.data.total.status === "incomplete" && <p>{t("tasks.incompleteHint")}</p>}
          </Card>
          {list.data.tasks.length === 0 ? (
            <EmptyState
              title={t(filtered ? "tasks.emptyFiltered" : "tasks.emptyAll")}
              action={!filtered && <NoTasksActions canCreate={manageable.length > 0} owner={owner} />}
            >
              <p>{t(filtered ? "tasks.emptyFilteredText" : owner && manageable.length === 0 ? "tasks.emptyNoProject" : "tasks.emptyAllText")}</p>
            </EmptyState>
          ) : (
            <TaskTable items={list.data.tasks} names={names} />
          )}
        </>
      )}
      {manageable.length > 0 && <CreateTask projects={manageable} preselect={projectId} />}
    </>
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
    },
    {
      key: "project",
      header: t("tasks.colProject"),
      render: (task) => names.get(task.projectId) ?? task.projectId,
      sortValue: (task) => names.get(task.projectId) ?? task.projectId,
    },
    {
      key: "state",
      header: t("tasks.colState"),
      render: (task) => (
        <>
          <TaskStateBadge state={task.state} />
          {task.blockReason && <div className="muted">{t(`tasks.block_${task.blockReason}`)}</div>}
        </>
      ),
      sortValue: (task) => taskStates.indexOf(task.state),
    },
    { key: "revision", header: t("tasks.colRevision"), render: (task) => task.planRevision || "—" },
    {
      key: "agentTime",
      header: t("tasks.colAgentTime"),
      render: (task) => <AgentTimeValue ms={task.time.agentMs} status={task.time.agentStatus} />,
      sortValue: (task) => task.time.agentMs,
    },
    { key: "calendar", header: t("tasks.colCalendar"), render: (task) => <CalendarValue time={task.time} /> },
    {
      key: "created",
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
        cardsBelow={WIDE_TABLE}
      />
    </div>
  );
}

const fields = ["title"] as const;

/** The empty task list's next steps (KIN-162): create a task here, connect YouTrack, or first create a project. */
function NoTasksActions({ canCreate, owner }: { canCreate: boolean; owner: boolean }) {
  const { t } = useTranslation();
  return (
    <>
      {canCreate && (
        <Button variant="primary" onClick={() => focusFirstField(CREATE_TASK_ID)}>
          {t("tasks.emptyNew")}
        </Button>
      )}
      {owner && !canCreate && (
        <Link className={buttonClass("primary")} to="/projects">
          {t("tasks.emptyCreateProject")}
        </Link>
      )}
      {owner && canCreate && (
        <Link className={buttonClass()} to="/integrations">
          {t("tasks.emptyYouTrack")}
        </Link>
      )}
    </>
  );
}

const CREATE_TASK_ID = "create-task";

/** Manual task in a project the user manages (Owner or project admin). */
function CreateTask({ projects, preselect }: { projects: Project[]; preselect: string }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const create = useCreateTask();
  const navigate = useNavigate();
  const [title, setTitle] = useState("");
  const [projectId, setProjectId] = useState(projects.some((p) => p.id === preselect) ? preselect : (projects[0]?.id ?? ""));
  const [formError, setFormError] = useState<string>();
  const { errors, show, clear, register } = useFieldErrors(fields);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setFormError(undefined);
    if (!title.trim()) {
      show({ title: t("form.required") });
      return;
    }
    create.mutate(
      { projectId, title: title.trim() },
      {
        onSuccess: (d) => {
          notify(t("tasks.created", { title: d.task.title }));
          setTitle("");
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
    <Card title={t("tasks.createTitle")} className="form-card section" id={CREATE_TASK_ID}>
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
          <SelectField label={t("tasks.project")} value={projectId} onChange={(e) => setProjectId(e.target.value)}>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </SelectField>
        )}
        <div>
          <Button type="submit" variant="primary" loading={create.isPending} loadingText={t("tasks.creating")}>
            {t("tasks.create")}
          </Button>
        </div>
      </form>
    </Card>
  );
}
