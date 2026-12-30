import { useState } from "react";
import { isApiError } from "../../api/client";
import type { Task } from "../../api/types";
import { useCappedWait } from "../../ui/useCappedWait";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useIssuePage } from "../tracker/issue/api";
import { useTrackerSettings } from "../tracker/settings/api";
import { useReadAgain, useYouTrackIssue } from "../tracker/youtrack/api";

/**
 * KIN-690: the one read of the task's own tracker card, for its links: the local card's or the YouTrack issue's, the
 * same as their pages (one cache), with no poll of its own. Nothing is read for a task without a card, and nothing per
 * linked task. A YouTrack issue is read only while its project still takes its tasks from YouTrack: after a switch the
 * server refuses it.
 */
export function useTaskLinks(task: Task) {
  const provider = task.issue?.provider;
  const key = task.issue?.key ?? "";
  const settings = useTrackerSettings(task.projectId, provider === "youtrack");
  const local = useIssuePage(key, { enabled: provider === "local", every: false });
  const asked = provider === "youtrack" && settings.data?.provider === "youtrack";
  const youtrack = useYouTrackIssue(task.projectId, key, { enabled: asked, every: false });
  const anew = useReadAgain(task.projectId, key);
  const page = youtrack.data;
  // The server answers before YouTrack has: the first reading is waited for with the page, but not for long, so that
  // the links do not come in above what a person is about to click.
  const cold = !!page?.loading && !page.detail;
  const waiting = useCappedWait(useFirstLoad(settings, local, youtrack, { isLoading: cold, failureCount: 0 }));

  const query = provider !== "youtrack" ? local : settings.data ? youtrack : settings;
  // Whether the read has failed; undefined while it is asked (again): what was said last stands, so the block does not
  // blink. A refusal (gone, not the viewer's to see, a closed board) leaves nothing to say and nothing to retry.
  let now: boolean | undefined;
  if (provider === "youtrack" && settings.data && !asked) now = false;
  else if (query.isError) now = !(isApiError(query.error) && query.error.status < 500);
  else if (local.data || page?.detail) now = false;
  // An unreachable or limited YouTrack is told in the answer, not by its status.
  else if (page && !page.loading) now = !!page.problem && page.problem !== "issue_missing";
  const [failedFor, setFailedFor] = useState<string>();
  if (now === true && failedFor !== task.id) setFailedFor(task.id);
  if (now === false && failedFor === task.id) setFailedFor(undefined);

  return {
    local: local.data,
    youtrack: page,
    failed: failedFor === task.id,
    retry: () => (page?.problem || (page && cold) ? anew.mutate() : void query.refetch()),
    retrying: query.isFetching || anew.isPending || cold,
    waiting,
  };
}
