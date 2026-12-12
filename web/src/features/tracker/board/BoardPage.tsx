import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useParams, useSearchParams } from "react-router";
import { isApiError } from "../../../api/client";
import type { Me, Project } from "../../../api/types";
import { Breadcrumb, EmptyState, ErrorState, PageError, PageHeading, PageSkeleton } from "../../../ui/feedback";
import { errorMessage } from "../../../ui/errors";
import { Button, buttonClass } from "../../../ui/Button";
import { Skeleton } from "../../../ui/Skeleton";
import { NotFoundPage } from "../../projects/NotFoundPage";
import { useMembers, useProject, useProjects } from "../../projects/api";
import { ArchiveNotice } from "../ArchiveNotice";
import { useBoard } from "./api";
import { BoardFilterBar } from "./BoardFilters";
import { BoardView } from "./BoardView";
import { activeFilterCount, NO_FILTERS, readFilters, writeFilters, type BoardFilters } from "./model";
import "../styles";

// KIN-245: the kanban board of a project, /projects/:id/board (RFC KB KIN-A-34 §6).

/** The last board opened, for the Board entry of the navigation. */
export const LAST_BOARD_KEY = "kindevai.lastBoard";

function rememberBoard(projectId: string) {
  try {
    localStorage.setItem(LAST_BOARD_KEY, projectId);
  } catch {
    // storage may be unavailable (private mode, a Mini App webview): the nav then opens the first project's board
  }
}

function lastBoard(): string | null {
  try {
    return localStorage.getItem(LAST_BOARD_KEY);
  } catch {
    return null;
  }
}

/** Members (Owner, project admins, members) move and create cards; everyone who sees the project sees the board. */
export const canEditBoard = (me: Me, p: Project) => me.role === "owner" || p.myRole === "project_admin" || p.myRole === "member";

export function BoardPage({ me }: { me: Me }) {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const project = useProject(id);
  const back = { to: `/projects/${encodeURIComponent(id)}`, label: t("projects.back"), className: "tap-link" };

  useEffect(() => {
    if (project.isSuccess) rememberBoard(project.data.id);
  }, [project.isSuccess, project.data?.id]);

  if (project.isPending) return <PageSkeleton back={back} title={t("board.title")} />;
  if (isApiError(project.error, "not_found")) return <NotFoundPage />;
  if (project.isError) {
    return <PageError title={t("board.title")} back={back} message={errorMessage(t, project.error)} onRetry={() => void project.refetch()} />;
  }
  return <ProjectBoard me={me} project={project.data} />;
}

function ProjectBoard({ me, project }: { me: Me; project: Project }) {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const filters = readFilters(params);
  const members = useMembers(project.id, true);
  const editable = canEditBoard(me, project);
  const setFilters = useCallback(
    (f: BoardFilters) => setParams((p) => writeFilters(f, p), { replace: true }),
    [setParams],
  );
  const setQuery = useCallback(
    (q: string) => setParams((p) => writeFilters({ ...readFilters(p), q }, p), { replace: true }),
    [setParams],
  );
  const [holding, setHolding] = useState(false);
  const board = useBoard(project.id, filters, holding);

  return (
    <div className="board-page">
      <Breadcrumb back={{ to: `/projects/${encodeURIComponent(project.id)}`, label: t("board.back", { project: project.name }), className: "tap-link" }} />
      <div className="page-head">
        <PageHeading>{t("board.pageTitle", { project: project.name })}</PageHeading>
      </div>
      {board.data?.provider === "youtrack" ? (
        <ArchiveNotice what="board" projectId={project.id} youtrack={board.data.youtrackProject} />
      ) : (
        <p className="muted board-intro">{editable ? t("board.intro") : t("board.readOnly")}</p>
      )}
      <BoardFilterBar filters={filters} onChange={setFilters} onSearch={setQuery} members={members.data ?? []} labels={board.data?.labels ?? []} />
      <BoardData project={project} board={board} filters={filters} editable={editable} onHold={setHolding} onClear={() => setFilters(NO_FILTERS)} />
    </div>
  );
}

function BoardData({
  project,
  board,
  filters,
  editable,
  onHold,
  onClear,
}: {
  project: Project;
  board: ReturnType<typeof useBoard>;
  filters: BoardFilters;
  editable: boolean;
  onHold: (holding: boolean) => void;
  onClear: () => void;
}) {
  const { t } = useTranslation();
  if (board.isPending) {
    return (
      <div className="board-loading" aria-busy="true" aria-label={t("app.loading")}>
        <Skeleton variant="card" lines={3} />
        <Skeleton variant="card" lines={3} />
        <Skeleton variant="card" lines={3} />
      </div>
    );
  }
  if (board.isError) {
    return <ErrorState title={t("board.loadFailed")} message={errorMessage(t, board.error)} onRetry={() => void board.refetch()} />;
  }
  const filtered = activeFilterCount(filters) > 0;
  return (
    <>
      {filtered && board.data.issues.length === 0 ? (
        <EmptyState
          title={t("board.noMatchTitle")}
          action={
            <Button onClick={onClear}>{t("board.clearFilters")}</Button>
          }
        >
          <p>{t("board.noMatchText")}</p>
        </EmptyState>
      ) : (
        <BoardView projectId={project.id} board={board.data} filters={filters} editable={editable && board.data.provider === "local"} filtered={filtered} onHold={onHold} />
      )}
    </>
  );
}

/** /board — the navigation's Board entry: the last board opened, else the first project's. */
export function BoardRedirectPage() {
  const { t } = useTranslation();
  const projects = useProjects();
  if (projects.isPending) return <PageSkeleton title={t("board.title")} />;
  if (projects.isError) {
    return <PageError title={t("board.title")} message={errorMessage(t, projects.error)} onRetry={() => void projects.refetch()} />;
  }
  const list = projects.data;
  const last = lastBoard();
  const target = list.find((p) => p.id === last) ?? list[0];
  if (target) return <Navigate to={`/projects/${encodeURIComponent(target.id)}/board`} replace />;
  return (
    <>
      <PageHeading>{t("board.title")}</PageHeading>
      <EmptyState
        title={t("projects.emptyTitle")}
        action={
          <Link className={buttonClass("primary")} to="/projects">
            {t("nav.projects")}
          </Link>
        }
      >
        <p>{t("projects.emptyMember")}</p>
      </EmptyState>
    </>
  );
}
