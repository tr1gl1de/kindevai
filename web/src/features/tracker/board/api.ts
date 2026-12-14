import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, api } from "../../../api/client";
import type { Board, CreateIssueRequest, IssueDetail, MoveIssueRequest } from "../../../api/types";
import { boardPath, moveTo, spotOf, type BoardFilters } from "./model";

// KIN-245: the board's data — a conditional GET polled while the page is visible, quick create and moves with an
// optimistic update.

/** RFC KB KIN-A-34 §10: the board polls every 5 s while the tab is visible; a 304 costs the server one lookup. */
export const BOARD_POLL_MS = 5000;

export const boardKey = (projectId: string) => ["board", projectId] as const;
/** The query of one filtered view of the board. */
export const boardViewKey = (projectId: string, filters: BoardFilters) => [...boardKey(projectId), boardPath(projectId, filters)] as const;

/** The last ETag and board per URL: a 304 answer reuses them. Bounded: one entry per filtered view visited. */
const validators = new Map<string, { etag: string; board: unknown }>();
const MAX_VALIDATORS = 32;

/** GET …/board with If-None-Match; on 304 the board we already have. Errors as ApiError, like api(). */
export async function fetchBoard<T = Board>(path: string, signal?: AbortSignal): Promise<T> {
  const known = validators.get(path);
  let res: Response;
  try {
    res = await fetch(path, {
      signal,
      credentials: "same-origin",
      headers: known ? { Accept: "application/json", "If-None-Match": known.etag } : { Accept: "application/json" },
    });
  } catch (e) {
    if (signal?.aborted) throw e;
    throw new ApiError(0, "network");
  }
  if (res.status === 304 && known) return known.board as T;
  if (!res.ok || res.status === 304) {
    // An error body is read like api() reads it; a 304 without a board we know is retried without the validator.
    if (res.status === 304) {
      validators.delete(path);
      return fetchBoard<T>(path, signal);
    }
    const body = (await res.json().catch(() => undefined)) as { error?: string; field?: string; message?: string } | undefined;
    throw new ApiError(res.status, body?.error ?? "unknown", body?.field, body?.message);
  }
  const board = (await res.json()) as T;
  const etag = res.headers.get("ETag");
  if (etag) {
    validators.delete(path);
    validators.set(path, { etag, board });
    if (validators.size > MAX_VALIDATORS) validators.delete(validators.keys().next().value as string);
  }
  return board;
}

const moveKey = (projectId: string) => ["board-move", projectId] as const;

/**
 * The project's board under the filters; polls while the tab is visible, except while a move is in flight (a poll
 * must not overwrite the optimistic board) or a card is held (the cards must not shift under it).
 */
export function useBoard(projectId: string, filters: BoardFilters, holding: boolean, archive = true) {
  const path = boardPath(projectId, filters);
  const paused = useIsMutating({ mutationKey: moveKey(projectId) }) > 0 || holding;
  return useQuery({
    queryKey: boardViewKey(projectId, filters),
    queryFn: ({ signal }) => fetchBoard(path, signal),
    // A project on YouTrack shows that board instead; its old one is asked for again only when somebody opens it (archive).
    refetchInterval: (q) => (paused || (!archive && q.state.data?.provider === "youtrack") ? false : BOARD_POLL_MS),
    refetchIntervalInBackground: false, // a hidden tab does not poll
    placeholderData: (prev) => prev, // a filter change keeps the old board on screen until the new one arrives
  });
}

export interface MoveVars {
  /** The card's key (the API path) and id (the optimistic update). */
  key: string;
  cardId: string;
  index: number;
  req: MoveIssueRequest;
}

/**
 * Moves a card: the board under queryKey changes at once; on an error it is put back (the caller tells why) and
 * the board reloads. The server answers with the card's new version and rank. Moves run one after another (scope),
 * each with the version the previous one returned, so a quick second move of a card is not a conflict with itself.
 */
export function useMoveIssue(
  projectId: string,
  queryKey: readonly unknown[],
  on?: {
    /** Right before a refused card goes back. */
    beforeReturn: () => void;
    /** The moved card as the server has it now, right before the board shows it. */
    beforeSaved: (card: IssueDetail) => void;
  },
) {
  const qc = useQueryClient();
  return useMutation({
    mutationKey: moveKey(projectId),
    scope: { id: `board-move-${projectId}` },
    mutationFn: (v: MoveVars) => {
      const version = qc.getQueryData<Board>(queryKey)?.issues.find((c) => c.id === v.cardId)?.version ?? v.req.version;
      return api<IssueDetail>("POST", `/api/issues/${encodeURIComponent(v.key)}/move`, { ...v.req, version });
    },
    onMutate: async (v) => {
      await qc.cancelQueries({ queryKey });
      const before = qc.getQueryData<Board>(queryKey);
      if (before) qc.setQueryData<Board>(queryKey, moveTo(before, v.cardId, v.req.columnId, v.index));
      return { from: before && spotOf(before, v.cardId) };
    },
    // Only this card goes back: moves queued after it stay as shown, and cards keep the versions they have now.
    onError: (_e, v, ctx) => {
      const from = ctx?.from;
      if (!from) return;
      on?.beforeReturn();
      qc.setQueryData<Board>(queryKey, (b) => b && moveTo(b, v.cardId, from.columnId, from.index));
    },
    onSuccess: (d) => {
      on?.beforeSaved(d);
      qc.setQueryData<Board>(queryKey, (b) =>
        b && { ...b, issues: b.issues.map((c) => (c.id === d.id ? { ...c, version: d.version, rank: d.rank, task: d.task } : c)) },
      );
    },
    // The last move in the queue reloads the board: an earlier reload would undo what the next ones already show.
    onSettled: () => {
      if (qc.isMutating({ mutationKey: moveKey(projectId) }) === 1) return qc.invalidateQueries({ queryKey: boardKey(projectId) });
    },
  });
}

/** Quick create: POST /api/projects/{id}/issues into a column; 201 with the new card. */
export function useCreateIssue(projectId: string, beforeShown: (card: IssueDetail) => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: CreateIssueRequest) => api<IssueDetail>("POST", `/api/projects/${encodeURIComponent(projectId)}/issues`, req),
    onSuccess: (card) => {
      beforeShown(card);
      return qc.invalidateQueries({ queryKey: boardKey(projectId) });
    },
  });
}
