import { useCallback, useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../../api/client";
import type { IssueCard, YouTrackBoard, YouTrackIssueList } from "../../../api/types";
import { Button, buttonClass } from "../../../ui/Button";
import { errorMessage } from "../../../ui/errors";
import { EmptyState, ErrorState } from "../../../ui/feedback";
import { Segmented } from "../../../ui/Segmented";
import { Skeleton } from "../../../ui/Skeleton";
import { useNotify } from "../../../ui/notify";
import { useWidth } from "../../../ui/useWidth";
import { useAgentQueues } from "../../queues/api";
import { BOARD_POLL_MS } from "../board/api";
import { BoardView } from "../board/BoardView";
import { NO_FILTERS } from "../board/model";
import { hasAgentWork, workByTask } from "../board/work";
import { useDismissMove, useMoveYouTrackIssue, useYouTrackBoard, useYouTrackIssues } from "./api";
import { IssueFilterBar } from "./IssueFilterBar";
import { IssueTable } from "./IssueTable";
import { issueFilterCount, issueHref, NO_ISSUE_FILTERS, refusalKind, toBoard, writeIssueFilters, type IssueFilters, type IssuesView } from "./model";
import { SyncStatus } from "./SyncStatus";
import "../styles";

/** Below this width of its own place the board shows one column at a time, whatever the window's width is. */
const ONE_COLUMN_BELOW = 560;

export interface IssuesPlace {
  projectId: string;
  isOwner: boolean;
  /** May move cards, as on the built-in board. */
  canMove: boolean;
  view: IssuesView;
  filters: IssueFilters;
  /** The first issue of the list's page. */
  offset: number;
  onView: (view: IssuesView) => void;
  onFilters: (patch: Partial<IssueFilters>) => void;
  onOffset: (offset: number) => void;
  /** Under the issues; it comes with them, so nothing moves while they load. */
  after?: ReactNode;
}

/**
 * The issues of a project's YouTrack, as a board or a list, with their filters and how old they are. It keeps nothing of
 * the address itself and follows the width it is given, so it works as a page and beside something else.
 */
export function YouTrackIssues(place: IssuesPlace) {
  const { projectId, isOwner, view, filters, offset } = place;
  const { t } = useTranslation();
  const [root, setRoot] = useState<HTMLDivElement | null>(null);
  const width = useWidth(root);
  // While a card is held the board does not change under the hand.
  const [holding, setHolding] = useState(false);
  const board = useYouTrackBoard(projectId, filters, view === "board", holding);
  const list = useYouTrackIssues(projectId, filters, offset, view === "list");
  const shown = view === "board" ? board : list;
  const data = shown.data;
  // Closed, unlinked or gone since: nothing that was read before may stay on the screen.
  const over = ["board_closed", "not_bound", "not_configured", "local_tracker", "not_found"].some((code) => isApiError(shown.error, code));
  if (!data || over) {
    return shown.isError ? (
      <>
        <Refused projectId={projectId} error={shown.error} onRetry={() => void shown.refetch()} />
        {place.after}
      </>
    ) : (
      <div className="board-loading" aria-busy="true" aria-label={t("app.loading")}>
        <Skeleton variant="card" lines={3} />
        <Skeleton variant="card" lines={3} />
        <Skeleton variant="card" lines={3} />
      </div>
    );
  }
  return (
    <div ref={setRoot} className="youtrack-issues">
      <SyncStatus projectId={projectId} status={data.status} isOwner={isOwner} />
      {shown.isError && <ErrorState title={t("youtrackIssues.stale")} message={errorMessage(t, shown.error)} onRetry={() => void shown.refetch()} />}
      <Segmented
        label={t("youtrackIssues.view")}
        hideLegend
        className="youtrack-view"
        value={view}
        onChange={place.onView}
        options={(["board", "list"] as const).map((v) => ({ value: v, label: t(`youtrackIssues.view_${v}`) }))}
      />
      <IssueFilterBar filters={filters} view={view} facets={data.facets} onChange={place.onFilters} />
      {view === "board" && filters.tag && <p className="muted small">{t("youtrackIssues.tag")}: {filters.tag}</p>}
      <Found {...place} data={data} narrow={width === undefined ? undefined : width < ONE_COLUMN_BELOW} settled={!shown.isPlaceholderData} onHold={setHolding} />
      {place.after}
    </div>
  );
}

function Found({ data, narrow, settled, onHold, ...place }: IssuesPlace & { data: YouTrackBoard | YouTrackIssueList; narrow?: boolean; settled: boolean; onHold: (holding: boolean) => void }) {
  const { t } = useTranslation();
  const filtered = issueFilterCount(place.filters) > 0;
  if (data.issues.length === 0 && "total" in data && data.total > 0) {
    // An old address: the list has become shorter than the page it asks for.
    return (
      <EmptyState title={t("youtrackIssues.pageGone")} action={<Button onClick={() => place.onOffset(0)}>{t("youtrackIssues.firstPage")}</Button>}>
        <p>{t("youtrackIssues.pageGoneText")}</p>
      </EmptyState>
    );
  }
  if (data.issues.length === 0 && (filtered || data.status.syncedAt)) {
    return filtered ? (
      <EmptyState title={t("youtrackIssues.noMatch")} action={<Button onClick={() => place.onFilters(NO_ISSUE_FILTERS)}>{t("board.clearFilters")}</Button>}>
        <p>{t("board.noMatchText")}</p>
      </EmptyState>
    ) : (
      <EmptyState title={t("youtrackIssues.empty", { key: data.status.shortName })}>
        <p>{t("youtrackIssues.emptyText")}</p>
      </EmptyState>
    );
  }
  if (data.issues.length === 0) return null; // the status above says that they are being read, or why not
  return "columns" in data ? <AsBoard {...place} data={data} narrow={narrow} settled={settled} filtered={filtered} onHold={onHold} /> : <AsList {...place} data={data} />;
}

function AsBoard({ projectId, canMove, filters, data, narrow, settled, filtered, onHold }: IssuesPlace & { data: YouTrackBoard; narrow?: boolean; settled: boolean; filtered: boolean; onHold: (holding: boolean) => void }) {
  const { t } = useTranslation();
  const board = useMemo(
    () =>
      toBoard(projectId, data, {
        other: t("youtrackIssues.otherStates"),
        noState: t("youtrackIssues.noState"),
        restricted: t("youtrackIssues.restricted"),
        moving: t("youtrackIssues.moving"),
        refused: (code, column) => t(`youtrackIssues.refused_${refusalKind(code)}`, { column }),
      }),
    [projectId, data, t],
  );
  const queue = useAgentQueues(BOARD_POLL_MS, hasAgentWork(board)).data;
  const work = useMemo(() => workByTask(queue), [queue]);
  const href = useCallback((c: IssueCard) => issueHref(projectId, c.key), [projectId]);
  const move = useMoveYouTrackIssue(projectId);
  const notify = useNotify();
  const dismiss = useDismissMove(projectId, (key, error) => notify(t("youtrackIssues.dismissFailed", { key, reason: errorMessage(t, error) })));
  return (
    <BoardView
      projectId={projectId}
      board={board}
      filters={NO_FILTERS}
      viewKey={`youtrack ${projectId} ${writeIssueFilters(filters, new URLSearchParams()).toString()}`}
      editable={canMove}
      filtered={filtered}
      settled={settled}
      work={work}
      onHold={onHold}
      narrow={narrow}
      cardHref={href}
      elsewhere={{
        move: ({ key, req }) => move.mutateAsync({ issueId: key, columnId: req.columnId, state: data.columns.find((c) => c.id === req.columnId)?.states[0] ?? "" }),
        sent: (key, column) => t("youtrackIssues.moveSent", { key, column }),
        dismiss: (key) => dismiss.mutate(key),
      }}
    />
  );
}

function AsList({ projectId, offset, onOffset, data }: IssuesPlace & { data: YouTrackIssueList }) {
  const { t } = useTranslation();
  const last = Math.min(offset + data.issues.length, data.total);
  return (
    <>
      <IssueTable issues={data.issues} href={(id) => issueHref(projectId, id)} />
      <nav className="row youtrack-pages" aria-label={t("youtrackIssues.pages")}>
        <output className="muted small">{t("youtrackIssues.range", { from: offset + 1, to: last, count: data.total })}</output>
        {data.total > data.pageSize && (
          <>
            <Button size="sm" disabled={offset === 0} onClick={() => onOffset(Math.max(0, offset - data.pageSize))}>
              {t("youtrackIssues.newer")}
            </Button>
            <Button size="sm" disabled={last >= data.total} onClick={() => onOffset(offset + data.pageSize)}>
              {t("youtrackIssues.older")}
            </Button>
          </>
        )}
      </nav>
    </>
  );
}

/** Why there is nothing to see, and who can change it. */
export function Refused({ projectId, error, onRetry }: { projectId: string; error: unknown; onRetry: () => void }) {
  const { t } = useTranslation();
  const project = `/projects/${encodeURIComponent(projectId)}`;
  if (isApiError(error, "board_closed")) {
    return (
      <EmptyState title={t("youtrackIssues.closed")}>
        <p>{t("youtrackIssues.closedText")}</p>
      </EmptyState>
    );
  }
  if (isApiError(error, "not_bound") || isApiError(error, "not_configured")) {
    return (
      <EmptyState
        title={t("youtrackIssues.notLinked")}
        action={
          <Link className={buttonClass("primary")} to={`${project}/tracker`}>
            {t("youtrackIssues.toLink")}
          </Link>
        }
      >
        <p>{t("youtrackIssues.notLinkedText")}</p>
      </EmptyState>
    );
  }
  return <ErrorState title={t("youtrackIssues.loadFailed")} message={errorMessage(t, error)} onRetry={onRetry} />;
}
