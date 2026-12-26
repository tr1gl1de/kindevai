import { useRef, useState } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Project, ProjectRepository } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { EmptyState, FormAlert } from "../../ui/feedback";
import { FilterText } from "../../ui/FilterBar";
import type { IconNode } from "../../ui/Icon";
import { infoIcon, successIcon } from "../../ui/icons";
import { Menu } from "../../ui/Menu";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { useRemoveRepository, useSyncRepository, useUpdateRepository } from "./api";
import { githubFailure } from "./GitHubSettings";
import { RenamedRepository } from "./RenamedRepository";
import { RepositoryForm } from "./RepositoryForm";

/** From here on the list gets a search. */
const SEARCH_FROM = 8;
/** How many repositories a sentence names before it only counts. */
const NAMED = 3;

type State = { tone: Tone; label: string; icon?: IconNode };

/** Where the repository stands, in two or three words; what to do about it is in `problemOf`. */
function stateOf(t: TFunction, r: ProjectRepository): State {
  const gh = r.github;
  if (!gh || gh.sync.status === "none") return { tone: "neutral", label: t("repositories.state_unread") };
  if (gh.sync.status === "pending") return { tone: "neutral", icon: infoIcon, label: t("repositories.state_reading") };
  if (gh.sync.status === "failed") return { tone: "danger", label: t("repositories.state_failed") };
  if (gh.branchMissing) return { tone: "danger", label: t("repositories.state_branchMissing", { branch: r.integrationBranch }) };
  // A plan without branch rules is told once over the list: on every row it would hide what can be mended.
  if (gh.protection === "unprotected" && !gh.noBranchRules) return { tone: "warning", label: t("repositories.state_unprotected") };
  return { tone: "neutral", icon: successIcon, label: t("repositories.state_ok") };
}

/** What keeps agents from working there: always in view. An unprotected main is told once, over the list. */
function problemOf(t: TFunction, r: ProjectRepository): string | undefined {
  const gh = r.github;
  if (gh?.sync.status === "failed") return `${r.fullName}: ${githubFailure(t, gh.sync)}`;
  if (gh?.sync.status === "ok" && gh.branchMissing) return t("setupGuide.branchMissing", { branch: r.integrationBranch, repo: r.fullName });
  return undefined;
}

/** Failures that are mended at the App, not at the repository: the row's problem leads there. */
const AT_THE_APP = ["unauthorized", "forbidden", "not_found", "not_installed", "suspended", "permission_missing", "bad_key", "not_configured"];

// KIN-632: every column and both controls of a row need some 900 px (RU, long names). Narrower (beside the chat, on a
// tablet) the columns were cut at the side, so the rows are a list, with every fact in view.
const LIST_BELOW = 900;

