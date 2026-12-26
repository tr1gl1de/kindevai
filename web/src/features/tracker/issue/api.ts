import { useInfiniteQuery, useMutation, useQuery, useQueryClient, type InfiniteData, type QueryClient } from "@tanstack/react-query";
import { useRef } from "react";
import { api, isApiError } from "../../../api/client";
import type {
  AddLinkRequest, IssueComment, IssueDetail, IssueEvent, IssueLabel, IssueRun, LabelRequest, MoveIssueRequest, PatchIssueRequest,
  RunIssueRequest, RunIssueResponse,
} from "../../../api/types";
import { cardAttachmentsKey } from "../../cardAttachments/api";
import { boardKey } from "../board/api";
import { saveChanges, type IssueChanges } from "./model";

// KIN-246: the card page's data. The card is polled while the page is visible (the agent moves it and its task moves
// on); comments, history and runs follow at a slower pace.

const POLL_MS = 5000;
const SLOW_POLL_MS = 15_000;
export const COMMENTS_PAGE = 200;
export const HISTORY_LIMIT = 1000;

const path = (key: string) => `/api/issues/${encodeURIComponent(key)}`;
const projectPath = (id: string) => `/api/projects/${encodeURIComponent(id)}`;

const keys = {
  one: (key: string) => ["issue", key] as const,
  comments: (key: string) => ["issue", key, "comments"] as const,
  history: (key: string) => ["issue", key, "history"] as const,
  runs: (key: string) => ["issue", key, "runs"] as const,
  labels: (projectId: string) => ["tracker-labels", projectId] as const,
};

const polled = (ms: number) => ({ refetchInterval: ms, refetchIntervalInBackground: false });

/** `every: false`: read once; a focused window or a retry asks again (the task page, KIN-690). */
export function useIssuePage(key: string, { enabled = true, every = POLL_MS as number | false } = {}) {
  return useQuery({
    queryKey: keys.one(key),
    queryFn: ({ signal }) => api<IssueDetail>("GET", path(key), undefined, signal),
    enabled,
    // A card that is gone stays gone; after any other failure the polling goes on, so a blip heals itself.
    refetchInterval: (q) => (isApiError(q.state.error, "not_found") ? false : every),
    refetchIntervalInBackground: false,
  });
}

export const useLabels = (projectId: string) =>
  useQuery({
    queryKey: keys.labels(projectId),
    queryFn: ({ signal }) => api<IssueLabel[]>("GET", `${projectPath(projectId)}/labels`, undefined, signal),
  });

export const useHistory = (key: string) =>
  useQuery({
    queryKey: keys.history(key),
    queryFn: ({ signal }) => api<IssueEvent[]>("GET", `${path(key)}/history?limit=${HISTORY_LIMIT}`, undefined, signal),
    ...polled(SLOW_POLL_MS),
  });

export const useIssueRuns = (key: string) =>
  useQuery({
    queryKey: keys.runs(key),
    queryFn: ({ signal }) => api<IssueRun[]>("GET", `${path(key)}/runs`, undefined, signal),
    ...polled(SLOW_POLL_MS),
  });

/** Comments oldest first, a page at a time. */
export const useComments = (key: string) =>
  useInfiniteQuery({
    queryKey: keys.comments(key),
    queryFn: ({ signal, pageParam }) =>
      api<IssueComment[]>("GET", `${path(key)}/comments?limit=${COMMENTS_PAGE}&offset=${pageParam}`, undefined, signal),
    initialPageParam: 0,
    getNextPageParam: (last, all) => (last.length === COMMENTS_PAGE ? all.length * COMMENTS_PAGE : undefined),
    ...polled(SLOW_POLL_MS),
  });

/** Puts the server's card into the cache; a poll still in flight must not bring the old one back. */
async function store(qc: QueryClient, d: IssueDetail) {
  await qc.cancelQueries({ queryKey: keys.one(d.key), exact: true });
  qc.setQueryData(keys.one(d.key), d);
}

/** After a change of the card: its history, runs and links, and the board. */
function refresh(qc: QueryClient, issue: IssueDetail) {
  void qc.invalidateQueries({ queryKey: keys.one(issue.key) });
  void qc.invalidateQueries({ queryKey: boardKey(issue.projectId) });
}

