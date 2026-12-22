import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { OrchestratorAction } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { useDecideAction } from "./api";

/** What the card shows of an action's payload. The payload is the model's text: only strings are taken, and shown as text. */
export interface ActionFields {
  taskId?: string;
  taskIds?: string[];
  title?: string;
  text?: string;
}
const EXCERPT = 160;
const str = (v: unknown) => (typeof v === "string" && v.trim() ? v : undefined);
const clip = (s: string | undefined) => (s && s.length > EXCERPT ? `${s.slice(0, EXCERPT).trimEnd()}…` : s);

/** Reads a payload without trusting it: anything that is not a JSON object of the expected strings gives nothing. */
export function actionFields(payload: string): ActionFields {
  try {
    const o: unknown = JSON.parse(payload);
    if (!o || typeof o !== "object" || Array.isArray(o)) return {};
    const r = o as Record<string, unknown>;
    return {
      taskId: str(r.taskId),
      taskIds: Array.isArray(r.taskIds) ? r.taskIds.filter((x): x is string => typeof x === "string").slice(0, 20) : undefined,
      title: clip(str(r.title)),
      text: clip(str(r.text)),
    };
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
const own = <K extends string>(map: Record<K, string>, key: string | undefined): K | undefined => (key !== undefined && Object.hasOwn(map, key) ? (key as K) : undefined);

/** The model's text is only linked when it looks like a task id (`KIN-12`). */
export const TASK_ID = /^[A-Z][A-Z0-9]*-\d+$/;
const taskLink = (id: string) => `/tasks/${encodeURIComponent(id)}`;

/** One action the orchestrator asked for: what, on which task, and what became of it (a refusal says why). Text only. */
export function ActionCard({ action: a, projectId }: { action: OrchestratorAction; projectId?: string }) {
  const { t } = useTranslation();
  const decide = useDecideAction(projectId ?? "");
  const f = actionFields(a.payload);
  const ids = f.taskId ? [f.taskId] : (f.taskIds ?? []);
  const type = own(TYPE_KEY, a.type);
  const label = type ? t(TYPE_KEY[type]) : t("projectChat.actions.type_unknown");
  const code = own(REASON_KEY, a.reason);
  const reason = code ? t(REASON_KEY[code]) : t("projectChat.actions.reason_unknown");
  const status = own(STATUS_KEY, a.status);
  const linked = a.reason !== "task_not_in_project"; // that task is not this project's: no link to it
  const state = status ? t(STATUS_KEY[status]) : a.status;
  return (
    <li className={`action-card status-${a.status}`}>
      <div className="action-card-head">
        <span className="action-card-type">{label}</span>
        <Badge tone={TONE[a.status] ?? "neutral"}>{state}</Badge>
      </div>
      {f.title && <p className="project-chat-text">{f.title}</p>}
      {f.text && <p className="project-chat-text muted small">{f.text}</p>}
      {ids.length > 0 && (
        <p className="project-chat-text small">
          {ids.map((id, i) => (
            <span key={`${id}-${i}`}>
              {i > 0 && ", "}
              {linked && TASK_ID.test(id) ? <Link className="action-card-task" to={taskLink(id)} aria-label={t("projectChat.actions.openTask", { id })}>{id}</Link> : id}
            </span>
          ))}
        </p>
      )}
      {(a.status === "rejected" || a.status === "failed") && (
        <p className="project-chat-text small" role="note">{t("projectChat.actions.why", { reason })}</p>
      )}
      {a.result && <p className="project-chat-text small" role="note">{t("projectChat.actions.result", { result: a.result })}</p>}
      {a.status === "pending_confirmation" && projectId && (
        <>
          <p className="project-chat-text muted small">{t("projectChat.actions.needsConfirm")}</p>
          <div className="action-card-buttons">
            <Button size="sm" variant="primary" disabled={decide.isPending} onClick={() => decide.mutate({ id: a.id, decision: "confirm" })}>
              {t("projectChat.actions.confirm")}
            </Button>
            <Button size="sm" variant="secondary" disabled={decide.isPending} onClick={() => decide.mutate({ id: a.id, decision: "dismiss" })}>
              {t("projectChat.actions.dismiss")}
            </Button>
          </div>
          {decide.isError && <p className="project-chat-text small" role="alert">{isApiError(decide.error, "network") ? errorMessage(t, decide.error) : t("projectChat.actions.decideFailed")}</p>}
        </>
      )}
    </li>
  );
}

/** The cards of the actions that came from one chat line. */
export function ActionCards({ actions, projectId }: { actions: OrchestratorAction[]; projectId?: string }) {
  const { t } = useTranslation();
  if (actions.length === 0) return null;
  return (
    <ul className="plain-list action-cards" aria-label={t("projectChat.actions.list")}>
      {actions.map((a) => <ActionCard key={a.id} action={a} projectId={projectId} />)}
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
