import { useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { Project, ProjectRepository } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { FormFooter } from "../../ui/FormFooter";
import { SelectField, TextField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useAddRepository, useBindYouTrackProject, useProjectIntegrations, useReachableRepositories, useRemoveRepository, useSyncRepository, useUpdateRepository } from "./api";
import { githubFailure } from "./GitHubSettings";
import { fieldError } from "./fieldError";
import "./integrations.css";

/**
 * Owner-only part of the project page's "Repositories & YouTrack" tab (KIN-160): the repository registry. The YouTrack
 * project link lives in the YouTrack section next to it (ProjectYouTrackPanel), so YouTrack is set up in one place.
 */
export function ProjectIntegrationsPanel({ project }: { project: Project }) {
  const { t } = useTranslation();
  const data = useProjectIntegrations(project.id);
  return (
    <Section title={t("integrations.repositories")} description={t("integrations.repositoriesHint")}>
      {data.isPending && <Loading />}
      {data.isError && <ErrorState message={errorMessage(t, data.error)} onRetry={() => void data.refetch()} />}
      {data.isSuccess && (
        <>
          <Repositories project={project} repositories={data.data.repositories} heading={false} />
          <AddRepository project={project} />
        </>
      )}
    </Section>
  );
}

/** The Owner's link of the project to a YouTrack project (shown in the project's YouTrack section). */
export function YouTrackLink({ project }: { project: Project }) {
  const { t } = useTranslation();
  const data = useProjectIntegrations(project.id);
  if (data.isPending) return <Loading />;
  if (data.isError) return <ErrorState message={errorMessage(t, data.error)} onRetry={() => void data.refetch()} />;
  return <YouTrackBinding key={data.data.youtrackProject} project={project} current={data.data.youtrackProject} />;
}

function YouTrackBinding({ project, current }: { project: Project; current: string }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const bind = useBindYouTrackProject(project.id);
  const { errors, show, clear, register } = useFieldErrors(["shortName"] as const);
  const [shortName, setShortName] = useState(current);
  const [formError, setFormError] = useState<string>();

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    try {
      const pi = await bind.mutateAsync(shortName.trim());
      notify(
        pi.youtrackProject
          ? t("integrations.bound", { project: project.name, shortName: pi.youtrackProject })
          : t("integrations.unbound", { project: project.name }),
      );
    } catch (err) {
      if (isApiError(err, "short_name_taken")) show({ shortName: t("integrations.shortNameTaken") });
      else if (isApiError(err, "validation") && err.field === "shortName") show({ shortName: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <form noValidate onSubmit={onSubmit} aria-label={t("integrations.youtrackLinkForm")} className="card form-card inline-form">
      <FormAlert message={formError} />
      <TextField
        ref={register("shortName")}
        label={t("integrations.youtrackProject")}
        hint={t("integrations.youtrackProjectHint")}
        error={errors.shortName}
        autoCapitalize="characters"
        autoComplete="off"
        spellCheck={false}
        value={shortName}
        onChange={(e) => {
          setShortName(e.target.value);
          clear("shortName");
        }}
      />
      <FormFooter dirty={shortName.trim() !== current} saving={bind.isPending} label={t("integrations.saveYoutrackProject")} />
    </form>
  );
}

export function Repositories({
  project,
  repositories,
  heading = true,
}: {
  project: Project;
  repositories: ProjectRepository[];
  /** false inside a section that already names the list (the project page). */
  heading?: boolean;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const remove = useRemoveRepository(project.id);
  const [confirm, setConfirm] = useState<ProjectRepository | null>(null);
  const [editing, setEditing] = useState<string | null>(null);
  const [error, setError] = useState<string>();
  const top = useRef<HTMLDivElement>(null);
  const editingRepo = repositories.find((r) => r.id === editing);
  // After a removal or a closed editor, focus returns to the list's heading (the section's, when it has none).
  const focusList = () =>
    queueMicrotask(() => {
      const h = heading ? top.current?.querySelector("h3") : top.current?.closest("section")?.querySelector("h2");
      if (!h) return;
      h.tabIndex = -1;
      h.focus();
    });

  async function doRemove(r: ProjectRepository) {
    setError(undefined);
    try {
      await remove.mutateAsync(r.id);
      notify(t("integrations.repoRemoved", { repo: r.fullName }));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(null);
      focusList();
    }
  }

  const columns: Column<ProjectRepository>[] = [
    { key: "repo", header: t("integrations.repository"), render: (r) => r.fullName, sortValue: (r) => r.fullName },
    { key: "branch", inList: "facts", header: t("integrations.integrationBranch"), render: (r) => r.integrationBranch },
    {
      key: "test",
      header: t("integrations.testCommand"),
      render: (r) => (r.testCommand ? <code>{r.testCommand}</code> : <span className="muted">{t("integrations.noTestCommand")}</span>),
    },
    {
      key: "protected",
      inList: "below", // an unprotected branch is a warning: never behind a toggle
      header: t("integrations.protectedBranches"),
      className: "repo-cell",
      render: (r) => (
        <>
          {r.protectedBranches.join(", ")}
          <RepoGitHubState project={project} repo={r} onError={setError} />
        </>
      ),
    },
    {
      key: "actions",
      header: t("members.actions"),
      hideHeader: true,
      className: "cell-actions",
      render: (r) => (
        <span className="row-actions">
          <Button
            variant="ghost"
            size="sm"
            aria-label={t("integrations.changeBranchLabel", { repo: r.fullName })}
            aria-expanded={editing === r.id}
            // One editor at a time: switching would drop the open editor's draft.
            disabled={editing !== null && editing !== r.id}
            onClick={() => setEditing(r.id)}
          >
            {t("integrations.changeBranch")}
          </Button>
          <Button variant="danger" size="sm" aria-label={t("integrations.removeRepoLabel", { repo: r.fullName })} onClick={() => setConfirm(r)}>
            {t("members.remove")}
          </Button>
        </span>
      ),
    },
  ];

  return (
    <>
      <div ref={top} className="repo-list">
        {heading && <h3>{t("integrations.repositories")}</h3>}
        {heading && <p className="muted">{t("integrations.repositoriesHint")}</p>}
      </div>
      <FormAlert message={error} />
      <DataTable
        caption={t("integrations.repositories")}
        columns={columns}
        rows={repositories}
        rowKey={(r) => r.id}
        empty={<EmptyState title={t("integrations.noRepositories")} mood="none" level={heading ? 4 : 3} />}
      />
      {editingRepo && (
        <BranchEditor
          key={editingRepo.id}
          project={project}
          repo={editingRepo}
          onDone={() => {
            setEditing(null);
            focusList();
          }}
        />
      )}
      {confirm && (
        <ConfirmDialog
          title={t("integrations.removeRepoTitle", { repo: confirm.fullName, project: project.name })}
          text={t("integrations.removeRepoText")}
          confirmLabel={t("members.remove")}
          cancelLabel={t("users.cancel")}
          busy={remove.isPending}
          onConfirm={() => void doRemove(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </>
  );
}

/** What the GitHub App read about the repository, the main/master protection warning and "Refresh". */
function RepoGitHubState({ project, repo, onError }: { project: Project; repo: ProjectRepository; onError: (msg?: string) => void }) {
  const { t } = useTranslation();
  const sync = useSyncRepository(project.id);
  const gh = repo.github;
  let state: string;
  if (!gh || gh.sync.status === "none") state = t("github.repoNotRead");
  else if (gh.sync.status === "pending") state = t("github.repoReading");
  else if (gh.sync.status === "failed") state = githubFailure(t, gh.sync);
  else state = t("github.repoInstalled", { branch: gh.defaultBranch });

  async function refresh() {
    onError(undefined);
    try {
      await sync.mutateAsync(repo.id);
    } catch (err) {
      onError(errorMessage(t, err));
    }
  }

  return (
    <div className="repo-github" aria-live="polite" aria-busy={gh?.sync.status === "pending"}>
      <p className="muted">{state}</p>
      {gh?.protection === "unprotected" && (
        <p className="warning">{t("github.unprotected", { branches: gh.unprotected.join(", ") })}</p>
      )}
      {gh?.protection === "protected" && <p className="muted">{t("github.protected")}</p>}
      <Button
        variant="ghost"
        size="sm"
        aria-label={t("github.refreshLabel", { repo: repo.fullName })}
        disabled={sync.isPending || gh?.sync.status === "pending"}
        onClick={() => void refresh()}
      >
        {t("github.refresh")}
      </Button>
    </div>
  );
}

function BranchEditor({ project, repo, onDone }: { project: Project; repo: ProjectRepository; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const update = useUpdateRepository(project.id);
  const { errors, show, clear, register } = useFieldErrors(["integrationBranch", "testCommand"] as const);
  const [branch, setBranch] = useState(repo.integrationBranch);
  const [testCommand, setTestCommand] = useState(repo.testCommand ?? "");
  const [formError, setFormError] = useState<string>();
  const input = useRef<HTMLInputElement | null>(null);
  // The editor opens under the list: move keyboard focus into it.
  useEffect(() => input.current?.focus(), []);

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    if (!branch.trim()) {
      show({ integrationBranch: t("form.required") });
      return;
    }
    try {
      const r = await update.mutateAsync({ repoId: repo.id, integrationBranch: branch.trim(), testCommand: testCommand.trim() });
      notify(t("integrations.branchChanged", { repo: r.fullName, branch: r.integrationBranch }));
      onDone();
    } catch (err) {
      if (isApiError(err, "validation") && err.field === "integrationBranch") show({ integrationBranch: fieldError(t, err.detail) });
      else if (isApiError(err, "validation") && err.field === "testCommand") show({ testCommand: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <form noValidate onSubmit={onSubmit} aria-label={t("integrations.changeBranchLabel", { repo: repo.fullName })} className="card form-card inline-form">
      <FormAlert message={formError} />
      <TextField
        ref={(el) => {
          register("integrationBranch")(el);
          input.current = el;
        }}
        label={t("integrations.integrationBranch")}
        error={errors.integrationBranch}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        value={branch}
        onChange={(e) => {
          setBranch(e.target.value);
          clear("integrationBranch");
        }}
      />
      <TextField
        ref={register("testCommand")}
        label={t("integrations.testCommand")}
        hint={t("integrations.testCommandHint")}
        error={errors.testCommand}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        value={testCommand}
        onChange={(e) => {
          setTestCommand(e.target.value);
          clear("testCommand");
        }}
      />
      <FormFooter
        dirty={branch.trim() !== repo.integrationBranch || testCommand.trim() !== (repo.testCommand ?? "")}
        saving={update.isPending}
        label={t("integrations.saveBranch")}
      >
        <Button variant="ghost" onClick={onDone}>
          {t("users.cancel")}
        </Button>
      </FormFooter>
    </form>
  );
}

const repoFields = ["owner", "name", "integrationBranch"] as const;

export function AddRepository({ project }: { project: Project }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const add = useAddRepository(project.id);
  const reachable = useReachableRepositories(); // KIN-280: choose instead of typing
  const { errors, show, clear, register, count } = useFieldErrors(repoFields);
  const [values, setValues] = useState({ owner: "", name: "", integrationBranch: "dev" });
  const [formError, setFormError] = useState<string>();

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    const missing: Partial<Record<(typeof repoFields)[number], string>> = {};
    if (!values.owner.trim()) missing.owner = t("form.required");
    if (!values.name.trim()) missing.name = t("form.required");
    if (Object.keys(missing).length) {
      show(missing);
      return;
    }
    try {
      const r = await add.mutateAsync({ owner: values.owner.trim(), name: values.name.trim(), integrationBranch: values.integrationBranch.trim() });
      notify(t("integrations.repoAdded", { repo: r.fullName }));
      setValues({ owner: "", name: "", integrationBranch: "dev" });
    } catch (err) {
      const f = isApiError(err) ? err.field : undefined;
      if (isApiError(err, "repository_exists")) show({ name: t("integrations.repoExists") });
      else if (isApiError(err, "validation") && (f === "owner" || f === "name" || f === "integrationBranch")) show({ [f]: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  const full = `${values.owner}/${values.name}`;
  const picked = reachable.data?.some((r) => r.fullName === full) ? full : "";
  function pick(fullName: string) {
    const [owner = "", name = ""] = fullName.split("/");
    setValues((v) => ({ ...v, owner, name }));
    clear("owner");
    clear("name");
  }

  const field = (k: (typeof repoFields)[number]) => ({
    ref: register(k),
    error: errors[k],
    autoCapitalize: "none",
    autoComplete: "off",
    spellCheck: false,
    value: values[k],
    onChange: (e: React.ChangeEvent<HTMLInputElement>) => {
      setValues((v) => ({ ...v, [k]: e.target.value }));
      clear(k);
    },
  });

  return (
    <form noValidate onSubmit={onSubmit} aria-label={t("integrations.addRepository")} className="card form-card inline-form">
      <FormAlert message={count ? t("form.summary", { count }) : formError} />
      {!!reachable.data?.length && (
        <SelectField label={t("githubConnect.choose")} hint={t("githubConnect.chooseHint")} value={picked} onChange={(e) => pick(e.target.value)}>
          <option value="">{t("githubConnect.chooseNone")}</option>
          {reachable.data
            .filter((r) => !r.archived)
            .map((r) => (
              <option key={r.id} value={r.fullName}>
                {r.fullName}
              </option>
            ))}
        </SelectField>
      )}
      <TextField label={t("integrations.owner")} hint={t("integrations.ownerHint")} {...field("owner")} />
      <TextField label={t("integrations.repository")} {...field("name")} />
      <TextField label={t("integrations.integrationBranch")} hint={t("integrations.integrationBranchHint")} {...field("integrationBranch")} />
      <FormFooter
        dirty={values.owner.trim() !== "" || values.name.trim() !== ""}
        saving={add.isPending}
        label={t("integrations.addRepository")}
        track={false}
      />
    </form>
  );
}
