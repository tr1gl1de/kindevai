import { Suspense, lazy, useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { Me, Member, Project, ProjectRole, TaskListItem } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { Card, Section } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { DescriptionList } from "../../ui/DescriptionList";
import { SelectField, TextField } from "../../ui/Field";
import { FormFooter } from "../../ui/FormFooter";
import { Tabs } from "../../ui/Tabs";
import { EmptyState, ErrorState, FormAlert, Loading, PageError, PageSkeleton } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage, validationMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { useListMotion } from "../../ui/motion/useListMotion";
import { useNotify } from "../../ui/notify";
import { UnsavedChangesGuard, useConfirmLeave } from "../../ui/unsaved";
import { useMembers, useProject, useRemoveMember, useSetMember } from "./api";
import { ProjectIntegrationsPanel } from "../integrations/ProjectIntegrationsPanel";
import { ProjectYouTrackPanel } from "../integrations/ProjectYouTrackPanel";
import { useProjectIntegrations } from "../integrations/api";
import { RiskPolicyPanel } from "../approvals/RiskPolicyPanel";
import { ProjectAgentsPanel } from "../agents/ProjectAgentsPanel";
import { MuteProjectSwitch } from "../alerts/MuteProjectSwitch";
import { AgentTimeValue, TaskStateBadge } from "../tasks/badges";
import { isTerminal, useTasks } from "../tasks/api";
import { TrackerSettingsPanel } from "../tracker/settings/TrackerSettingsPanel";
import { NotFoundPage } from "./NotFoundPage";
import { RoleLabel } from "./RoleLabel";
import "./projects.css";
import { RelativeTime } from "../../ui/RelativeTime";

const AutonomyPanel = lazy(() => import("../autonomy/AutonomyPanel").then((m) => ({ default: m.AutonomyPanel }))); // KIN-291

/** The project page's sections (KIN-160), each a tab and a deep link `/projects/:id/<tab>`. */
const TABS = ["overview", "members", "repositories", "tracker", "autonomy", "risk-policy", "agents"] as const;
type Tab = (typeof TABS)[number];
const MANAGERS_ONLY: readonly Tab[] = ["autonomy", "risk-policy", "agents"];
const RECENT = 5;
/** KIN-182: three short columns fit a card beside the context panel; only phones get cards. */
const RECENT_LIST_BELOW = 480;

export function ProjectPage({ me }: { me: Me }) {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const project = useProject(id);

  const back = { to: "/projects", label: t("projects.back"), className: "tap-link" };
  if (project.isPending) return <PageSkeleton back={back} title={t("projects.detailTitle")} />;
  if (isApiError(project.error, "not_found")) return <NotFoundPage />;
  if (project.isError) {
    return <PageError title={t("projects.detailTitle")} back={back} message={errorMessage(t, project.error)} onRetry={() => void project.refetch()} />;
  }
  return (
    // Keyed by project: following a link to another project starts with fresh forms, not this one's drafts.
    <UnsavedChangesGuard key={project.data.id}>
      <ProjectView me={me} project={project.data} />
    </UnsavedChangesGuard>
  );
}

function ProjectView({ me, project: p }: { me: Me; project: Project }) {
  const { t } = useTranslation();
  const { tab } = useParams();
  const navigate = useNavigate();
  const confirmLeave = useConfirmLeave();
  const owner = me.role === "owner";
  const manages = owner || p.myRole === "project_admin";
  const available = TABS.filter((x) => manages || !MANAGERS_ONLY.includes(x));
  const current: Tab = available.find((x) => x === tab) ?? "overview";
  const base = `/projects/${encodeURIComponent(p.id)}`;
  const tabs = useRef<HTMLDivElement>(null);
  const byKeyboard = useRef(false);
  const shown = useRef(current);

  // An unknown tab, or one this user may not open, falls back to the overview.
  useEffect(() => {
    if (tab !== undefined && tab !== current) void navigate(base, { replace: true });
  }, [tab, current, base, navigate]);

  // On a phone the tab list scrolls sideways: keep the selected tab in view (also after a deep link).
  useEffect(() => {
    tabs.current?.querySelector<HTMLElement>(`[role=tab][id$="-tab-${current}"]`)?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [current]);

  // A new section is announced like a new page: focus its heading, unless the arrow keys are moving along the tabs.
  useEffect(() => {
    if (shown.current === current) return;
    shown.current = current;
    if (byKeyboard.current) {
      byKeyboard.current = false;
      return;
    }
    const heading = tabs.current?.querySelector<HTMLElement>(".tab-panel h2");
    if (heading) {
      heading.tabIndex = -1;
      heading.focus();
    }
  }, [current, shown, byKeyboard, tabs]);

  const panel = (x: Tab) => {
    switch (x) {
      case "overview":
        return <Overview project={p} />;
      case "members":
        return <Members project={p} canManage={owner} />;
      case "repositories":
        return (
          <>
            <ProjectYouTrackPanel project={p} isOwner={owner} />
            {owner && <ProjectIntegrationsPanel project={p} />}
          </>
        );
      case "tracker":
        return <TrackerSettingsPanel project={p} canManage={manages} />;
      case "autonomy":
        return (
          <Suspense fallback={<Loading />}>
            <AutonomyPanel projectId={p.id} />
          </Suspense>
        );
      case "risk-policy":
        return <RiskPolicyPanel projectId={p.id} canEdit={owner} />;
      case "agents":
        return <ProjectAgentsPanel projectId={p.id} />;
    }
  };

  return (
    <>
      <PageHeader
        back={{ to: "/projects", label: t("projects.back"), className: "tap-link" }}
        title={p.name}
        status={<RoleLabel role={p.myRole} />}
        secondary={
          <Link className={buttonClass("secondary", "md", "project-board-link")} to={`${base}/board`}>
            {t("board.open")}
          </Link>
        }
      />
      <p className="muted project-slug">{p.slug}</p>
      <ProjectStats project={p} owner={owner} />
      <MuteProjectSwitch projectId={p.id} projectName={p.name} />
      <div ref={tabs} className="project-tabs">
        <Tabs
          label={t("projectPage.tabs")}
          selected={current}
          onSelect={(x, via) =>
            x !== current &&
            confirmLeave(() => {
              byKeyboard.current = via === "keyboard";
              void navigate(x === "overview" ? base : `${base}/${x}`);
            })
          }
          tabs={available.map((x) => ({ id: x, label: t(`projectPage.tab_${x}`), content: panel(x) }))}
        />
      </div>
    </>
  );
}

/** Header counters: tasks active and done, repositories (only the Owner reads the registry) and members. */
function ProjectStats({ project, owner }: { project: Project; owner: boolean }) {
  const { t } = useTranslation();
  const tasks = useTasks({ projectId: project.id, state: "" });
  const members = useMembers(project.id, true);
  const integrations = useProjectIntegrations(project.id, owner);
  const count = (n: number | undefined) => (n === undefined ? "—" : String(n));
  const list = tasks.data?.tasks;
  const items = [
    { key: "active", label: t("projectPage.activeTasks"), value: count(list?.filter((x) => !isTerminal(x.state)).length) },
    { key: "done", label: t("projectPage.doneTasks"), value: count(list?.filter((x) => x.state === "COMPLETED").length) },
    ...(owner
      ? [{ key: "repos", label: t("projectPage.repositories"), value: count(integrations.data?.repositories.length) }]
      : []),
    { key: "members", label: t("projectPage.members"), value: count(members.data?.length) },
  ];
  return (
    <section aria-label={t("projectPage.glance")} className="project-stats">
      <DescriptionList items={items} />
    </section>
  );
}

function Overview({ project }: { project: Project }) {
  const { t } = useTranslation();
  const tasks = useTasks({ projectId: project.id, state: "" });
  const list = tasks.data?.tasks;
  const n = (pred: (x: TaskListItem) => boolean) => (list ? String(list.filter(pred).length) : "—");
  const recent = list && [...list].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt)).slice(0, RECENT);
  const columns: Column<TaskListItem>[] = [
    {
      key: "task",
      header: t("tasks.colTask"),
      linkText: (x) => x.title,
      render: (x) => x.youtrackIssue && <div className="muted">{x.youtrackIssue}</div>,
      className: "cell-main",
    },
    { key: "state", inList: "status", header: t("tasks.colState"), render: (x) => <TaskStateBadge state={x.state} /> },
    { key: "updated", inList: "facts", header: t("projectPage.updated"), render: (x) => <RelativeTime iso={x.updatedAt} />, className: "cell-nowrap" },
  ];
  const allTasks = `/tasks?projectId=${encodeURIComponent(project.id)}&state=all`;
  return (
    <Section title={t("projectPage.tab_overview")}>
      <div className="project-kpis">
        <DescriptionList
          items={[
            { key: "running", label: t("projectPage.inProgress"), value: n((x) => !isTerminal(x.state) && x.state !== "AWAITING_APPROVAL") },
            { key: "approval", label: t("tasks.state_AWAITING_APPROVAL"), value: n((x) => x.state === "AWAITING_APPROVAL") },
            { key: "failed", label: t("tasks.state_FAILED"), value: n((x) => x.state === "FAILED") },
            {
              key: "time",
              label: t("tasks.agentTime"),
              value: tasks.data ? <AgentTimeValue ms={tasks.data.total.ms} status={tasks.data.total.status} /> : "—",
            },
          ]}
        />
      </div>
      <Card title={t("projectPage.recentTasks")} headingLevel={3} footer={
          <Link to={allTasks} className="tap-link">
            {t("projectPage.allTasks")}
          </Link>
        }>
        <DataTable
          caption={t("projectPage.recentTasks")}
          columns={columns}
          rows={recent}
          rowKey={(x) => x.id}
          rowHref={(x) => `/tasks/${encodeURIComponent(x.id)}`}
          listBelow={RECENT_LIST_BELOW}
          error={tasks.isError ? <ErrorState message={errorMessage(t, tasks.error)} onRetry={() => void tasks.refetch()} /> : undefined}
          empty={<EmptyState title={t("projectPage.noTasks")} mood="none" level={4} />}
        />
      </Card>
    </Section>
  );
}

