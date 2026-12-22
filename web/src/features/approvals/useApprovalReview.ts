import type { UseQueryResult } from "@tanstack/react-query";
import type { Approval, ApprovalDetail, DiscussionThread, TaskDetail } from "../../api/types";
import { useDiscussion, usePostMessage } from "../planDiscussion/api";
import { useTask } from "../tasks/queries";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useApproval, useDecide } from "./api";

/** What a request is about, and what can be done with it: everything `ApprovalReview` draws, loaded apart from it. */
export interface Review {
  d: ApprovalDetail;
  /** The task as it stands now: what the person asked for, the pull requests a merge takes. */
  task: Pick<UseQueryResult<TaskDetail>, "data" | "error" | "refetch">;
  /** The plan's discussion: changes are asked for there. */
  thread?: DiscussionThread;
  decide: (v: { approve: boolean; comment: string }) => Promise<Approval>;
  /** Sends the planner what to change; it answers with a new revision, which asks for a decision of its own. */
  ask: (text: string) => Promise<unknown>;
}

/** KIN-370: loads a request for whoever shows it, a page or a panel. `review` is there once the request is read. */
export function useApprovalReview(id: string) {
  const query = useApproval(id);
  const d = query.data;
  const taskId = d?.task.id ?? "";
  const task = useTask(taskId, !!d);
  const thread = useDiscussion(taskId, d?.approval.scope === "execute" && d.revision.number > 0);
  const decide = useDecide(id);
  const post = usePostMessage();
  const review: Review | undefined = d && {
    d,
    task,
    thread: thread.data,
    // Always the revision and the hash of the request on the screen: the server refuses any other.
    decide: ({ approve, comment }) => decide.mutateAsync({ approve, comment, planRevision: d.approval.planRevision, planHash: d.approval.planHash,
      // A merge is approved for the changes on screen (KIN-516): a diff that moved since is refused as stale.
      ...(approve && d.fingerprint ? { reviewed: d.fingerprint } : {}) }),
    ask: (text) => post.mutateAsync({ taskId, text, attachments: [] }),
  };
  // The request is shown with what stands above and beside it, so that nothing moves under a hand that reaches for a button.
  const loading = useFirstLoad(query, task, thread);
  return { query, review, loading };
}
