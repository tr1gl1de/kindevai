import type { Task } from "../../api/types";
import { useIssuePage } from "../tracker/issue/api";
import { useTrackerSettings } from "../tracker/settings/api";
import { useYouTrackIssue } from "../tracker/youtrack/api";

/** The task page is about the task: the card is asked less often than on its own page. */
const CARD_POLL_MS = 15_000;

/**
 * KIN-690: the one read of the task's own tracker card, for its links: the local card's or the YouTrack issue's, the
 * same as their pages (one cache). Nothing is read for a task without a card, and nothing per linked task. A YouTrack
 * issue is read only while its project still takes its tasks from YouTrack: after a switch the server refuses it.
 */
export function useTaskLinks(task: Task) {
  const provider = task.issue?.provider;
  const key = task.issue?.key ?? "";
  const settings = useTrackerSettings(task.projectId, provider === "youtrack");
  const local = useIssuePage(key, { enabled: provider === "local", every: CARD_POLL_MS });
  const youtrack = useYouTrackIssue(task.projectId, key, {
    enabled: provider === "youtrack" && settings.data?.provider === "youtrack",
    retryRefused: false,
  });
  const query = provider !== "youtrack" ? local : settings.data ? youtrack : settings;
  return { local: local.data, youtrack: youtrack.data, query, reads: [settings, local, youtrack] as const };
}