function Members({ project, canManage }: { project: Project; canManage: boolean }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const members = useMembers(project.id, true);
  const remove = useRemoveMember(project.id);
  const [confirm, setConfirm] = useState<string | null>(null);
  const [removeError, setRemoveError] = useState<string>();
  const heading = useRef<HTMLHeadingElement>(null);
  const motion = useListMotion();

  async function doRemove(login: string) {
    setRemoveError(undefined);
    try {
      const removal = remove.mutateAsync(login);
      motion.expectChange(removal);
      await removal;
      notify(t("members.removed", { login, project: project.name }));
    } catch (err) {
      if (isApiError(err, "membership_not_found")) {
        // Someone else removed them already: the outcome the user wanted.
        await members.refetch();
        notify(t("members.removed", { login, project: project.name }));
      } else {
        setRemoveError(errorMessage(t, err));
      }
    } finally {
      setConfirm(null);
      // The row (and its button) is gone; keep keyboard focus in the section.
      queueMicrotask(() => heading.current?.focus());
    }
  }

  const columns: Column<Member>[] = [
    { key: "login", header: t("members.login"), render: (m) => m.login, sortValue: (m) => m.login },
    { key: "role", inList: "facts", header: t("members.role"), render: (m) => <RoleLabel role={m.role} /> },
    ...(canManage
      ? [
          {
            key: "actions",
            header: t("members.actions"),
            hideHeader: true,
            className: "cell-actions",
            render: (m: Member) => (
              <Button variant="danger" size="sm" aria-label={t("members.removeLabel", { login: m.login })} onClick={() => setConfirm(m.login)}>
                {t("members.remove")}
              </Button>
            ),
          },
        ]
      : []),
  ];

  return (
    <section aria-labelledby="members-title" className="page-section">
      <h2 id="members-title" ref={heading} tabIndex={-1}>
        {t("members.title")}
      </h2>
      <FormAlert message={removeError} />
      <DataTable
        caption={t("members.title")}
        columns={columns}
        rows={members.data}
        rowKey={(m) => m.userId}
        motion={motion}
        error={members.isError ? <ErrorState message={errorMessage(t, members.error)} onRetry={() => void members.refetch()} /> : undefined}
        empty={<EmptyState title={t("members.empty")} mood="none" level={3} />}
      />
      {canManage && <AddMember project={project} onAdd={motion.expectChange} />}
      {confirm && (
        <ConfirmDialog
          title={t("members.confirmTitle", { login: confirm, project: project.name })}
          text={t("members.confirmText")}
          confirmLabel={t("members.remove")}
          cancelLabel={t("members.cancel")}
          busy={remove.isPending}
          onConfirm={() => void doRemove(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </section>
  );
}

const fields = ["login", "role"] as const;

function AddMember({ project, onAdd }: { project: Project; /** The list is about to change. */ onAdd: (request: Promise<unknown>) => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const setMember = useSetMember(project.id);
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [login, setLogin] = useState("");
  const [role, setRole] = useState<ProjectRole>("member");
  const [formError, setFormError] = useState<string>();

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    if (!login.trim()) {
      show({ login: t("form.required") });
      return;
    }
    try {
      const adding = setMember.mutateAsync({ login: login.trim().toLowerCase(), role });
      onAdd(adding);
      const m = await adding;
      notify(t("members.added", { login: m.login, project: project.name, role: t(`projects.role_${m.role}`) }));
      setLogin("");
    } catch (err) {
      if (isApiError(err, "user_not_found")) show({ login: t("validation.user_not_found") });
      else if (isApiError(err, "validation") && err.field === "login")
        show({ login: validationMessage(t, err.detail) ?? t("errors.unknown") });
      else if (isApiError(err, "validation") && err.field === "role") show({ role: t("validation.role_unknown") });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <form noValidate onSubmit={onSubmit} aria-label={t("members.add")} className="card form-card inline-form">
      <FormAlert message={formError} />
      <TextField
        ref={register("login")}
        label={t("members.login")}
        error={errors.login}
        autoCapitalize="none"
        spellCheck={false}
        value={login}
        onChange={(e) => {
          setLogin(e.target.value);
          clear("login");
        }}
      />
      <SelectField
        ref={register("role")}
        label={t("members.role")}
        error={errors.role}
        value={role}
        onChange={(e) => setRole(e.target.value as ProjectRole)}
      >
        <option value="member">{t("projects.role_member")}</option>
        <option value="project_admin">{t("projects.role_project_admin")}</option>
      </SelectField>
      <FormFooter dirty={login.trim() !== ""} saving={setMember.isPending} label={t("members.add")} track={false} />
    </form>
  );
}
