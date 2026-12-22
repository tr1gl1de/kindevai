import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { OrchestratorAction, OrchestratorTaskRef } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { errorMessage } from "../../ui/errors";
import { Icon } from "../../ui/Icon";
import { doneIcon } from "../../ui/icons";
import { TaskStateBadge } from "../tasks/badges";
import { useDecideAction } from "./api";
import { TaskLink } from "./TaskLink";
import { clip, EXCERPT, own } from "./text";

/** What the card shows of an action's payload. The payload is the model's text: only strings are taken, and shown as text. */
export interface ActionFields {
  title?: string;
  text?: string;
  /** The step names of a new plan. */
  steps?: string[];
}
const str = (v: unknown) => (typeof v === "string" && v.trim() ? v : undefined);
/** The server's own limits of one action (MaxSteps, MaxTitleLen). */
const MAX_STEPS = 50;
const MAX_TITLE = 200;
/** How many tasks of one action stand open: the rest are folded (a reorder names up to a hundred). */
const SHOWN_TASKS = 5;

/** Reads a payload without trusting it: anything that is not a JSON object of the expected shape gives nothing. */
export function actionFields(payload: string): ActionFields {
  try {
    const o: unknown = JSON.parse(payload);
    if (!o || typeof o !== "object" || Array.isArray(o)) return {};
    const r = o as Record<string, unknown>;
    const steps = Array.isArray(r.steps)
      ? r.steps.slice(0, MAX_STEPS).flatMap((s: unknown) => {
          const step = (s && typeof s === "object" ? s : {}) as Record<string, unknown>;
          const name = str(step.title) ?? str(step.key);
          return name ? [clip(name, MAX_TITLE)] : [];
        })
      : undefined;
    return { title: str(r.title), text: str(r.text), steps: steps?.length ? steps : undefined };
  } catch {
    return {};
  }
}

const TONE: Record<OrchestratorAction["status"], Tone> = { accepted: "info", applied: "success", rejected: "warning", failed: "danger", pending_confirmation: "warning", dismissed: "neutral" };
const TYPE_KEY = {
  create_task: "projectChat.actions.type_create_task",
  cancel_task: "projectChat.actions.type_cancel_task",
  interrupt_task: "projectChat.actions.type_interrupt_task",
  revise_plan: "projectChat.actions.type_revise_plan",
  note_task: "projectChat.actions.type_note_task",
  reorder: "projectChat.actions.type_reorder",
  pause_task: "projectChat.actions.type_pause_task",
  resume_task: "projectChat.actions.type_resume_task",
  answer: "projectChat.actions.type_answer",
} as const;
type Type = keyof typeof TYPE_KEY;
const REASON_KEY = {
  malformed: "projectChat.actions.reason_malformed",
  forbidden: "projectChat.actions.reason_forbidden",
  task_not_in_project: "projectChat.actions.reason_task_not_in_project",
  execute_failed: "projectChat.actions.reason_execute_failed",
  not_interruptible: "projectChat.actions.reason_not_interruptible",
  rate_limited: "projectChat.actions.reason_rate_limited",
  interrupted: "projectChat.actions.reason_interrupted",
} as const;
const STATUS_KEY = {
  accepted: "projectChat.actions.status_accepted",
  applied: "projectChat.actions.status_applied",
  rejected: "projectChat.actions.status_rejected",
  failed: "projectChat.actions.status_failed",
  pending_confirmation: "projectChat.actions.status_pending_confirmation",
  dismissed: "projectChat.actions.status_dismissed",
} as const;
/** What an applied action did, in a line. */
const DONE_KEY = {
  create_task: "projectChat.actions.done_create_task",
  cancel_task: "projectChat.actions.done_cancel_task",
  interrupt_task: "projectChat.actions.done_interrupt_task",
  revise_plan: "projectChat.actions.done_revise_plan",
  note_task: "projectChat.actions.done_note_task",
  reorder: "projectChat.actions.done_reorder",
  pause_task: "projectChat.actions.done_pause_task",
  resume_task: "projectChat.actions.done_resume_task",
  answer: "projectChat.actions.done_answer",
} as const;
/** The confirming button says what the tap does. */
const CONFIRM_KEY = {
  create_task: "projectChat.actions.confirm_create_task",
  cancel_task: "projectChat.actions.confirm_cancel_task",
  interrupt_task: "projectChat.actions.confirm_interrupt_task",
  revise_plan: "projectChat.actions.confirm_revise_plan",
  note_task: "projectChat.actions.confirm_note_task",
  reorder: "projectChat.actions.confirm_reorder",
  pause_task: "projectChat.actions.confirm_pause_task",
  resume_task: "projectChat.actions.confirm_resume_task",
  answer: "projectChat.actions.confirm_answer",
} as const;

