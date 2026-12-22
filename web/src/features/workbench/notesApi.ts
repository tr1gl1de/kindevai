import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { usePaused, useReadOnResume } from "../thinking/paused";
import { api } from "../../api/client";

/** KIN-398: a message to the agent while the task works, and the attempt that read it (null: the next one reads it). */
export interface AgentNote {
  id: string;
  author: string;
  /** Untrusted: render as text. */
  text: string;
  createdAt: string;
  /** One's own notes only: the draft's key (KIN-620). */
  requestKey?: string;
  read: { stepId: string; stepTitle: string; attempt: number; at: string } | null;
}

export interface AgentNotes {
  notes: AgentNote[];
  canWrite: boolean;
  maxMessageChars: number;
}

const key = (taskId: string) => ["tasks", taskId, "notes"] as const;
const path = (taskId: string) => `/api/tasks/${encodeURIComponent(taskId)}/notes`;

/** The notes, read now. */
export const readNotes = (taskId: string) => api<AgentNotes>("GET", path(taskId));

/** The notes; asked again every 15 s while the task works (`live`), so "read" follows the agent. */
export function useAgentNotes(taskId: string, live: boolean) {
  const paused = usePaused();
  const q = useQuery({
    queryKey: key(taskId),
    queryFn: ({ signal }) => api<AgentNotes>("GET", path(taskId), undefined, signal),
    refetchInterval: live && !paused ? 15_000 : false,
    refetchIntervalInBackground: false,
  });
  useReadOnResume(paused, () => q.refetch({ cancelRefetch: false }));
  return q;
}

/** The task is part of the message: one that waited goes where it was written, whatever is on screen by then (KIN-581). */
export function usePostAgentNote() {
  const qc = useQueryClient();
  return useMutation({
    // requestKey (KIN-430): the same for every try of one draft, so a retry after a lost answer stores the note once.
    mutationFn: ({ taskId, text, requestKey, signal }: { taskId: string; text: string; requestKey: string; signal?: AbortSignal }) => api<AgentNote>("POST", path(taskId), { text, requestKey }, signal),
    onSettled: (_, _e, { taskId }) => qc.invalidateQueries({ queryKey: key(taskId) }),
  });
}
