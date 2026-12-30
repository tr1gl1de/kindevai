import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useParams } from "react-router";
import { isApiError } from "../../../api/client";
import type { AgentQueues, Me, Project } from "../../../api/types";
import { EmptyState, ErrorState, PageError, PageHeading, PageSkeleton } from "../../../ui/feedback";
import { errorMessage, useLoadFailed, useShownData } from "../../../ui/errors";
import { Button, buttonClass } from "../../../ui/Button";
import { PageHeader } from "../../../ui/PageHeader";
import { Skeleton } from "../../../ui/Skeleton";
import { useFirstLoad } from "../../../ui/useFirstLoad";
import { useUrlParams } from "../../../ui/useUrlParams";
import { NotFoundPage } from "../../projects/NotFoundPage";
import { useAgentQueues } from "../../queues/api";
import { useMembers, useProject, useProjects } from "../../projects/api";
import { ArchiveNotice } from "../ArchiveNotice";
import { BOARD_POLL_MS, useBoard } from "./api";
import { BoardFilterBar } from "./BoardFilters";
import { BoardView } from "./BoardView";
import { lastBoard, rememberBoard } from "./lastBoard";
import { activeFilterCount, NO_FILTERS, readFilters, writeFilters, type BoardFilters } from "./model";
import { hasAgentWork, workByTask } from "./work";
import { YouTrackIssuePage } from "../youtrack/YouTrackIssuePage";
import { YouTrackBoardPage } from "../youtrack/YouTrackBoardPage";
import "../styles";

// KIN-245: the kanban board of a project, /projects/:id/board (RFC KB KIN-A-34 §6).

/** Members (Owner, project admins, members) move and create cards; everyone who sees the project sees the board. */
export const canEditBoard = (me: Me, p: Project) => me.role === "owner" || p.myRole === "project_admin" || p.myRole === "member";

/** The board, and an issue of a YouTrack board under /projects/:id/youtrack/:issue: one lazy page, so the first visit pays for one. */
export function BoardPage({ me }: { me: Me }) {
  return useParams().issue ? <YouTrackIssuePage /> : <BoardOfProject me={me} />;
}

function BoardOfProject({ me }: { me: Me }) {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const project = useProject(id);
  const failed = useLoadFailed(project);
  const back = { to: `/projects/${encodeURIComponent(id)}`, label: t("projects.back"), className: "tap-link" };

  useEffect(() => {
    if (project.isSuccess) rememberBoard(project.data.id);
  }, [project.isSuccess, project.data?.id]);

  if (project.isPending) return <PageSkeleton back={back} title={t("board.title")} />;
  if (isApiError(project.error, "not_found")) return <NotFoundPage />;
  if (failed || !project.data) {
    return <PageError title={t("board.title")} back={back} message={errorMessage(t, project.error)} onRetry={() => void project.refetch()} />;
  }
  return <ProjectBoard me={me} project={project.data} />;
}

function ProjectBoard({ me, project }: { me: Me; project: Project }) {
  const { t } = useTranslation();
  const [params, changeParams] = useUrlParams();
  const filters = readFilters(params);
  const members = useMembers(project.id, true);
  const editable = canEditBoard(me, project);
  const setFilters = useCallback(
    (patch: Partial<BoardFilters>) => changeParams((p) => writeFilters({ ...readFilters(p), ...patch }, p)),
    [changeParams],
  );
  const [holding, setHolding] = useState(false);
  const archive = params.has("archive");
  const board = useBoard(project.id, filters, holding, archive);
  const read = useShownData(board); // KIN-574: a refused board leaves no labels or project name of its own behind
  // The line about the agent changes a card's height: the board, and the note above it, wait for it once, not for a queue that fails.
  const queue = useAgentQueues(BOARD_POLL_MS, (archive || read?.provider !== "youtrack") && hasAgentWork(read));
  const loading = useFirstLoad(board, queue);
  // KIN-685: cards carry no labels, so the one filtered by is said above the board.
  const label = read?.labels.find((l) => l.id === filters.label)?.name;
  if (!archive && read?.provider === "youtrack") return <YouTrackBoardPage project={project} isOwner={me.role === "owner"} />;

  return (
    <div className="board-page">
      <PageHeader
        back={{ to: `/projects/${encodeURIComponent(project.id)}`, label: project.name, className: "tap-link" }}
        title={t("board.pageTitle", { project: project.name })}
      />
      {!loading && read?.provider === "youtrack" ? (
        <ArchiveNotice what="board" projectId={project.id} youtrack={read.youtrackProject} />
      ) : (
        !editable && <p className="muted board-intro">{t("board.readOnly")}</p>
      )}
      <BoardFilterBar filters={filters} onChange={setFilters} members={members.data ?? []} labels={read?.labels ?? []} />
      {label && <p className="muted small">{t("board.label")}: {label}</p>}
      <BoardData project={project} board={board} queue={queue.data} loading={loading} filters={filters} editable={editable} onHold={setHolding} onClear={() => setFilters(NO_FILTERS)} />
    </div>
  );
}

function BoardData({
  project,
  board,
  queue,
  loading,
  filters,
  editable,
  onHold,
  onClear,
}: {
  project: Project;
  board: ReturnType<typeof useBoard>;
  queue: AgentQueues | undefined;
  loading: boolean;
  filters: BoardFilters;
  editable: boolean;
  onHold: (holding: boolean) => void;
  onClear: () => void;
}) {
  const { t } = useTranslation();
  const work = useMemo(() => workByTask(queue), [queue]);
  const failed = useLoadFailed(board);
  if (board.isPending || (loading && board.isSuccess)) {
    return (
      <div className="board-loading" aria-busy="true" aria-label={t("app.loading")}>
        <Skeleton variant="card" lines={3} />
        <Skeleton variant="card" lines={3} />
        <Skeleton variant="card" lines={3} />
      </div>
    );
  }
  if (failed || !board.data) {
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
        <BoardView projectId={project.id} board={board.data} filters={filters} editable={editable && board.data.provider === "local"} filtered={filtered} settled={!board.isPlaceholderData} work={work} onHold={onHold} />
      )}
    </>
  );
}

/** /board — the navigation's Board entry: the last board opened, else the first project's. */
export function BoardRedirectPage({ isOwner }: { isOwner: boolean }) {
  const { t } = useTranslation();
  const projects = useProjects();
  const failed = useLoadFailed(projects);
  if (projects.isPending) return <PageSkeleton title={t("board.title")} />;
  if (failed || !projects.data) {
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
            {isOwner ? t("projects.emptyAction") : t("nav.projects")}
          </Link>
        }
      >
        <p>{isOwner ? t("projects.emptyOwner") : t("projects.emptyMember")}</p>
      </EmptyState>
    </>
  );
}