/** Saves changes made to base; rejects with EditConflict when someone changed the same field (model.ts saveChanges). */
export function useSaveIssue(issue: IssueDetail) {
  const qc = useQueryClient();
  // What this form saved last: a second quick change starts from it, not from the card drawn before the first answer.
  const own = useRef<IssueDetail | undefined>(undefined);
  return useMutation({
    // One save after another: a quick second one sees the version the first returned.
    scope: { id: `issue-${issue.key}` },
    mutationFn: async ({ base: seen, changes }: { base: IssueDetail; changes: IssueChanges }) => {
      const base = own.current && own.current.version > seen.version ? own.current : seen;
      const saved = await saveChanges(
        {
          current: () => qc.getQueryData<IssueDetail>(keys.one(issue.key)) ?? base,
          reload: async () => {
            const d = await api<IssueDetail>("GET", path(issue.key));
            await store(qc, d);
            return d;
          },
          patch: (req: PatchIssueRequest) => api<IssueDetail>("PATCH", path(issue.key), req),
        },
        base,
        changes,
      );
      own.current = saved;
      await store(qc, saved);
      return saved;
    },
    onSettled: () => refresh(qc, issue),
  });
}

/** Moves the card to the end of a column; cancelTask confirms cancelling the agent's active task. */
export function useMoveToColumn(issue: IssueDetail) {
  const qc = useQueryClient();
  return useMutation({
    scope: { id: `issue-${issue.key}` },
    mutationFn: async ({ columnId, cancelTask }: { columnId: string; cancelTask?: boolean }) => {
      const version = qc.getQueryData<IssueDetail>(keys.one(issue.key))?.version ?? issue.version;
      const req: MoveIssueRequest = { columnId, version, ...(cancelTask ? { cancelTask } : {}) };
      await store(qc, await api<IssueDetail>("POST", `${path(issue.key)}/move`, req));
    },
    onSettled: () => refresh(qc, issue),
  });
}

export function useRunAgent(issue: IssueDetail) {
  const qc = useQueryClient();
  return useMutation({
    // version: the card's runVersion the person saw when they chose to run it (KIN-385).
    mutationFn: ({ force, version }: { force: boolean; version: string }) =>
      api<RunIssueResponse>("POST", `${path(issue.key)}/run`, { ...(force ? { force } : {}), ...(version ? { version } : {}) } satisfies RunIssueRequest),
    onSettled: (_d, e) => {
      refresh(qc, issue);
      void qc.invalidateQueries({ queryKey: ["tasks"] });
      if (isApiError(e, "card_changed")) {
        // The person looks again: comments and files are read anew too, not at their slower pace.
        void qc.invalidateQueries({ queryKey: ["issue", issue.key] });
        void qc.invalidateQueries({ queryKey: cardAttachmentsKey(issue.key) });
      }
    },
  });
}

export function useDeleteIssue(issue: IssueDetail) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<void>("DELETE", `${path(issue.key)}?version=${issue.version}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: boardKey(issue.projectId) }),
    onError: () => refresh(qc, issue),
  });
}

export function useChangeLink(issue: IssueDetail) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ add, link }: { add: boolean; link: AddLinkRequest }) => api<void>(add ? "POST" : "DELETE", `${path(issue.key)}/links`, link),
    onSettled: async (_d, _e, { link }) => {
      refresh(qc, issue);
      await qc.invalidateQueries({ queryKey: keys.one(link.issueKey) });
    },
  });
}

export function useCreateLabel(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: LabelRequest) => api<IssueLabel>("POST", `${projectPath(projectId)}/labels`, req),
    onSuccess: (l) => qc.setQueryData<IssueLabel[]>(keys.labels(projectId), (ls) => [...(ls ?? []), l]),
  });
}

/** Adds (no id), edits (id and body) or deletes (id, no body) a comment. */
export function useChangeComment(issueKey: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, body }: { id?: string; body?: string }) => {
      const url = `${path(issueKey)}/comments${id ? `/${encodeURIComponent(id)}` : ""}`;
      if (body === undefined) return api<void>("DELETE", url);
      const saved = await api<IssueComment>(id ? "PATCH" : "POST", url, { body });
      if (id) {
        qc.setQueryData<InfiniteData<IssueComment[], number>>(keys.comments(issueKey), (d) =>
          d && { ...d, pages: d.pages.map((p) => p.map((c) => (c.id === id ? saved : c))) },
        );
      }
    },
    onSettled: async () => {
      void qc.invalidateQueries({ queryKey: keys.history(issueKey) });
      await qc.invalidateQueries({ queryKey: keys.comments(issueKey) });
    },
  });
}
