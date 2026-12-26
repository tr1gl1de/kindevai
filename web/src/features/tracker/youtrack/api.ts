import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../../api/client";
import type { BoardAccess, YouTrackBoard, YouTrackIssueList, YouTrackIssuePage, YouTrackRunChoices, YouTrackRunResult } from "../../../api/types";
import { BOARD_POLL_MS, fetchBoard } from "../board/api";
import { issuesBase, moveIssue, writeIssueFilters, type IssueFilters } from "./model";
import { useLastShown } from "../../../ui/lastShown";

// KIN-380: a YouTrack project's issues. The panel answers from its copy; only an issue's page has YouTrack asked.

export const youtrackKey = (projectId: string) => ["youtrack-issues", projectId] as const;

const moveKey = (projectId: string) => ["youtrack-move", projectId] as const;

const query = (f: IssueFilters, more?: Record<string, string>) => {
  const sp = writeIssueFilters(f, new URLSearchParams(more));
  return sp.size ? `?${sp.toString()}` : "";
};

export function useYouTrackBoard(projectId: string, filters: IssueFilters, enabled: boolean, holding: boolean) {
  const paused = useIsMutating({ mutationKey: moveKey(projectId) }) > 0 || holding;
  const path = `${issuesBase(projectId)}/board${query(filters)}`;
  const q = useQuery({
    queryKey: [...youtrackKey(projectId), "board", path],
    meta: { scope: `youtrack ${projectId}` },
    queryFn: ({ signal }) => fetchBoard<YouTrackBoard>(path, signal),
    enabled,
    refetchInterval: paused ? false : BOARD_POLL_MS,
    refetchIntervalInBackground: false,
    placeholderData: (prev) => prev,
  });
  return useLastShown(q, projectId, path);
}

export function useYouTrackIssues(projectId: string, filters: IssueFilters, offset: number, enabled: boolean) {
  const path = `${issuesBase(projectId)}/issues${query(filters, offset ? { offset: String(offset) } : undefined)}`;
  const q = useQuery({
    queryKey: [...youtrackKey(projectId), "list", path],
    meta: { scope: `youtrack ${projectId}` },
    queryFn: ({ signal }) => api<YouTrackIssueList>("GET", path, undefined, signal),
    enabled,
    refetchInterval: BOARD_POLL_MS,
    refetchIntervalInBackground: false,
    placeholderData: (prev) => prev,
  });
  return useLastShown(q, projectId, path);
}

const issuePath = (projectId: string, issueId: string) => `${issuesBase(projectId)}/issues/${encodeURIComponent(issueId)}`;
const issueKey = (projectId: string, issueId: string) => [...youtrackKey(projectId), "issue", issueId] as const;

/**
 * An issue's page: asked again every second while YouTrack is being read, like the board otherwise. `every: false` (the
 * task page, KIN-690) waits for a first reading only and then stops: a reading costs YouTrack a call.
 */
export function useYouTrackIssue(projectId: string, issueId: string, { enabled = true, every = BOARD_POLL_MS as number | false } = {}) {
  return useQuery({
    queryKey: issueKey(projectId, issueId),
    queryFn: ({ signal }) => api<YouTrackIssuePage>("GET", issuePath(projectId, issueId), undefined, signal),
    enabled,
    refetchInterval: (q) => {
      const d = q.state.data;
      if (every !== false) return d?.loading ? 1000 : every;
      return d?.loading && !d.detail && !q.state.error ? 1000 : false;
    },
    refetchIntervalInBackground: false,
  });
}

/** Has YouTrack asked again for an issue. */
export function useReadAgain(projectId: string, issueId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<YouTrackIssuePage>("GET", `${issuePath(projectId, issueId)}?fresh=true`),
    onSuccess: () => qc.invalidateQueries({ queryKey: issueKey(projectId, issueId) }),
  });
}

/**
 * Moves an issue on the board: at once on the screen, then the server's word. It says so before YouTrack has answered; a
 * refusal comes with a later answer of the board.
 */
export function useMoveYouTrackIssue(projectId: string) {
  const qc = useQueryClient();
  const boards = { queryKey: [...youtrackKey(projectId), "board"] };
  return useMutation({
    mutationKey: moveKey(projectId),
    mutationFn: ({ issueId, state }: { issueId: string; columnId: string; state: string }) => api<void>("POST", `${issuePath(projectId, issueId)}/move`, { state }),
    onMutate: async ({ issueId, columnId }) => {
      await qc.cancelQueries(boards);
      const before = qc.getQueriesData<YouTrackBoard>(boards);
      qc.setQueriesData<YouTrackBoard>(boards, (b) => b && moveIssue(b, issueId, columnId));
      return { before };
    },
    onError: (_e, _v, ctx) => ctx?.before.forEach(([key, b]) => qc.setQueryData(key, b)),
    onSettled: () => qc.invalidateQueries({ queryKey: youtrackKey(projectId) }),
  });
}

/** Closes the note of a refused move: gone from the card at once. */
export function useDismissMove(projectId: string, onFail: (issueId: string, error: unknown) => void) {
  const qc = useQueryClient();
  const boards = { queryKey: [...youtrackKey(projectId), "board"] };
  return useMutation({
    mutationFn: (issueId: string) => api<void>("DELETE", `${issuePath(projectId, issueId)}/move`),
    onMutate: async (issueId) => {
      await qc.cancelQueries(boards);
      const before = qc.getQueriesData<YouTrackBoard>(boards);
      qc.setQueriesData<YouTrackBoard>(boards, (b) => b && { ...b, issues: b.issues.map((i) => (i.id === issueId ? { ...i, move: undefined } : i)) });
      return { before };
    },
    onError: (e, issueId, ctx) => {
      ctx?.before.forEach(([key, b]) => qc.setQueryData(key, b));
      onFail(issueId, e);
    },
    onSettled: () => qc.invalidateQueries({ queryKey: youtrackKey(projectId) }),
  });
}

/** What may be chosen before a run; the machines come and go, so it is asked again each time the form opens. */
export function useRunChoices(projectId: string) {
  return useQuery({
    queryKey: [...youtrackKey(projectId), "run-choices"],
    queryFn: ({ signal }) => api<YouTrackRunChoices>("GET", `${issuesBase(projectId)}/run-choices`, undefined, signal),
    staleTime: 0,
  });
}

export function useRunIssue(projectId: string, issueId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: { repository: string; agent: string; requestKey: string }) => api<YouTrackRunResult>("POST", `${issuePath(projectId, issueId)}/run`, req),
    onSettled: () =>
      Promise.all([["issue", issueId], youtrackKey(projectId), ["blockers"], ["tasks"]].map((queryKey) => qc.invalidateQueries({ queryKey }))),
  });
}

export function useSetBoardAccess(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (access: BoardAccess) => api<{ access: BoardAccess }>("PUT", `${issuesBase(projectId)}/board/access`, { access }),
    onSuccess: () => Promise.all([youtrackKey(projectId), ["integrations"]].map((queryKey) => qc.invalidateQueries({ queryKey }))),
  });
}

export function useRefreshIssues(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<void>("POST", `${issuesBase(projectId)}/board/refresh`),
    onSuccess: () => qc.invalidateQueries({ queryKey: youtrackKey(projectId) }),
  });
}
