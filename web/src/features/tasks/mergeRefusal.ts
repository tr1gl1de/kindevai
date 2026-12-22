import type { TFunction } from "i18next";
import type { MergeCause, PullRequest, TaskDetail } from "../../api/types";

/** The causes there are words for; a newer server's cause is told as not known. */
const KNOWN: Record<MergeCause, true> = {
  conflict: true, head_moved: true, base_changed: true, base_modified: true, behind: true, check_required: true,
  review_required: true, blocked: true, protected_branch: true, not_green: true, draft: true, closed: true,
  merge_commits_disabled: true, merge_queue: true, permission: true, unknown: true,
};
export const MERGE_CAUSES = Object.keys(KNOWN) as MergeCause[];

export interface MergeRefusal {
  pr: PullRequest;
  cause: MergeCause;
  /** The task has other pull requests too: the sentence names the repository. */
  several: boolean;
}

/**
 * KIN-528: the refused merge that holds a task, from the server's typed cause only: GitHub's sentence is not read here.
 */
export function mergeRefusalOf(d: TaskDetail): MergeRefusal | undefined {
  if (d.task.state !== "BLOCKED" || d.task.blockReason !== "ci") return undefined;
  const current = (d.pullRequests ?? []).filter((p) => p.current !== false);
  const pr = current.find((p) => p.merge === "failed" && p.mergeCause);
  if (!pr?.mergeCause) return undefined;
  return { pr, cause: Object.hasOwn(KNOWN, pr.mergeCause) ? pr.mergeCause : "unknown", several: current.length > 1 };
}

/** The cause in one sentence, the next step that fits it, and the conflicting files when known (untrusted paths). */
export function mergeRefusalWords(t: TFunction, { pr, cause, several }: MergeRefusal) {
  const base = pr.base || "dev";
  const sentence = t(`mergeRefusal.what_${cause}`, { base });
  const files = pr.mergeConflicts ?? [];
  const more = Math.max(0, (pr.mergeConflictsTotal ?? files.length) - files.length);
  return {
    happened: several ? t("mergeRefusal.ofRepository", { repository: pr.repository, sentence }) : sentence,
    todo: t(`mergeRefusal.do_${cause}`, { base }),
    files,
    moreText: more > 0 ? t(pr.mergeConflictsAtLeast ? "mergeRefusal.moreFilesAtLeast" : "mergeRefusal.moreFiles", { n: more }) : "",
  };
}

/**
 * The words of "Retry merge": after a conflict it is the person's leave for the agent to resolve it (the server's
 * allowConflictRounds), and the button says that.
 */
export function retryMergeWords(t: TFunction, d: TaskDetail) {
  return mergeRefusalOf(d)?.cause === "conflict"
    ? { label: t("mergeRefusal.resolve"), title: t("mergeRefusal.resolveTitle"), hint: t("mergeRefusal.resolveHint"), done: t("mergeRefusal.resolveDone") }
    : { label: t("tasks.retryMerge"), title: t("taskPage.confirm_retryMerge"), hint: t("tasks.retryMergeHint"), done: t("tasks.retryMergeDone") };
}
