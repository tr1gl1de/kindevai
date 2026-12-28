import { useCallback, useLayoutEffect, useRef, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { OrchestratorAction, OrchestratorProposal, OrchestratorStep, OrchestratorTaskRef } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { ExternalLink } from "../../ui/ExternalLink";
import { FieldGroup } from "../../ui/FieldGroup";
import { errorMessage } from "../../ui/errors";
import { Icon } from "../../ui/Icon";
import { doneIcon, warningIcon } from "../../ui/icons";
import { useMe } from "../identity/api";
import { TaskStateBadge } from "../tasks/badges";
import { isTaskState, ownerState, stateWord } from "../tasks/ownerState";
import { useHolds } from "../tasks/useHolds";
import { useDecideAction, type Decision } from "./api";
import { ProjectName } from "./ProjectName";
import { isKnownResult, ResultNote } from "./ResultNote";
import { TaskLink } from "./TaskLink";
import { clip, EXCERPT, flags, own, safeUrl } from "./text";

/** How many tasks of one action stand open: the rest are folded (a reorder names up to a hundred). */
const SHOWN_TASKS = 5;

/** Only what needs the person or went wrong has a tone; a state that is merely so is plain words (calm-ui). */
const TONE: Partial<Record<OrchestratorAction["status"], Tone>> = { rejected: "warning", failed: "danger", pending_confirmation: "warning" };
const TYPE_KEY = {
  create_task: "projectChat.actions.type_create_task",
  cancel_task: "projectChat.actions.type_cancel_task",
  interrupt_task: "projectChat.actions.type_interrupt_task",
  revise_plan: "projectChat.actions.type_revise_plan",
  note_task: "projectChat.actions.type_note_task",
  reorder: "projectChat.actions.type_reorder",
  pause_task: "projectChat.actions.type_pause_task",
  resume_task: "projectChat.actions.type_resume_task",
  create_report: "projectChat.actions.type_create_report",
  answer: "projectChat.actions.type_answer",
  // KIN-656: the tracker actions of KIN-650.
  start_task: "projectChat.actions.type_start_task",
  create_issue: "projectChat.actions.type_create_issue",
  comment_issue: "projectChat.actions.type_comment_issue",
  set_stage: "projectChat.actions.type_set_stage",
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
  wrong_state: "projectChat.actions.reason_wrong_state",
  other_project: "projectChat.actions.reason_other_project",
  not_covered: "projectChat.actions.reason_not_covered",
  report_limit: "projectChat.actions.reason_report_limit",
  no_repository: "projectChat.actions.reason_no_repository",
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
  create_report: "projectChat.actions.done_create_report",
  answer: "projectChat.actions.done_answer",
  start_task: "projectChat.actions.done_start_task",
  create_issue: "projectChat.actions.done_create_issue",
  comment_issue: "projectChat.actions.done_comment_issue",
  set_stage: "projectChat.actions.done_set_stage",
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
  create_report: "projectChat.actions.confirm_create_report",
  answer: "projectChat.actions.confirm_answer",
  start_task: "projectChat.actions.confirm_start_task",
  create_issue: "projectChat.actions.confirm_create_issue",
  comment_issue: "projectChat.actions.confirm_comment_issue",
  set_stage: "projectChat.actions.confirm_set_stage",
} as const;

const DESTRUCTIVE_KEY = {
  cancel_task: "projectChat.actions.destroy_cancel_task",
  interrupt_task: "projectChat.actions.destroy_interrupt_task",
  revise_plan: "projectChat.actions.destroy_revise_plan",
} as const;

/** The actions on a tracker task: they need no task of the panel. A write may wait in the outbox (`accepted`). */
const TRACKER = new Set<string>(["start_task", "create_issue", "comment_issue", "set_stage"]);

/** A new task, in the panel or in the tracker: what is shown of it is what it will be. */
const creates = (type: string) => type === "create_task" || type === "create_issue";

/** Whether everything a tracker action would do can be shown: nothing else is confirmed. */
function shown(type: string, a: OrchestratorAction): boolean {
  const q = a.proposal;
  if (creates(type)) return !!q?.title;
  if (type === "comment_issue") return !!a.issue && !!q?.text;
  if (type === "set_stage") return !!a.issue && !!q?.stage;
  return !!a.issue || a.tasks.length > 0;
}

/** The tracker task by its key, a link when the server gave an http(s) address. All of it is other people's text. */
function Issue({ issue }: { issue: NonNullable<OrchestratorAction["issue"]> }) {
  const { t } = useTranslation();
  // The key of an issue still on its way to the tracker.
  if (issue.key === "…") return <p className="chat-plain-text muted small action-issue">{t("projectChat.actions.creating")}</p>;
  const href = safeUrl(issue.url);
  const words = (
    <span>
      <span className="action-issue-key">{issue.key}</span>
      {issue.title && ` ${clip(issue.title, 200)}`}
    </span>
  );
  return <p className="chat-plain-text action-issue">{href ? <ExternalLink className="tap-link chat-task-link" href={href}>{words}</ExternalLink> : words}</p>;
}

function Stage({ name }: { name?: string }) {
  const { t } = useTranslation();
  return name ? <p className="chat-plain-text small">{t("projectChat.actions.newStage", { stage: clip(name) })}</p> : null;
}

function State({ tone, children }: { tone?: Tone; children: ReactNode }) {
  return tone ? <Badge tone={tone}>{children}</Badge> : <span className="muted small">{children}</span>;
}

/** Steps that cannot be undone by a second tap: no main button, and words that cannot be mixed up (KIN-582). */
export function destructive(a: OrchestratorAction): boolean {
  return a.type === "cancel_task" || a.type === "interrupt_task" || (a.type === "revise_plan" && !!a.proposal?.removed?.length);
}

/** The server's tasks of an action: title as the link, live state. */
function Tasks({ tasks, numbered }: { tasks: OrchestratorTaskRef[]; numbered?: boolean }) {
  const { t } = useTranslation();
  const { byTask: holds } = useHolds();
  const List = numbered ? "ol" : "ul";
  const row = (x: OrchestratorTaskRef) => (
    <li key={x.id} className="row action-task">
      <span className="action-task-title"><TaskLink id={x.id} title={x.title} /></span>
      <TaskStateBadge state={x.state} holds={holds.get(x.id)} />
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

/** A long text of a proposal: its start, and the whole of it in a box of its own, so no line of it poses as the card's. */
function Words({ text }: { text: string }) {
  const { t } = useTranslation();
  return (
    <>
      <p className="chat-plain-text small action-quote">{clip(text)}</p>
      {text.length > EXCERPT && (
        <Disclosure title={t("projectChat.actions.fullText")} variant="technical">
          {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a pane that scrolls must take the keyboard (WCAG 2.1.1) */}
          <p className="chat-plain-text small action-full" tabIndex={0}>{text}</p>
        </Disclosure>
      )}
    </>
  );
}

const FIELD_KEY = {
  key: "projectChat.plan.key",
  title: "projectChat.plan.title",
  repository: "projectChat.plan.repository",
  role: "projectChat.plan.role",
  scope: "projectChat.plan.scope",
  dependsOn: "projectChat.plan.dependsOn",
  reads: "projectChat.plan.reads",
  capabilities: "projectChat.plan.capabilities",
} as const;
const CHANGE_KEY = { added: "projectChat.plan.added", changed: "projectChat.plan.changed" } as const;
const stepName = (s: OrchestratorStep) => s.title || s.key || "—";

/** A new plan against the current one: what goes is always in view; every step with all of its fields is folded. */
function Plan({ proposal: { steps = [], removed = [], planRevision } }: { proposal: OrchestratorProposal }) {
  const { t } = useTranslation();
  const count = (c: OrchestratorStep["change"]) => steps.filter((s) => s.change === c).length;
  // Where the step works and what it waits for is said even when empty; the rest only when set. A list is a list: a comma
  // inside a path is not a second path.
  const fields = (s: OrchestratorStep) =>
    (["key", "repository", "scope", "dependsOn", "reads", "role", "capabilities"] as const).flatMap((f) => {
      const v = s[f];
      if (!v?.length && f !== "repository" && f !== "scope" && f !== "dependsOn") return [];
      const name = t(FIELD_KEY[f]);
      return [
        <li key={f} className="chat-plain-text">
          {Array.isArray(v) && v.length > 0 ? (
            <>
              {name}:
              <ul className="action-steps" aria-label={name}>{v.map((x, i) => <li key={i} className="chat-plain-text">{x}</li>)}</ul>
            </>
          ) : `${name}: ${typeof v === "string" && v ? v : t("projectChat.plan.none")}`}
        </li>,
      ];
    });
  return (
    <>
      {removed.length > 0 && (
        <div className="stack action-removed">
          <p className="line small">
            <Icon of={warningIcon} size={16} />
            <span>{t("projectChat.plan.removed", { count: removed.length })}</span>
          </p>
          <ul className="action-steps small">
            {removed.map((s, i) => <li key={i} className="chat-plain-text">{stepName(s)}</li>)}
          </ul>
        </div>
      )}
      <Disclosure title={[t("projectChat.plan.steps", { count: steps.length }),
        planRevision ? `(${t("projectChat.plan.summary", { added: count("added"), changed: count("changed") })})` : ""].join(" ").trim()}>
        <ol className="action-steps small">
          {steps.map((s, i) => (
            <li key={i}>
              <p className="chat-plain-text action-card-title">{stepName(s)}</p>
              {s.change && (
                <p className="chat-plain-text">
                  {t(CHANGE_KEY[s.change])}
                  {s.changed?.length ? `: ${s.changed.map((f) => (own(FIELD_KEY, f) ? t(FIELD_KEY[f]).toLowerCase() : "")).filter(Boolean).join(", ")}` : ""}
                </p>
              )}
              <ul className="plain-list muted">{fields(s)}</ul>
            </li>
          ))}
        </ol>
      </Disclosure>
    </>
  );
}

/** Why an action was refused or failed, in the reader's words. */
function useWhy(projectId?: string | null) {
  const { t } = useTranslation();
  const { byTask: holds } = useHolds();
  const owner = useMe(false).data?.role === "owner";
  return (x: OrchestratorAction) => {
    const code = own(REASON_KEY, x.reason);
    // The chat over all projects refuses what is meant for none of them without saying which project that was.
    if (x.reason === "other_project" && projectId === null && !x.projectId) return t("projectChat.actions.why", { reason: t("projectChat.actions.reason_outside") });
    // A refusal over the task's state: the result is that state (KIN-582).
    const state = x.result === "PAUSED" ? t("projectChat.actions.state_paused") : isTaskState(x.result) ? stateWord(t, ownerState(x.result, { holds: holds.get(x.tasks?.[0]?.id ?? "") }), owner) : (x.result ?? "");
    return t("projectChat.actions.why", { reason: code ? t(REASON_KEY[code], { state }) : t("projectChat.actions.reason_unknown") });
  };
}

/**
 * One action the orchestrator asked for. A created task is its own tile; other things done are a line; what waits, was
 * refused or failed is a card that says who proposes, what, and why. Tasks and links come from the server's `tasks`, the
 * model's words from the server's `proposal` only (KIN-582).
 */
export function ActionCard({ action: a, projectId, project, primary = false, stale = false, onSaid }: {
  action: OrchestratorAction;
  /** The chat's scope: a project, or `null` for all of the person's projects. Without it nothing can be decided. */
  projectId?: string | null;
  /** The project the action acts in, named by the chat over all projects. */
  project?: string;
  primary?: boolean;
  /** The actions on screen may be old: nothing is confirmed on them. */
  stale?: boolean;
  /** What a tap came to, said once by the chat. */
  onSaid?: (words: string) => void;
}) {
  const { t } = useTranslation();
  const decide = useDecideAction(projectId ?? null);
  const { byTask: holds } = useHolds();
  const why = useWhy(projectId);
  const card = useRef<HTMLLIElement>(null);
  const q = a.proposal;
  const type: Type | undefined = own(TYPE_KEY, a.type);
  const tasks = a.tasks ?? [];
  const pending = a.status === "pending_confirmation";
  const done = a.status === "applied" || a.status === "accepted";
  const tracker = !!type && TRACKER.has(type);
  // Every action but create_task and the tracker's is about a task that must be there; a rejection already says why.
  const report = type === "create_report";
  const gone = !!type && !tracker && !report && tasks.length === 0 && (type === "create_task" ? a.status === "applied" : done || pending);
  const goneLine = gone && <p className="chat-plain-text muted small">{t("projectChat.actions.taskGone")}</p>;
  const wrongState = a.reason === "wrong_state";
  const result = a.result && !wrongState && <ResultNote result={a.result} />;
  // Why it cannot be confirmed: nothing to show, or a plan with nothing to compare it with.
  const unreadable = !gone && (tracker ? (shown(type, a) ? undefined : "projectChat.actions.unreadable")
    : !q || (report && !q.title && !q.text) ? "projectChat.actions.unreadable" : type === "revise_plan" && !q.planRevision ? "projectChat.actions.noPlan" : undefined);
  const issue = a.issue && <Issue issue={a.issue} />;
  const where = project && a.projectId && <ProjectName id={a.projectId} name={project} />;
  // A new issue that is to be worked on at once: the start is a card of its own only after the issue exists.
  const starts = type === "create_issue" && flags(a).start;
  const changed = isApiError(decide.error) && decide.error.code === "changed";
  const taken = isApiError(decide.error) && decide.error.status === 409;

  const tap = (decision: Decision["decision"]) =>
    void decide.mutateAsync({ action: a, decision }).then(
      (d) => onSaid?.(d.status === "failed" || d.status === "rejected" ? why(d)
        : t(decision === "confirm" ? "projectChat.actions.saidConfirmed" : "projectChat.actions.saidDismissed")),
      (e: unknown) => {
        if (isApiError(e) && e.status === 409) onSaid?.(t(e.code === "changed" ? "projectChat.actions.changed" : "projectChat.actions.taken"));
      },
    ).finally(() => card.current?.focus()); // the buttons go: the focus stays on what they were about

  // A task made or started is its own tile; so is an issue made in the tracker.
  const made = (type === "create_task" && done && tasks.length > 0) || (type === "start_task" && a.status === "applied" && tasks.length > 0);
  const filed = type === "create_issue" && a.status === "applied" && !!a.issue;
  let body: ReactNode;
  if (made) {
    const task = tasks[0]!;
    body = (
      <>
        <div className="row action-task">
          <span className="action-task-title"><TaskLink id={task.id} title={task.title} /></span>
          <TaskStateBadge state={task.state} holds={holds.get(task.id)} />
        </div>
        <p className="chat-plain-text muted small">{t(DONE_KEY[type!])}</p>
        {issue}
        {where}
        {result}
      </>
    );
  } else if (filed) {
    body = (
      <>
        {issue}
        <p className="chat-plain-text muted small">{t("projectChat.actions.done_create_issue")}</p>
        {where}
        {result}
      </>
    );
  } else if (type && a.status === "applied") {
    body = (
      <>
        <p className="line">
          <Icon of={doneIcon} size={16} />
          <span>{t(DONE_KEY[type])}</span>
        </p>
        {issue}
        {report && q?.title && <p className="chat-plain-text action-card-title">{q.title}</p>}
        {tasks.length > 0 && <Tasks tasks={tasks} numbered={type === "reorder"} />}
        {(type === "note_task" || type === "answer" || type === "comment_issue") && q?.text && <Words text={q.text} />}
        {type === "revise_plan" && q?.steps && <Plan proposal={q} />}
        {type === "set_stage" && <Stage name={q?.stage} />}
        {where}
        {goneLine}
        {result}
      </>
    );
  } else {
    const label = type ? t(TYPE_KEY[type]) : t("projectChat.actions.type_unknown");
    const status = own(STATUS_KEY, a.status);
    body = (
      <>
        <div className="action-card-head">
          <span className="action-card-type">{pending && type ? t("projectChat.actions.proposes", { action: label.toLowerCase() }) : label}</span>
          <State tone={TONE[a.status]}>
            {tracker && a.status === "accepted" ? t("projectChat.actions.status_queued") : status ? t(STATUS_KEY[status]) : t("projectChat.actions.type_unknown")}
          </State>
        </div>
        {issue}
        {tasks.length > 0 && <Tasks tasks={tasks} numbered={type === "reorder"} />}
        {goneLine}
        {q?.title && <p className="chat-plain-text action-card-title">{q.title}</p>}
        {q?.text && <Words text={q.text} />}
        {q?.steps && <Plan proposal={q} />}
        {q?.stage && <Stage name={q.stage} />}
        {where}
        {starts && (pending || a.status === "accepted") && <p className="chat-plain-text small">{t("projectChat.actions.startsAfter")}</p>}
        {(a.status === "rejected" || a.status === "failed") && !(a.reason === "execute_failed" && isKnownResult(a.result)) && (
          <p className="chat-plain-text small" role="note">{why(a)}</p>
        )}
        {result}
        {changed && <p className="chat-plain-text small">{t("projectChat.actions.changed")}</p>}
        {pending && projectId !== undefined && (
          <>
            {!gone && <p className="chat-plain-text small">{t(!type ? "projectChat.actions.needsReload" : unreadable || (type === "create_task" ? "projectChat.actions.needsConfirmCreate"
              : report ? "projectChat.actions.needsConfirmReport"
              : tracker ? "projectChat.actions.needsConfirmTracker" : "projectChat.actions.needsConfirm"))}</p>}
            <div className="actions">
              {type && !gone && !unreadable && (
                <Button size="sm" variant={destructive(a) ? "danger" : primary ? "primary" : "secondary"} disabled={decide.isPending || stale} onClick={() => tap("confirm")}>
                  {t(starts ? "projectChat.actions.confirm_create_start" : destructive(a) && own(DESTRUCTIVE_KEY, type) ? DESTRUCTIVE_KEY[type as keyof typeof DESTRUCTIVE_KEY] : CONFIRM_KEY[type])}
                </Button>
              )}
              <Button size="sm" variant="secondary" disabled={decide.isPending} onClick={() => tap("dismiss")}>
                {t(destructive(a) ? "projectChat.actions.keep" : "projectChat.actions.dismiss")}
              </Button>
            </div>
          </>
        )}
        {decide.isError && !taken && <p className="chat-plain-text small" role="alert">{isApiError(decide.error, "network") ? errorMessage(t, decide.error) : t("projectChat.actions.decideFailed")}</p>}
      </>
    );
  }
  const tile = made || filed;
  const line = !tile && !!type && a.status === "applied";
  return (
    <li ref={card} data-action={a.id} data-decides={(!tile && !line && pending) || undefined} tabIndex={-1} className={tile ? "stack action-tile" : line ? "stack action-line" : `stack action-card status-${a.status}`}>
      {body}
    </li>
  );
}

/**
 * KIN-657: several held actions of one message that are candidates of one question: shown as one choice, not as cards
 * that would each look like something to do. What will be done stands once, then where; confirming one drops the others
 * (the server does), so none is primary.
 */
function Choice({ actions, projectId, projects, stale, onSaid, onGone }: {
  actions: OrchestratorAction[];
  projectId?: string | null;
  projects?: ReadonlyMap<string, string>;
  stale?: boolean;
  onSaid?: (words: string) => void;
  /** The choice leaves the page with the focus in it: the id of the action whose card takes its place. */
  onGone: (id: string) => void;
}) {
  const { t } = useTranslation();
  const decide = useDecideAction(projectId ?? null);
  const why = useWhy(projectId);
  const box = useRef<HTMLLIElement>(null);
  const first = actions[0]!;
  const picked = useRef(first.id);
  useLayoutEffect(() => {
    const el = box.current!;
    return () => {
      if (el.contains(document.activeElement)) onGone(picked.current);
    };
  }, [onGone]); // stable: the cleanup runs only when the choice leaves the page
  const held = actions.filter((a) => a.status === "pending_confirmation");
  const creating = creates(first.type);
  const { title, text, stage } = first.proposal ?? {};
  const taken = isApiError(decide.error) && decide.error.status === 409;
  const run = async (list: OrchestratorAction[], decision: Decision["decision"]) => {
    // The buttons are disabled while it runs, and the choice may be gone when it ends.
    box.current?.focus();
    picked.current = decision === "confirm" ? list[0]!.id : first.id;
    try {
      let done: OrchestratorAction | undefined;
      for (const action of list) done = await decide.mutateAsync({ action, decision });
      onSaid?.(done && (done.status === "failed" || done.status === "rejected") ? why(done)
        : t(decision === "confirm" ? "projectChat.actions.saidConfirmed" : "projectChat.actions.saidDismissed"));
    } catch (e) {
      if (isApiError(e) && e.status === 409) onSaid?.(t("projectChat.actions.taken"));
    }
  };
  return (
    <li ref={box} data-decides tabIndex={-1} className="action-card">
      <FieldGroup className="stack action-choice" legend={t(creating ? "projectChat.actions.pickProject" : "projectChat.actions.pickOne")}>
      {creating && title && <p className="chat-plain-text action-card-title">{title}</p>}
      {text && <Words text={text} />}
      {stage && <Stage name={stage} />}
      {flags(first).start && <p className="chat-plain-text small">{t("projectChat.actions.startsAfter")}</p>}
      <ul className="plain-list action-candidates">
        {held.map((a) => {
          const project = projects?.get(a.projectId ?? "");
          const type: Type | undefined = own(TYPE_KEY, a.type);
          const tasks = a.tasks ?? [];
          const what = [project, a.issue?.key !== "…" ? a.issue?.key : undefined, a.issue ? undefined : tasks[0]?.title ?? a.proposal?.title].filter(Boolean).join(" ");
          return (
            <li key={a.id} className="action-candidate">
              <div className="stack action-candidate-what">
                {project && a.projectId && <ProjectName id={a.projectId} name={project} />}
                {a.issue && <Issue issue={a.issue} />}
                {tasks.length > 0 && <Tasks tasks={tasks} />}
              </div>
              {type && shown(type, a) && (
                <Button size="sm" variant={destructive(a) ? "danger" : "secondary"} disabled={decide.isPending || stale}
                  aria-label={t("projectChat.actions.thisOneOf", { what })} onClick={() => void run([a], "confirm")}>
                  {t(destructive(a) && own(DESTRUCTIVE_KEY, type) ? DESTRUCTIVE_KEY[type as keyof typeof DESTRUCTIVE_KEY] : "projectChat.actions.thisOne")}
                </Button>
              )}
            </li>
          );
        })}
      </ul>
      <div className="actions">
        <Button size="sm" variant="ghost" disabled={decide.isPending} onClick={() => void run(held, "dismiss")}>{t("projectChat.actions.noneOfThem")}</Button>
      </div>
      {decide.isError && !taken && <p className="chat-plain-text small" role="alert">{t("projectChat.actions.decideFailed")}</p>}
      </FieldGroup>
    </li>
  );
}

/**
 * The actions of one line with the candidates of one choice put together: a decided choice leaves only what was chosen.
 * Candidates differ by their target only: what would be done (as the server compares it, `sameChoice`) is the same.
 */
function grouped(actions: OrchestratorAction[]): (OrchestratorAction | OrchestratorAction[])[] {
  const groups = new Map<string, OrchestratorAction[]>();
  const keyOf = (a: OrchestratorAction) => {
    const { choice, start } = flags(a);
    return choice ? JSON.stringify([a.type, a.proposal?.title, a.proposal?.text, a.proposal?.stage, start]) : undefined;
  };
  for (const a of actions) {
    const key = keyOf(a);
    if (key !== undefined) groups.set(key, [...(groups.get(key) ?? []), a]);
  }
  return actions.flatMap((a): (OrchestratorAction | OrchestratorAction[])[] => {
    const key = keyOf(a);
    const group = key === undefined ? undefined : groups.get(key)!;
    if (!group || group.length < 2) return [a];
    const chosen = group.some((x) => x.status !== "pending_confirmation" && x.status !== "dismissed");
    if (chosen) return a.status === "dismissed" || a.status === "pending_confirmation" ? [] : [a];
    const held = group.filter((x) => x.status === "pending_confirmation");
    if (held.length === 0) return a === group[0] ? [a] : [];
    return a === group[0] ? [group] : [];
  });
}

/** The actions of one line that have a card of their own, so a button that may be the main one. */
export const singles = (actions: OrchestratorAction[]): OrchestratorAction[] => grouped(actions).filter((a): a is OrchestratorAction => !Array.isArray(a));

/** The cards of the actions that came from one chat line. `primaryId`: the one held action whose button is the main one. */
export function ActionCards({ actions, projectId, projects, primaryId, stale, onSaid }: {
  actions: OrchestratorAction[];
  projectId?: string | null;
  /** Names by id, for the chat over all projects. */
  projects?: ReadonlyMap<string, string>;
  primaryId?: string;
  stale?: boolean;
  onSaid?: (words: string) => void;
}) {
  const { t } = useTranslation();
  const list = useRef<HTMLUListElement>(null);
  // A choice that left with the focus in it: the card in its place takes it, else the log.
  const left = useRef<string>(undefined);
  const gone = useCallback((id: string) => void (left.current = id), []);
  useLayoutEffect(() => {
    const id = left.current;
    if (id === undefined) return;
    left.current = undefined;
    const card = [...(list.current?.children ?? [])].find((c): c is HTMLElement => c instanceof HTMLElement && c.dataset.action === id);
    (card ?? list.current?.closest<HTMLElement>("[role=log]"))?.focus();
  });
  if (actions.length === 0) return null;
  return (
    <ul ref={list} className="plain-list action-cards" aria-label={t("projectChat.actions.list")}>
      {grouped(actions).map((a) => (Array.isArray(a)
        ? <Choice key={a[0]!.id} actions={a} projectId={projectId} projects={projects} stale={stale} onSaid={onSaid} onGone={gone} />
        : <ActionCard key={a.id} action={a} projectId={projectId} project={projects?.get(a.projectId ?? "")} primary={a.id === primaryId} stale={stale} onSaid={onSaid} />))}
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
