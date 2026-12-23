import { useTranslation } from "react-i18next";
import type { AttemptState, StepState, TaskState, TaskTime, WorkStatus } from "../../api/types";
import { Badge, LevelBadge, type Tone } from "../../ui/Badge";
import { formatDuration } from "../../ui/format";
import type { IconNode } from "../../ui/Icon";
import { ciCancelledIcon, errorIcon, inboxIcon, issueBacklogIcon, issueInProgressIcon, successIcon } from "../../ui/icons";
import { useMe } from "../identity/api";
import { inGroup, ownerState, stateWord, type Held, type OwnerState } from "./ownerState";

// Brand System components.md: a wait for a person → warning, work → info, done → success, failed → danger. One sign per state.
const TASK_LOOK: Record<OwnerState, { tone: Tone; icon: IconNode }> = {
  preparing: { tone: "neutral", icon: issueBacklogIcon },
  waiting: { tone: "warning", icon: inboxIcon },
  working: { tone: "info", icon: issueInProgressIcon },
  done: { tone: "success", icon: successIcon },
  failed: { tone: "danger", icon: errorIcon },
  closed: { tone: "neutral", icon: ciCancelledIcon },
};
const STEP_TONE: Record<StepState, Tone> = {
  PENDING: "neutral",
  READY: "neutral",
  CLAIMED: "info",
  RUNNING: "info",
  SUCCEEDED: "success",
  WAITING: "warning",
  FAILED: "danger",
  CANCELLED: "neutral",
};
const ATTEMPT_TONE: Record<AttemptState, Tone> = {
  RUNNING: "info",
  SUCCEEDED: "success",
  FAILED: "danger",
  CANCELLED: "neutral",
  UNKNOWN: "warning",
};

/**
 * A task's state in the owner's words (KIN-590, ownerState.ts). Always text, never colour alone. A place that knows why the
 * task waits passes it: without the holds, a merge that waits for a person reads as work.
 */
export function TaskStateBadge({ state, reason, holds, group }: { state: TaskState; group?: OwnerState } & Held) {
  const { t } = useTranslation();
  const owner = useMe(false).data?.role === "owner"; // the signed-in user App already loaded
  const shown = inGroup(ownerState(state, { reason, holds }), group);
  return <Badge {...TASK_LOOK[shown.state]}>{stateWord(t, shown, owner)}</Badge>;
}

export function StepStateBadge({ state }: { state: StepState }) {
  const { t } = useTranslation();
  return <Badge tone={STEP_TONE[state]}>{t(`tasks.step_${state}`)}</Badge>;
}

export function AttemptStateBadge({ state }: { state: AttemptState }) {
  const { t } = useTranslation();
  return <Badge tone={ATTEMPT_TONE[state]}>{t(`tasks.attempt_${state}`)}</Badge>;
}

/** Agent time with its status: running time says so, and an incomplete record is never shown as a plain total. */
export function AgentTimeValue({ ms, status }: { ms: number; status: WorkStatus }) {
  const { t, i18n } = useTranslation();
  if (status === "none") return <span className="muted">{t("tasks.work_none")}</span>;
  return (
    <span className="agent-time">
      {formatDuration(ms, i18n.language)}
      {status === "running" && <span className="muted"> ({t("tasks.running")})</span>}
      {status === "incomplete" && <LevelBadge level="warning">{t("tasks.incomplete")}</LevelBadge>}
    </span>
  );
}

export function CalendarValue({ time }: { time: TaskTime }) {
  const { t, i18n } = useTranslation();
  if (!time.started) return <span className="muted">{t("tasks.notStarted")}</span>;
  return (
    <span>
      {formatDuration(time.calendarMs, i18n.language)}
      {time.running && <span className="muted"> ({t("tasks.running")})</span>}
    </span>
  );
}
