import type { TFunction } from "i18next";
import { useEffect, useEffectEvent, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { GitHubApp, Project, ProjectRepository, SetupGuide } from "../../api/types";
import { Button } from "../../ui/Button";
import { ExternalLink } from "../../ui/ExternalLink";
import { errorMessage, validationMessage, useLoadFailed } from "../../ui/errors";
import { SelectField, TextField } from "../../ui/Field";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { useFieldErrors } from "../../ui/form";
import { useCheckGitHub, useCreateBranch, useProjectIntegrations, useReachableRepositories, useRegisterRepository, useSyncRepository } from "../integrations/api";
import { installURL } from "../integrations/GitHubConnect";
import { fieldError } from "../integrations/fieldError";
import { githubFailure } from "../integrations/GitHubSettings";
import { newNameOf, RenamedRepository } from "../integrations/RenamedRepository";
import { slugify, useCreateProject, useProjects } from "../projects/api";
import { docsUrl } from "../runners/install";
import { First, Trouble, Waiting } from "./parts";
import { githubReady, type StepId } from "./steps";

/** At most one automatic look at GitHub in this time; the button always looks. */
const AUTO_SYNC_MS = 10_000;

/** Step 3: the repository from the App's list and its project, named after it; then GitHub's word that work can start there. */
export function ProjectStep({ github, guide, onOpen }: { github: GitHubApp | null; guide: SetupGuide; onOpen: (id: StepId) => void }) {
  const { t } = useTranslation();
  const projects = useProjects();
  const failed = useLoadFailed(projects);
  if (guide.repository) return <Registered repository={guide.repository} github={github} />;
  if (!githubReady(github)) {
    return (
      <First step="github" onOpen={onOpen}>
        {t("setupGuide.githubFirst")}
      </First>
    );
  }
  if (projects.isPending) return <Loading />;
  if (failed || !projects.data) return <ErrorState message={errorMessage(t, projects.error)} onRetry={() => void projects.refetch()} />;
  return <Choose app={github!} projects={projects.data} />;
}

const NEW = "";
const fields = ["repository", "project", "branch"] as const;

/** "online-shop" as a project's name: "Online shop". */
const nameOf = (repository: string) => {
  const words = repository.replace(/[-_.]+/g, " ").trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
};
/** An address needs two characters, which not every name leaves. */
const slugOf = (name: string, repository: string) => [slugify(name), slugify(repository)].find((s) => s.length > 1) ?? "project-1";

function Choose({ app, projects }: { app: GitHubApp; projects: Project[] }) {
  const { t } = useTranslation();
  const reachable = useReachableRepositories({ expected: true });
  const check = useCheckGitHub();
  const create = useCreateProject();
  const [repository, setRepository] = useState("");
  // Until the Owner chooses: the project that is there, also one this form made before the repository was refused.
  const [chosen, setChosen] = useState<string>();
  const into = chosen ?? projects[0]?.id ?? NEW;
  const add = useRegisterRepository();
  const [typed, setTyped] = useState<string>(); // undefined: the project is named after the repository
  const [branch, setBranch] = useState("dev");
  const [error, setError] = useState<string>();
  const { errors, show, clear, register } = useFieldErrors(fields);
  const name = repository.split("/")[1] ?? "";
  const projectName = typed ?? nameOf(name);
  const manage = installURL(app);
  const list = reachable.data?.filter((r) => !r.archived) ?? [];

  async function submit(ev: FormEvent) {
    ev.preventDefault();
    setError(undefined);
    const missing: Partial<Record<(typeof fields)[number], string>> = {};
    if (!repository) missing.repository = t("setupGuide.repositoryRequired");
    if (repository && into === NEW && !projectName.trim()) missing.project = t("form.enter.projectName");
    if (!branch.trim()) missing.branch = t("form.enter.branch");
    if (Object.keys(missing).length) return show(missing);
    let projectId = into;
    try {
      if (into === NEW) {
        projectId = (await create.mutateAsync({ name: projectName.trim(), slug: slugOf(projectName, name) })).id;
        setChosen(projectId);
      }
      await add.mutateAsync({ projectId, owner: repository.split("/")[0]!, name, integrationBranch: branch.trim() });
    } catch (err) {
      if (isApiError(err, "slug_taken")) show({ project: t("setupGuide.projectTaken") });
      else if (isApiError(err, "repository_exists")) show({ repository: t("integrations.repoExists") });
      else if (isApiError(err, "validation") && err.field === "integrationBranch") show({ branch: fieldError(t, err.detail, "integrationBranch") });
      else if (isApiError(err, "validation") && (err.field === "name" || err.field === "slug") && projectId === NEW)
        show({ project: validationMessage(t, err.detail) ?? t("errors.unknown") });
      else setError(errorMessage(t, err));
    }
  }

  if (reachable.isPending) return <Loading />;
  if (reachable.isError && !reachable.data) return <ErrorState message={errorMessage(t, reachable.error)} onRetry={() => void reachable.refetch()} />;
  const notListed = (
    <>
      {t("setupGuide.cause_notListed")}{" "}
      {manage && (
        <ExternalLink href={manage}>
          {t("githubConnect.manageRepositories")}
        </ExternalLink>
      )}
    </>
  );
  const again = (
    <Button size="sm" loading={check.isPending} loadingText={t("githubConnect.checking")} onClick={() => check.mutate(undefined, { onSettled: () => void reachable.refetch() })}>
      {t("setupGuide.readListAgain")}
    </Button>
  );
  if (list.length === 0) {
    return (
      <>
        <Waiting>{t("githubConnect.repositoriesReading")}</Waiting>
        <FormAlert message={check.isError ? errorMessage(t, check.error) : undefined} />
        <div className="form-actions">{again}</div>
        <Trouble docs="troubleshooting/#github" causes={[notListed, t("setupGuide.cause_noRepositories")]} />
      </>
    );
  }
  return (
    <>
      <form noValidate onSubmit={(ev) => void submit(ev)} aria-label={t("setupGuide.step_project")} className="setup-form">
        <FormAlert message={error} />
        <SelectField
          ref={register("repository")}
          label={t("setupGuide.repository")}
          hint={t("setupGuide.repositoryHint")}
          error={errors.repository}
          value={repository}
          onChange={(e) => {
            setRepository(e.target.value);
            clear("repository");
            clear("project");
          }}
        >
          <option value="">{t("setupGuide.repositoryNone")}</option>
          {list.map((r) => (
            <option key={r.id} value={r.fullName}>
              {r.fullName}
            </option>
          ))}
        </SelectField>
        {projects.length > 0 && (
          <SelectField label={t("setupGuide.intoProject")} value={into} onChange={(e) => setChosen(e.target.value)}>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
            <option value={NEW}>{t("setupGuide.newProject")}</option>
          </SelectField>
        )}
        {into === NEW && (
          <TextField
            ref={register("project")}
            label={t("setupGuide.projectName")}
            hint={t("setupGuide.projectNameHint")}
            error={errors.project}
            autoComplete="off"
            value={projectName}
            onChange={(e) => {
              setTyped(e.target.value);
              clear("project");
            }}
          />
        )}
        <TextField
          ref={register("branch")}
          label={t("setupGuide.branch")}
          hint={t("setupGuide.branchHint")}
          error={errors.branch}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          value={branch}
          onChange={(e) => {
            setBranch(e.target.value);
            clear("branch");
          }}
        />
        <div className="form-actions">
          <Button type="submit" variant="primary" loading={create.isPending || add.isPending} loadingText={t("form.submitting")}>
            {t("setupGuide.useRepository")}
          </Button>
        </div>
      </form>
      <FormAlert message={check.isError ? errorMessage(t, check.error) : undefined} />
      <Trouble docs="troubleshooting/#github" causes={[<span key="list">{notListed} {again}</span>, t("setupGuide.cause_archived")]} />
    </>
  );
}

/** The chosen repository: what GitHub said about it and, while work cannot start there, what to do. */
function Registered({ repository, github }: { repository: NonNullable<SetupGuide["repository"]>; github: GitHubApp | null }) {
  const { t } = useTranslation();
  const data = useProjectIntegrations(repository.projectId);
  const dataFailed = useLoadFailed(data);
  // Work cannot start there yet: what to do about it takes room, kept free so that the steps below do not jump.
  const loading = <div className={repository.ready ? undefined : "setup-trouble-room"}><Loading /></div>;
  if (data.isPending) return loading;
  if (dataFailed || !data.data) return <ErrorState message={errorMessage(t, data.error)} onRetry={() => void data.refetch()} />;
  const repo = data.data.repositories.find((r) => r.fullName === repository.fullName);
  return repo ? <State projectId={repository.projectId} repo={repo} github={github} /> : loading;
}

/** Why the platform could not create the branch. */
function branchFailure(t: TFunction, code: string): string {
  if (code === "empty_repository") return t("setupGuide.branchError_empty");
  if (code === "unprocessable") return t("setupGuide.branchError_refused");
  return t("setupGuide.branchError", { reason: githubFailure(t, { status: "failed", code, requestedAt: null, checkedAt: null }) });
}

const createFailure = (t: TFunction, e: unknown) => (isApiError(e) && e.code === "branch_changed" ? t("setupGuide.branchChanged") : errorMessage(t, e));

function State({ projectId, repo, github }: { projectId: string; repo: ProjectRepository; github: GitHubApp | null }) {
  const { t, i18n } = useTranslation();
  const sync = useSyncRepository(projectId);
  const create = useCreateBranch(projectId);
  const look = () => {
    create.reset(); // what went wrong before says nothing about the new state
    sync.mutate(repo.id);
  };
  const gh = repo.github;
  const reading = gh.sync.status === "pending";
  const stuck = !reading && (gh.sync.status !== "ok" || !!gh.branchMissing);
  // Back from GitHub, where the branch was created or the App installed: look again without being asked.
  const last = useRef(0);
  const onVisible = useEffectEvent(() => {
    if (document.visibilityState !== "visible" || !stuck || sync.isPending || create.isPending || Date.now() - last.current < AUTO_SYNC_MS) return;
    last.current = Date.now();
    look();
  });
  useEffect(() => {
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, []);

  const origin = github?.installations?.find((i) => i.url)?.url;
  const web = `${origin ? new URL(origin).origin : "https://github.com"}/${repo.fullName}`;
  const project = `/projects/${encodeURIComponent(projectId)}`;
  if (reading) return <Waiting>{t("setupGuide.readingRepository", { repo: repo.fullName })}</Waiting>;
  return (
    <>
      <FormAlert message={sync.isError ? errorMessage(t, sync.error) : undefined} />
      {gh.sync.status === "failed" && <p className="warning">{githubFailure(t, gh.sync)}</p>}
      <RenamedRepository projectId={projectId} repo={repo} primary />
      {gh.sync.status === "none" && <p>{t("github.repoNotRead")}</p>}
      {gh.sync.status === "ok" && gh.branchMissing && (
        <>
          <p className="warning">{t("setupGuide.branchMissing", { branch: repo.integrationBranch, repo: repo.fullName })}</p>
          <FormAlert message={create.isError ? createFailure(t, create.error) : gh.branchError ? branchFailure(t, gh.branchError) : undefined} />
          <div className="form-actions">
            <Button variant="primary" loading={create.isPending} loadingText={t("setupGuide.branchCreating")} onClick={() => create.mutate(repo)}>
              {t("setupGuide.branchMake", { branch: repo.integrationBranch })}
            </Button>
          </div>
          <p className="muted">{t("setupGuide.branchMakeHint", { from: gh.defaultBranch, branch: repo.integrationBranch })}</p>
          <p>{t("setupGuide.branchByHand")}</p>
          <ol>
            <li>
              <ExternalLink className="touch-link" href={`${web}/branches`}>
                {t("setupGuide.branchOpen")}
              </ExternalLink>
            </li>
            <li>{t("setupGuide.branchCreate", { branch: repo.integrationBranch })}</li>
            <li>{t("setupGuide.branchBack")}</li>
          </ol>
        </>
      )}
      {stuck && (
        <>
          <div className="form-actions">
            <Button variant={gh.sync.status === "ok" || newNameOf(repo) ? "secondary" : "primary"} loading={sync.isPending} loadingText={t("githubConnect.checking")} onClick={look}>
              {t("githubConnect.checkAgain")}
            </Button>
          </div>
          <Trouble
            docs="troubleshooting/#github"
            causes={[
              t("setupGuide.cause_branchName", { branch: repo.integrationBranch }),
              <Link key="other" to={project}>
                {t("setupGuide.cause_otherRepository")}
              </Link>,
            ]}
          />
        </>
      )}
      {!stuck && gh.noBranchRules && <p className="muted">{t("github.noBranchRules")}</p>}
      {!stuck && gh.protection === "unprotected" && !gh.noBranchRules && (
        <p className="muted">
          {t("setupGuide.protect", { branches: gh.unprotected.join(", ") })}{" "}
          <ExternalLink href={docsUrl(i18n.language, "installation/#protect-main")}>
            {t("setupGuide.protectHow")}
          </ExternalLink>
        </p>
      )}
      {!stuck && (
        <p>
          <Link to={project}>{t("setupGuide.openProject")}</Link>
        </p>
      )}
    </>
  );
}