/** The server's tasks of an action: title, live state, and the only links of the card. */
function Tasks({ tasks, numbered }: { tasks: OrchestratorTaskRef[]; numbered?: boolean }) {
  const { t } = useTranslation();
  const List = numbered ? "ol" : "ul";
  const row = (x: OrchestratorTaskRef) => (
    <li key={x.id} className="row action-task">
      <span className="action-task-title">{clip(x.title, MAX_TITLE)}</span>
      <TaskStateBadge state={x.state} />
      <TaskLink id={x.id} title={x.title} />
    </li>
  );
  const rest = tasks.slice(SHOWN_TASKS);
  return (
    <>
      <List className="plain-list stack action-tasks">{tasks.slice(0, SHOWN_TASKS).map(row)}</List>
      {rest.length > 0 && (
        <Disclosure title={t("projectChat.actions.moreTasks", { count: rest.length })}>
          <List className="plain-list stack action-tasks" start={numbered ? SHOWN_TASKS + 1 : undefined}>{rest.map(row)}</List>
        </Disclosure>
      )}
    </>
  );
}

/** What the model asked to send, whole: the person who confirms must be able to read all of it. */
function Proposal({ fields }: { fields: ActionFields }) {
  const { t } = useTranslation();
  const { title, text, steps } = fields;
  return (
    <>
      {title && <p className="project-chat-text action-card-title">{clip(title, MAX_TITLE)}</p>}
      {text && <p className="project-chat-text muted small">{clip(text)}</p>}
      {text && text.length > EXCERPT && (
        <Disclosure title={t("projectChat.actions.fullText")} variant="technical">
          {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a pane that scrolls must take the keyboard (WCAG 2.1.1) */}
          <p className="project-chat-text small action-full" tabIndex={0}>{text}</p>
        </Disclosure>
      )}
      {steps && (
        <ol className="action-steps small" aria-label={t("projectChat.actions.steps")}>
          {steps.map((s, i) => <li key={i} className="project-chat-text">{s}</li>)}
        </ol>
      )}
    </>
  );
}

/**
 * One action the orchestrator asked for. A created task is its own tile (title, state, link); other things done are a
 * line; what waits, was refused or failed is a card that says who proposes, what, and why. Tasks and links come from the
 * server's `tasks` only; the payload is text.
 */