/** The project's repositories, readable from one to twenty and more (KIN-324): a line each, the rest behind its toggle. */
export function RepositoryList({ project, repositories }: { project: Project; repositories: ProjectRepository[] }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const remove = useRemoveRepository(project.id);
  const sync = useSyncRepository(project.id);
  const update = useUpdateRepository(project.id);
  const [query, setQuery] = useState("");
  const [confirm, setConfirm] = useState<ProjectRepository>();
  const [editing, setEditing] = useState<ProjectRepository>();
  const [error, setError] = useState<string>();
  const top = useRef<HTMLDivElement>(null);

  async function attempt(run: () => Promise<unknown>) {
    setError(undefined);
    try {
      await run();
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  async function doRemove(r: ProjectRepository) {
    await attempt(async () => {
      await remove.mutateAsync(r.id);
      notify(t("integrations.repoRemoved", { repo: r.fullName }));
    });
    setConfirm(undefined);
    // The row and its button are gone: the focus goes to the section's heading.
    queueMicrotask(() => {
      const h = top.current?.closest("section")?.querySelector("h2");
      if (!h) return;
      h.tabIndex = -1;
      h.focus();
    });
  }

  const setMain = (r: ProjectRepository, main: boolean) =>
    attempt(async () => {
      await update.mutateAsync({ repoId: r.id, integrationBranch: r.integrationBranch, main });
      notify(t(main ? "repositories.mainSet" : "repositories.mainCleared", { repo: r.fullName }));
    });
  async function refreshAll() {
    setError(undefined);
    const failed: string[] = [];
    let why = "";
    for (const r of repositories.filter((x) => x.github?.sync.status !== "pending")) {
      try {
        await sync.mutateAsync(r.id);
      } catch (err) {
        failed.push(r.fullName);
        why = errorMessage(t, err);
      }
    }
    if (failed.length) setError(`${failed.join(", ")}: ${why}`);
  }

  const roleName = (r: ProjectRepository) => (r.role ? t(`repositories.role_${r.role}`) : "");
  const q = query.toLowerCase();
  const shown = q ? repositories.filter((r) => [r.fullName, r.description ?? "", roleName(r)].some((x) => x.toLowerCase().includes(q))) : repositories;

  const columns: Column<ProjectRepository>[] = [
    {
      key: "repo",
      header: t("integrations.repository"),
      sortValue: (r) => r.fullName,
      render: (r) => (
        <span className="repo-name">
          <span>
            {r.fullName} {r.main && <span className="muted small">{t("repositories.main")}</span>}
          </span>
          {r.description && <span className="muted small repo-about">{r.description}</span>}
        </span>
      ),
    },
    {
      key: "role",
      inList: "facts",
      header: t("repositories.role"),
      sortValue: roleName,
      render: (r) => roleName(r) || <span className="muted">{t("repositories.role_none")}</span>,
    },
    { key: "branch", inList: "facts", header: t("integrations.integrationBranch"), render: (r) => r.integrationBranch },
    {
      key: "state",
      inList: "status",
      header: t("repositories.state"),
      render: (r) => {
        const s = stateOf(t, r);
        return <Badge tone={s.tone} icon={s.icon}>{s.label}</Badge>;
      },
    },
    {
      key: "actions",
      header: t("members.actions"),
      hideHeader: true,
      className: "cell-actions",
      render: (r) => (
        <span className="row-actions">
          <Button size="sm" aria-label={t("repositories.editLabel", { repo: r.fullName })} onClick={() => setEditing(r)}>
            {t("repositories.edit")}
          </Button>
          <Menu
            label={t("integrations.moreFor", { name: r.fullName })}
            items={[
              ...(repositories.length > 1 || r.main
                ? [{ id: "main", label: t(r.main ? "repositories.clearMain" : "repositories.makeMain"), onSelect: () => void setMain(r, !r.main) }]
                : []),
              { id: "refresh", label: t("github.refresh"), disabled: r.github?.sync.status === "pending", onSelect: () => void attempt(() => sync.mutateAsync(r.id)) },
              { id: "remove", label: t("members.remove"), danger: true, onSelect: () => setConfirm(r) },
            ]}
          />
        </span>
      ),
    },
  ];
  const problems = repositories.flatMap((r) => {
    const text = problemOf(t, r);
    return text ? [{ r, text }] : [];
  });

  const reading = repositories.filter((r) => r.github?.sync.status === "pending").length;

  return (
    <>
      <div ref={top}>
        <FormAlert message={error} />
        {/* A badge in a row changes silently: how the reading goes is said here. */}
        <output className="visually-hidden">
          {reading > 0 ? t("repositories.readingCount", { count: reading }) : problems.length > 0 ? t("repositories.problemCount", { count: problems.length }) : repositories.length > 0 && t("repositories.noProblems")}
        </output>
      </div>
      {problems.length > 0 && (
        <div className="card warn repo-problems">
          <ul className="plain-list">
            {problems.map(({ r, text }) => (
              <li key={r.id}>
                {text}
                {r.github?.sync.status === "failed" && AT_THE_APP.includes(r.github.sync.code ?? "") && (
                  <>
                    {" "}
                    <Link to="/integrations#github-title">{t("repositories.openGithub")}</Link>
                  </>
                )}
                <RenamedRepository projectId={project.id} repo={r} />
              </li>
            ))}
          </ul>
        </div>
      )}
      <Unprotected repositories={repositories} />
      {repositories.length > 1 && (
        <div className="repo-tools">
          {repositories.length > SEARCH_FROM && <FilterText type="search" label={t("repositories.search")} value={query} onChange={setQuery} />}
          <Button size="sm" disabled={sync.isPending} onClick={() => void refreshAll()}>
            {t("repositories.refreshAll")}
          </Button>
        </div>
      )}
      {repositories.length > 1 && !repositories.some((r) => r.main) && <p className="muted small">{t("repositories.noMain")}</p>}
      <DataTable
        caption={t("integrations.repositories")}
        columns={columns}
        rows={shown}
        rowKey={(r) => r.id}
        listBelow={LIST_BELOW}
        details={{ label: t("ui.details"), name: (r) => r.fullName, render: (r) => <Facts repo={r} /> }}
        empty={
          q ? <p className="muted">{t("repositories.noMatch", { query })}</p> : <EmptyState title={t("integrations.noRepositories")} mood="none" level={3} />
        }
      />
      {editing && <RepositoryForm project={project} repo={editing} onDone={() => setEditing(undefined)} />}
      {confirm && (
        <ConfirmDialog
          title={t("integrations.removeRepoTitle", { repo: confirm.fullName, project: project.name })}
          text={t("integrations.removeRepoText")}
          confirmLabel={t("members.remove")}
          cancelLabel={t("users.cancel")}
          busy={remove.isPending}
          onConfirm={() => void doRemove(confirm)}
          onCancel={() => setConfirm(undefined)}
        />
      )}
    </>
  );
}

/**
 * main/master without protection, told once for all repositories: on a free GitHub plan every private repository has none,
 * and the same warning twenty times hides everything else.
 */
function Unprotected({ repositories }: { repositories: ProjectRepository[] }) {
  const { t } = useTranslation();
  const open = repositories.filter((r) => r.github?.protection === "unprotected");
  const noRules = open.filter((r) => r.github.noBranchRules);
  const rules = open.filter((r) => !r.github.noBranchRules);
  const names = (rs: ProjectRepository[], name: (r: ProjectRepository) => string) =>
    rs.length > NAMED ? t("repositories.andMore", { names: rs.slice(0, NAMED).map(name).join(", "), count: rs.length - NAMED }) : rs.map(name).join(", ");
  const several = repositories.length > 1;
  return (
    <>
      {rules.length > 0 && (
        <p className="warning">
          {t("github.unprotected", { branches: names(rules, (r) => (several ? `${r.fullName} (${r.github.unprotected.join(", ")})` : r.github.unprotected.join(", "))) })}
        </p>
      )}
      {noRules.length > 0 && (
        <p className="warning">
          {t("github.noBranchRules")}
          {several && ` ${t("repositories.concerns", { names: names(noRules, (r) => r.fullName) })}`}
        </p>
      )}
    </>
  );
}

/** What a row leaves out. */
function Facts({ repo: r }: { repo: ProjectRepository }) {
  const { t } = useTranslation();
  const gh = r.github;
  return (
    <div className="repo-github">
      {r.description && <p>{r.description}</p>}
      <p>
        {t("integrations.testCommand")}: {r.testCommand ? <code>{r.testCommand}</code> : <span className="muted">{t("integrations.noTestCommand")}</span>}
      </p>
      <p>
        {t("integrations.protectedBranches")}: {r.protectedBranches.join(", ")}
      </p>
      {(!gh || gh.sync.status === "none") && <p className="muted">{t("github.repoNotRead")}</p>}
      {gh?.sync.status === "pending" && <p className="muted">{t("github.repoReading")}</p>}
      {gh?.sync.status === "ok" && <p className="muted">{t("github.repoInstalled", { branch: gh.defaultBranch })}</p>}
      {gh?.protection === "protected" && <p className="muted">{t("github.protected")}</p>}
    </div>
  );
}
