import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { Project, ProjectRepository } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { FormDialog } from "../../ui/FormDialog";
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
 * Owner-only part of the project page's "Repositories & YouTrack" tab (KIN-160): the repository registry. Each form opens
 * from a button (KIN-315).
 */
export function ProjectIntegrationsPanel({ project }: { project: Project }) {
  const { t } = useTranslation();
  const data = useProjectIntegrations(project.id);
  const [adding, setAdding] = useState(false);
  return (
    <Section
      title={t("integrations.repositories")}
      description={t("integrations.repositoriesHint")}
      actions={
        <Button variant="primary" onClick={() => setAdding(true)}>
          {t("integrations.addRepository")}
        </Button>
      }
    >
      {data.isPending && <Loading />}
      {data.isError && <ErrorState message={errorMessage(t, data.error)} onRetry={() => void data.refetch()} />}
      {data.isSuccess && <Repositories project={project} repositories={data.data.repositories} />}
      {adding && <AddRepository project={project} onDone={() => setAdding(false)} />}
    </Section>
  );
}

/** Links the project to a YouTrack project; an empty name unlinks it. */
export function YouTrackBinding({ project, current, onDone }: { project: Project; current: string; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const bind = useBindYouTrackProject(project.id);
  const { errors, show, clear, register } = useFieldErrors(["shortName"] as const);
  const [shortName, setShortName] = useState(current);
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    try {
      const pi = await bind.mutateAsync(shortName.trim());
      notify(
        pi.youtrackProject
          ? t("integrations.bound", { project: project.name, shortName: pi.youtrackProject })
          : t("integrations.unbound", { project: project.name }),
      );
      onDone();
    } catch (err) {
      if (isApiError(err, "short_name_taken")) show({ shortName: t("integrations.shortNameTaken") });
      else if (isApiError(err, "validation") && err.field === "shortName") show({ shortName: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("integrations.youtrackLinkForm")}
      saveLabel={t("integrations.saveYoutrackProject")}
      size="sm"
      dirty={shortName.trim() !== current}
      saving={bind.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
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
    </FormDialog>
  );
}

function Repositories({ project, repositories }: { project: Project; repositories: ProjectRepository[] }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const remove = useRemoveRepository(project.id);
  const [confirm, setConfirm] = useState<ProjectRepository | null>(null);
  const [editing, setEditing] = useState<ProjectRepository | null>(null);
  const [error, setError] = useState<string>();
  const top = useRef<HTMLDivElement>(null);

  async function doRemove(r: ProjectRepository) {
    setError(undefined);
    try {
      await remove.mutateAsync(r.id);
      notify(t("integrations.repoRemoved", { repo: r.fullName }));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(null);
      // The row and its button are gone: the focus goes to the section's heading.
      queueMicrotask(() => {
        const h = top.current?.closest("section")?.querySelector("h2");
        if (!h) return;
        h.tabIndex = -1;
        h.focus();
      });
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
            onClick={() => setEditing(r)}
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
      <div ref={top}>
        <FormAlert message={error} />
      </div>
      <DataTable
        caption={t("integrations.repositories")}
        columns={columns}
        rows={repositories}
        rowKey={(r) => r.id}
        empty={<EmptyState title={t("integrations.noRepositories")} mood="none" level={3} />}
      />
      {editing && <BranchEditor project={project} repo={editing} onDone={() => setEditing(null)} />}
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
        <p className="warning">{gh.noBranchRules ? t("github.noBranchRules") : t("github.unprotected", { branches: gh.unprotected.join(", ") })}</p>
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

  async function submit() {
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
    <FormDialog
      title={t("integrations.changeBranchLabel", { repo: repo.fullName })}
      saveLabel={t("integrations.saveBranch")}
      dirty={branch.trim() !== repo.integrationBranch || testCommand.trim() !== (repo.testCommand ?? "")}
      saving={update.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <TextField
        ref={register("integrationBranch")}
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
    </FormDialog>
  );
}

const repoFields = ["owner", "name", "integrationBranch"] as const;

function AddRepository({ project, onDone }: { project: Project; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const add = useAddRepository(project.id);
  const reachable = useReachableRepositories(); // KIN-280: choose instead of typing
  const { errors, show, clear, register, count } = useFieldErrors(repoFields);
  const [values, setValues] = useState({ owner: "", name: "", integrationBranch: "dev" });
  const [formError, setFormError] = useState<string>();

  async function submit() {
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
      onDone();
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
    <FormDialog
      title={t("integrations.addRepository")}
      saveLabel={t("integrations.addRepository")}
      dirty={values.owner.trim() !== "" || values.name.trim() !== ""}
      saving={add.isPending}
      error={count ? t("form.summary", { count }) : formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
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
    </FormDialog>
  );
}