export function ActionCard({ action: a, projectId, primary = false }: { action: OrchestratorAction; projectId?: string; primary?: boolean }) {
  const { t } = useTranslation();
  const f = actionFields(a.payload);
  const type: Type | undefined = own(TYPE_KEY, a.type);
  const tasks = a.tasks ?? [];
  const pending = a.status === "pending_confirmation";
  const done = a.status === "applied" || a.status === "accepted";
  // Every action but create_task is about a task that must be there; a rejection already says why.
  const gone = !!type && tasks.length === 0 && (type === "create_task" ? a.status === "applied" : done || pending);
  const goneLine = gone && <p className="project-chat-text muted small">{t("projectChat.actions.taskGone")}</p>;
  const result = a.result && <p className="project-chat-text muted small" role="note">{t("projectChat.actions.result", { result: a.result })}</p>;

  if (type === "create_task" && done && tasks.length > 0) {
    const task = tasks[0]!;
    return (
      <li className="stack action-tile">
        <div className="action-tile-head">
          <span className="action-task-title">{clip(task.title, MAX_TITLE)}</span>
          <TaskStateBadge state={task.state} />
        </div>
        <div className="action-tile-foot">
          <span className="muted small">{t("projectChat.actions.done_create_task")}</span>
          <TaskLink id={task.id} title={task.title} />
        </div>
        {result}
      </li>
    );
  }
  if (type && a.status === "applied") {
    return (
      <li className="stack action-line">
        <p className="line">
          <Icon of={doneIcon} size={16} />
          <span>{t(DONE_KEY[type])}</span>
        </p>
        <Tasks tasks={tasks} numbered={type === "reorder"} />
        {(type === "note_task" || type === "answer") && f.text && <p className="project-chat-text muted small">{clip(f.text)}</p>}
        {goneLine}
        {result}
      </li>
    );
  }

  const label = type ? t(TYPE_KEY[type]) : t("projectChat.actions.type_unknown");
  const code = own(REASON_KEY, a.reason);
  const status = own(STATUS_KEY, a.status);
  return (
    <li className={`stack action-card status-${a.status}`}>
      <div className="action-card-head">
        <span className="action-card-type">{pending && type ? t("projectChat.actions.proposes", { action: label.toLowerCase() }) : label}</span>
        <Badge tone={TONE[a.status] ?? "neutral"}>{status ? t(STATUS_KEY[status]) : t("projectChat.actions.type_unknown")}</Badge>
      </div>
      {tasks.length > 0 && <Tasks tasks={tasks} numbered={type === "reorder"} />}
      {goneLine}
      <Proposal fields={f} />
      {(a.status === "rejected" || a.status === "failed") && (
        <p className="project-chat-text small" role="note">{t("projectChat.actions.why", { reason: code ? t(REASON_KEY[code]) : t("projectChat.actions.reason_unknown") })}</p>
      )}
      {result}
      {pending && projectId && (
        <Decide action={a} projectId={projectId} primary={primary} type={type} gone={gone} />
      )}
    </li>
  );
}

/** Confirm or drop a held action: it runs under the rights of the person who taps, and only on their tap. */
function Decide({ action: a, projectId, primary, type, gone }: { action: OrchestratorAction; projectId: string; primary: boolean; type: Type | undefined; gone: boolean }) {
  const { t } = useTranslation();
  const decide = useDecideAction(projectId);
  return (
    <>
      {!gone && <p className="project-chat-text small">{t(type === "create_task" ? "projectChat.actions.needsConfirmCreate" : "projectChat.actions.needsConfirm")}</p>}
      <div className="actions">
        {!gone && (
          <Button size="sm" variant={primary ? "primary" : "secondary"} disabled={decide.isPending} onClick={() => decide.mutate({ id: a.id, decision: "confirm" })}>
            {type ? t(CONFIRM_KEY[type]) : t("projectChat.actions.confirm")}
          </Button>
        )}
        <Button size="sm" variant="secondary" disabled={decide.isPending} onClick={() => decide.mutate({ id: a.id, decision: "dismiss" })}>
          {t("projectChat.actions.dismiss")}
        </Button>
      </div>
      {decide.isError && <p className="project-chat-text small" role="alert">{isApiError(decide.error, "network") ? errorMessage(t, decide.error) : t("projectChat.actions.decideFailed")}</p>}
    </>
  );
}

/** The cards of the actions that came from one chat line. `primaryId`: the one held action whose button is the main one. */
export function ActionCards({ actions, projectId, primaryId }: { actions: OrchestratorAction[]; projectId?: string; primaryId?: string }) {
  const { t } = useTranslation();
  if (actions.length === 0) return null;
  return (
    <ul className="plain-list action-cards" aria-label={t("projectChat.actions.list")}>
      {actions.map((a) => <ActionCard key={a.id} action={a} projectId={projectId} primary={a.id === primaryId} />)}
    </ul>
  );
}

/** The newest actions grouped by the chat line they came from, oldest first inside a line. */
export function byMessage(actions: OrchestratorAction[] | undefined): Map<string, OrchestratorAction[]> {
  const out = new Map<string, OrchestratorAction[]>();
  for (const a of [...(actions ?? [])].sort((x, y) => x.cursor - y.cursor)) {
    if (!a.messageId) continue;
    out.set(a.messageId, [...(out.get(a.messageId) ?? []), a]);
  }
  return out;
}
