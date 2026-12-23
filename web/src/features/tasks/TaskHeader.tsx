import { lazy, Suspense, useCallback, useLayoutEffect, useRef, useState, type FocusEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Approval, Blocker, MockScenario, PullRequest, TaskDetail } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { CliText } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { ExternalLink } from "../../ui/ExternalLink";
import { SelectField } from "../../ui/Field";
import { FormAlert, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { Menu } from "../../ui/Menu";
import { useNotify } from "../../ui/notify";
import { RelativeTime } from "../../ui/RelativeTime";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { blockerAction, blockerTodo } from "../blockers/BlockerItem";
import { blockerDetail, destination, detailIsAnswer, detailLabel, detailLang } from "../blockers/model";
import { whoIs } from "../blockers/who";
import { useMockControls } from "../demo/api";
import { decideHash, holdHash, placeId } from "../taskFeed/places";
import {
  tasksPath, useCancelTask, useMergeWithoutCI, usePauseTask, useResumeTask, useMockRun, usePlanTask, useResumeCI, useRetryMerge, useRetryTask,
} from "./api";
import { AgentTimeValue, TaskStateBadge } from "./badges";
import { FailureStatus } from "./FailureBlock";
import { failureOf, refusalSaid } from "./failure";
import { retryMergeWords } from "./mergeRefusal";
import { useRepositoryChoices } from "./RepositoryField";
import { canStop, canWork, decidable, taskActions, taskControls, type TaskActionId } from "./taskActivity";
import { isTerminal } from "./api";
import { PrBadges, VerdictBadge } from "./workBadges";
import { useMe } from "../identity/api";
import { LeftDrafts } from "../request/LeftDrafts";
// KIN-551: opened on demand only, so it stays out of the first load (the bundle budget).
const InterruptDialog = lazy(() => import("./InterruptDialog").then((m) => ({ default: m.InterruptDialog })));
import "./tasks.css"; // KIN-393: it stands outside the task page too (the workbench's desk)

/**
 * The task header (KIN-159, KIN-277): the title with its state; then what happens now, in plain words, beside the one
 * primary next action (the rest is in the menu); then the facts: project, YouTrack issue, pull requests with CI and
 * merge, the review, agent time. The mock planner is a secondary "Demo" action, only in demo mode or a developer build
 * (KIN-154).
 *
 * `plain` is the workbench's desk (KIN-563): title, then the facts with the state among them, then what waits and what
 * happens; one primary button beside the reason, every other action in the "…" menu.
 */
export function TaskHeader({ d, projectName, approvals, blockers, isOwner, plain = false, first, decision, summary, decides = false }: {
  d: TaskDetail;
  projectName: string;
  approvals?: Approval[];
  blockers?: Blocker[];
  isOwner: boolean;
  /** KIN-393: the workbench's desk. Only the platform's own words: no CLI, GitHub or log text, which may quote code (owner, 15.12.2026). */
  plain?: boolean;
  /** KIN-569: what waits for the reader's answer, right under the title, so it is in view on a phone. */
  first?: ReactNode;
  /**
   * KIN-399, the desk: the decision that waits, in place of the note of what happens now; the header's own actions then
   * stand in the menu beside the title, away from it.
   */
  decision?: ReactNode;
  /** KIN-399, the desk: what belongs right after the status: the pull requests, the ways to the chat. */
  summary?: ReactNode;
  /** KIN-435: "Approve" is where a plan is decided: the links of the task's chat lead to it. */
  decides?: boolean;
}) {
  const { t } = useTranslation();
  const task = d.task;
  const actions = taskActions(d, approvals);
  // A blocker read before the task's last change no longer holds: only one that knows the same state is shown.
  const held = (blockers ?? []).filter((b) => b.taskId === task.id && (!b.taskState || b.taskState === task.state))
    .sort((x, y) => Number(y.actionable) - Number(x.actionable));
  const needsPerson = held.some((b) => b.who.kind !== "system") || !!task.blockReason;
  // KIN-583: a stopped task is explained in three parts instead of the note of what happens now.
  const failure = failureOf(d, blockers ?? []);
  // KIN-528: a refused merge links to its pull request on GitHub, so the header needs no second way to it.
  const refusedOnGitHub = !!refusalSaid(d, failure)?.pr.url;
  const why = !canWork(d) && (task.state === "CREATED" || task.state === "FAILED") && d.whyNot
    && <p className="muted small">{t(`taskPage.whyNot_${d.whyNot}`)}</p>;
  // The desk's button stands with the reason it answers; without one the menu stands beside the title.
  const button = !plain || (!decision && (!!actions.primary || taskControls(d).resume));
  // One owner for the whole life of the header: what was typed, asked or refused stays when the button and the menu
  // change place (KIN-563).
  const own = useTaskActions({ d, primary: actions.primary, more: actions.more, approval: decidable(d, approvals), decides, isOwner,
    variant: !plain ? "classic" : button ? "desk" : "menu" });
  const offered = (canWork(d) || canStop(d)) && own.controls;
  const bar = offered && (
    <div className={plain && !button ? "task-actions-bar task-actions-head" : "task-actions-bar"}>
      {!plain && own.alert}
      {own.controls}
    </div>
  );
  const header = useKeptFocus();
  // Nothing is needed from anybody: the desk says what happens in a line, not in a box.
  const loud = failure ? "card warn task-now failure" : needsPerson ? "card warn task-now" : plain ? "task-now quiet" : "card task-now";
  const facts = (
    <ul className="plain-list actions touch-links" aria-label={t("taskPage.facts")}>
      {plain && (
        <li className="task-chip">
          <TaskStateBadge state={task.state} />
          {task.paused && <Badge tone="warning">{t("tasks.paused")}</Badge>}
        </li>
      )}
      <li className="task-chip">
        <span className="task-chip-label">{t("tasks.project")}</span>{" "}
        <Link to={tasksPath(task)}>{projectName}</Link>
      </li>
      {task.youtrackIssue && (
        <li className="task-chip">
          <span className="task-chip-label">{t("taskPage.youtrack")}</span>{" "}
          <code>{task.youtrackIssue}</code>
        </li>
      )}
      {task.issue?.provider === "local" && (
        <li className="task-chip">
          <span className="task-chip-label">{t("issue.title")}</span>{" "}
          <Link to={`/issues/${encodeURIComponent(task.issue.key)}`}>{task.issue.key}</Link>
        </li>
      )}
      {/* On the desk (plain) the pull requests and the review have their own places: one of each (KIN-399). */}
      {!plain && (d.pullRequests ?? []).filter((p) => p.number).map((p) => (
        <PrChip key={`${p.repository}/${p.branch}`} p={p} />
      ))}
      {!plain && <ReviewChip d={d} />}
      {d.startedBy && (
        <li className="task-chip">
          <span className="task-chip-label">{t(d.planning ? "taskPage.startedBy" : "taskPage.createdBy")}</span>{" "}
          <span>{d.startedBy}</span>
        </li>
      )}
      <li className="task-chip">
        <span className="task-chip-label">{t("tasks.agentTime")}</span>{" "}
        <AgentTimeValue ms={d.time.agentMs} status={d.time.agentStatus} />
      </li>
    </ul>
  );
  return (
    <header ref={header.ref} onFocus={header.onFocus} className={plain ? "task-header desk-head" : "task-header"}>
      <div className="row task-title-row">
        <PageHeading>{task.title}</PageHeading>
        {!plain && <TaskStateBadge state={task.state} />}
        {!plain && task.paused && <Badge tone="warning">{t("tasks.paused")}</Badge>}
        {plain && !button && bar}
      </div>
      {/* Under the title and as wide as the page: beside the menu it would squeeze the title on a phone. */}
      {plain && own.alert}
      {plain && facts}
      {first}
      {decision ? (
        decision
      ) : (
      <div className={loud} id={failure && placeId(holdHash)} tabIndex={failure && -1}>
        <div className="task-now-text">
          {/* KIN-164: one polite status region (<output>, implicit role="status") that stays in place, so a state change
              is announced (a region inserted together with its text is not). */}
          <output className={failure ? "task-status failure-facts" : "task-status"}>
            {failure ? <FailureStatus d={d} failure={failure} known={!!blockers} work={canWork(d)} />
              : held.length > 0 ? held.map((b) => <HeldBy key={b.id} b={b} />) : <StatusText d={d} plain={plain} />}
          </output>
          {held.map((b) => <HeldDetail key={b.id} b={b} taskId={task.id} covered={actions.primary === "approve"} linked={refusedOnGitHub && b.kind === "merge_failed"} plain={plain || !!failure} />)}
          {/* The original text of a stopped task: untrusted, folded. */}
          {failure?.detail && <TechnicalDetails>{failure.detail}</TechnicalDetails>}
        </div>
        {why}
        {button && bar}
      </div>
      )}
      {summary}
      {!plain && facts}
      {own.dialogs}
    </header>
  );
}

/** What holds the task, who acts and what they do: the words of the Blockers page (KIN-247). */
function HeldBy({ b }: { b: Blocker }) {
  const { t } = useTranslation();
  return (
    <>
      <strong>{t(`blockers.kind_${b.kind}`)}</strong>{" "}
      {/* What to do is for the one who can do it; the others read who that is. The spaces keep the words apart when
          the styles are not there (copied text, a screen reader's line). */}
      {(b.actionable || b.who.kind === "system") && <span>{blockerTodo(t, b)}</span>}{" "}
      {b.who.kind !== "system" && (
        <span className="small">{t("blockers.who")}: {b.actionable ? t("blockers.whoIs_you") : whoIs(t, b.who)}</span>
      )}
    </>
  );
}

/** The technical reason, the next try and the place to act, where that is not this page or its main button. */
function HeldDetail({ b, taskId, covered, linked, plain }: { b: Blocker; taskId: string; covered: boolean; linked: boolean; plain: boolean }) {
  const { t, i18n } = useTranslation();
  // KIN-569: the agent's question stands once, on its card with the answers; the header does not repeat it.
  const detail = plain || b.kind === "decision" ? undefined : blockerDetail(b);
  const to = b.where.href;
  const elsewhere = !linked && to !== `/tasks/${taskId}` && !(covered && destination(to) === "approval");
  if (!detail && !b.retryAt && !elsewhere) return null;
  return (
    <>
      {/* Untrusted: text only. */}
      {detail && !detailIsAnswer(b) && <TechnicalDetails>{detail}</TechnicalDetails>}
      {detail && detailIsAnswer(b) && (
        <p className="small">
          <span className="muted">{t(detailLabel(b))}: </span>
          <span lang={detailLang(b, i18n.language)}><CliText>{detail}</CliText></span>
        </p>
      )}
      {b.retryAt && <p className="small">{t("blockers.retryAt")}: <RelativeTime iso={b.retryAt} /></p>}
      {elsewhere && <p><Link to={to} className="tap-link">{blockerAction(t, b)}</Link></p>}
    </>
  );
}

/** Nothing holds the task, or it is not known what: its state in a sentence. */
function StatusText({ d, plain }: { d: TaskDetail; plain: boolean }) {
  const { t } = useTranslation();
  const task = d.task;
  const reason = plain ? undefined : task.reason;
  if (task.blockReason) return <>{t(`tasks.block_${task.blockReason}`)}{reason && ` — ${reason}`}</>;
  // Red CI that the agent is already fixing is not the person's problem yet: say so, and when it becomes one.
  const red = task.state === "RUNNING" || task.state === "VERIFYING"
    ? (d.pullRequests ?? []).find((p) => p.state === "open" && p.ci === "failed" && (p.ciRound ?? 0) > 0)
    : undefined;
  if (red) {
    return (
      <>
        <strong>{t("taskPage.ciFixing", { repo: red.repository, n: red.number ?? 0 })}</strong>
        <span>{t("taskPage.ciFixingText", { round: red.ciRound ?? 0, max: red.ciMaxRounds ?? 0 })}</span>
      </>
    );
  }
  return <>{t(`taskPage.status_${task.state}`)}</>;
}

function PrChip({ p }: { p: PullRequest }) {
  const { t } = useTranslation();
  return (
    <li className="task-chip">
      {p.url ? <ExternalLink href={p.url}>{t("taskPage.pr", { n: p.number ?? 0 })}</ExternalLink> : t("taskPage.pr", { n: p.number ?? 0 })}
      <PrBadges p={p} />
    </li>
  );
}

/** The latest review verdict of the execution, or the round in progress. */
function ReviewChip({ d }: { d: TaskDetail }) {
  const { t } = useTranslation();
  const loops = (d.execution?.steps ?? []).map((s) => s.review).filter((r) => !!r);
  if (loops.length === 0) return null;
  const changes = loops.some((r) => r.verdict?.verdict === "changes_requested" && r.phase !== "publish");
  const inReview = loops.find((r) => r.phase === "review");
  const approved = loops.some((r) => r.verdict?.verdict === "approve");
  return (
    <li className="task-chip">
      <span className="task-chip-label">{t("taskPage.review")}</span>{" "}
      {/* Rounds count from 0 (the first review); people count from 1. */}
      {inReview ? <Badge tone="info">{t("taskPage.reviewRound", { n: inReview.round + 1 })}</Badge>
        : changes ? <VerdictBadge verdict="changes_requested" />
        : approved ? <VerdictBadge verdict="approve" />
        : <Badge>{t("taskPage.reviewPending")}</Badge>}
    </li>
  );
}

const scenarios: MockScenario[] = ["success", "fail", "flaky", "crash", "hang", "gate", "scope"];

/**
 * The focus was on one of the header's actions or in its dialog and that element went away (the button and the menu
 * changed place, a dialog closed over a moved trigger): it goes to the menu button, or to the heading.
 */
function useKeptFocus() {
  const ref = useRef<HTMLElement>(null);
  const last = useRef<Element | null>(null);
  const onFocus = (e: FocusEvent) => {
    last.current = e.target.closest(".task-actions-bar, dialog, [role=menu]") ? e.target : null;
  };
  useLayoutEffect(() => {
    if (!last.current || last.current.isConnected || document.activeElement !== document.body) return;
    last.current = null;
    const to = ref.current?.querySelector<HTMLElement>('.task-actions-bar [aria-haspopup="menu"]') ?? ref.current?.querySelector("h1");
    to?.focus({ preventScroll: true });
  });
  return { ref, onFocus };
}

/** The task's actions: the mutations, what is being confirmed or typed and what was refused; the parts to place. */
function useTaskActions({ d, primary, more, approval, decides, isOwner, variant }: {
  /**
   * `classic`: the buttons in a row, the rest in the menu. `desk`: the one main button, the rest in the menu.
   * `menu`: the menu alone, the main action first in it (a decision beside it has the page's button).
   */
  variant: "classic" | "desk" | "menu";
  d: TaskDetail;
  primary?: TaskActionId;
  more: TaskActionId[];
  approval?: Approval;
  decides: boolean;
  isOwner: boolean;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const task = d.task;
  const planAI = usePlanTask(task.id);
  const resumeCI = useResumeCI(task.id);
  const retry = useRetryTask(task.id);
  const retryMerge = useRetryMerge(task.id);
  const mergeWithoutCI = useMergeWithoutCI(task.id);
  const cancel = useCancelTask(task.id);
  const pause = usePauseTask(task.id);
  const unpause = useResumeTask(task.id);
  const controls = taskControls(d);
  const [interrupting, setInterrupting] = useState(false);
  const me = useMe(true).data?.id;
  const mock = useMockRun(task.id);
  const showDemo = useMockControls() && task.state === "CREATED";
  const [confirming, setConfirming] = useState<TaskActionId | "demo">();
  const [scenario, setScenario] = useState<MockScenario>("success");
  const [error, setError] = useState<string>();
  const close = useCallback(() => setConfirming(undefined), []);

  const run: Record<Exclude<TaskActionId, "approve">, { busy: boolean; go: () => void }> = {
    planAI: { busy: planAI.isPending, go: () => planAI.mutate(undefined, done(t("tasks.planAIDone"))) },
    replanAI: { busy: planAI.isPending, go: () => planAI.mutate(undefined, done(t("tasks.planAIDone"))) },
    resumeCI: { busy: resumeCI.isPending, go: () => resumeCI.mutate(undefined, done(t("tasks.resumeCIDone"))) },
    retry: { busy: retry.isPending, go: () => retry.mutate(undefined, done(t("tasks.retryDone"))) },
    retryMerge: { busy: retryMerge.isPending, go: () => retryMerge.mutate(undefined, done(retryMergeWords(t, d).done)) },
    mergeWithoutCI: { busy: mergeWithoutCI.isPending, go: () => mergeWithoutCI.mutate(undefined, done(t("tasks.mergeWithoutCIDone"))) },
    cancel: { busy: cancel.isPending, go: () => cancel.mutate(t("tasks.cancelReason"), done(t("tasks.cancelDone"))) },
  };
  function done(message: string) {
    return {
      onSuccess: () => notify(message),
      onError: (e: unknown) => setError(errorMessage(t, e)),
      onSettled: () => setConfirming(undefined),
    };
  }
  const label = (a: TaskActionId): string => {
    switch (a) {
      case "approve": return t(isOwner ? "taskPage.approve" : "taskPage.seeRequest"); // only the Owner decides
      case "planAI": return t("tasks.planAI");
      case "replanAI": return t("tasks.replanAI");
      case "resumeCI": return t("tasks.resumeCI");
      case "retry": return t("tasks.retry");
      case "retryMerge": return retryMergeWords(t, d).label;
      case "mergeWithoutCI": return t("tasks.mergeWithoutCI");
      case "cancel": return t("tasks.cancel");
    }
  };
  // KIN-188: no hint for approve — the status line above already says the plan waits for approval.
  const hint = (a: TaskActionId): string | undefined => {
    switch (a) {
      case "approve": return undefined;
      case "planAI": return t(d.canManage ? "tasks.planAIHint" : "tasks.planAIHintMember");
      case "replanAI": return t("tasks.replanAIHint");
      case "resumeCI": return t("tasks.resumeCIHint");
      case "retry": return t("tasks.retryHint");
      case "retryMerge": return retryMergeWords(t, d).hint;
      case "mergeWithoutCI": return t("tasks.mergeWithoutCIText");
      case "cancel": return t("tasks.cancelText");
    }
  };
  // Planning reads a repository: without one it can only fail, so the next step is to add it.
  const repositories = useRepositoryChoices(primary === "planAI" ? task.projectId : "").data;
  const noRepository = primary === "planAI" && repositories?.length === 0;
  const folded = variant !== "classic";
  const inMenu = folded ? more : more.filter((a) => a !== "cancel");
  const press = (a: Exclude<TaskActionId, "approve">) => {
    setError(undefined);
    // A replan drops the current revision's approvals, and a merge changes dev: they confirm even as the next action.
    if (a === "replanAI" || a === "retryMerge") setConfirming(a);
    else run[a].go();
  };
  const doPause = () => {
    setError(undefined);
    pause.mutate(undefined, done(t("tasks.pauseDone")));
  };
  const doResume = () => {
    setError(undefined);
    unpause.mutate(undefined, done(t("tasks.resumeDone")));
  };
  const doInterrupt = () => {
    setError(undefined);
    setInterrupting(true);
  };
  const items = [
    ...(variant === "menu" && primary && primary !== "approve" ? [{ id: primary, label: label(primary), onSelect: () => press(primary), disabled: run[primary].busy }] : []),
    ...(variant === "menu" && controls.resume ? [{ id: "resume", label: t("tasks.resumeTask"), onSelect: doResume, disabled: unpause.isPending }] : []),
    ...(folded && controls.pause ? [{ id: "pause", label: t("tasks.pause"), onSelect: doPause, disabled: pause.isPending }] : []),
    ...(folded && controls.interrupt ? [{ id: "interrupt", label: t("tasks.interrupt"), onSelect: doInterrupt }] : []),
    ...inMenu.map((a) => ({ id: a, label: label(a), danger: a === "mergeWithoutCI" || a === "cancel", onSelect: () => setConfirming(a) })),
    ...(folded && showDemo ? [{ id: "demo", label: t("tasks.demoLabel"), onSelect: () => setConfirming("demo") }] : []),
  ];
  const offered = !!primary || more.length > 0 || showDemo || controls.interrupt || controls.pause || controls.resume;
  const buttons = offered && (
    <>
      <div className="row task-actions-row">
        {variant === "menu" ? null : primary === "approve" && approval ? (
          <Link id={decides ? placeId(decideHash) : undefined} to={`/approvals/${encodeURIComponent(approval.id)}`} className={buttonClass("primary")}>
            {label("approve")}
          </Link>
        ) : noRepository ? (
          isOwner && <Link to={`/projects/${encodeURIComponent(task.projectId)}/repositories`} className={buttonClass("primary")}>{t("tasks.addRepository")}</Link>
        ) : primary && primary !== "approve" ? (
          <Button variant="primary" loading={run[primary].busy} onClick={() => press(primary)}>
            {label(primary)}
          </Button>
        ) : null}
        {!folded && showDemo && (
          <Button variant="secondary" onClick={() => setConfirming("demo")}>
            {t("tasks.demoLabel")}
          </Button>
        )}
        {/* The way out is always in view, not behind "…" (Nielsen 3). */}
        {!folded && more.includes("cancel") && (
          <Button variant="ghost" onClick={() => setConfirming("cancel")}>
            {label("cancel")}
          </Button>
        )}
        {!folded && controls.interrupt && (
          <Button variant="secondary" onClick={doInterrupt}>
            {t("tasks.interrupt")}
          </Button>
        )}
        {!folded && controls.pause && (
          <Button variant="secondary" loading={pause.isPending} onClick={doPause}>
            {t("tasks.pause")}
          </Button>
        )}
        {variant !== "menu" && controls.resume && (
          <Button variant="primary" loading={unpause.isPending} onClick={doResume}>
            {t("tasks.resumeTask")}
          </Button>
        )}
        {items.length > 0 && <Menu label={t("taskPage.more")} items={items} />}
      </div>
      {noRepository ? (
        <p className="muted small task-action-hint">{t(isOwner ? "tasks.noRepository" : "tasks.noRepositoryAsk")}</p>
      ) : (
        variant !== "menu" && primary && hint(primary) && <p className="muted small task-action-hint">{hint(primary)}</p>
      )}
    </>
  );
  const dialogs = (
    <>
      {isTerminal(d.task.state) && !interrupting && <LeftDrafts under={me ? `${me}/interrupt/${task.id}` : ""} />}
      {interrupting && (
        <Suspense fallback={null}>
          <InterruptDialog taskId={task.id} onClose={() => setInterrupting(false)} />
        </Suspense>
      )}
      {confirming === "demo" && (
        <ConfirmDialog
          title={t("tasks.demoRunTitle")}
          text={t("tasks.scenarioHint")}
          confirmLabel={t("taskPage.demoRun")}
          cancelLabel={t("taskPage.demoClose")}
          tone="primary"
          busy={mock.isPending}
          onCancel={close}
          onConfirm={() => {
            setError(undefined);
            mock.mutate(scenario, done(t("tasks.mockRunDone")));
          }}
        >
          <SelectField label={t("tasks.scenario")} value={scenario} onChange={(e) => setScenario(e.target.value as MockScenario)}>
            {scenarios.map((s) => (
              <option key={s} value={s}>
                {t(`tasks.scenario_${s}`)}
              </option>
            ))}
          </SelectField>
        </ConfirmDialog>
      )}
      {confirming && confirming !== "demo" && confirming !== "approve" && (
        <ConfirmDialog
          title={confirming === "cancel" ? t("tasks.cancelTitle", { title: task.title })
            : confirming === "retryMerge" ? retryMergeWords(t, d).title : t(`taskPage.confirm_${confirming}`)}
          text={hint(confirming) ?? ""}
          confirmLabel={label(confirming)}
          cancelLabel={confirming === "cancel" ? t("tasks.cancelKeep") : confirming === "mergeWithoutCI" ? t("tasks.mergeWithoutCIKeep") : t("taskPage.keep")}
          tone={confirming === "cancel" || confirming === "mergeWithoutCI" ? "danger" : "primary"}
          busy={run[confirming].busy}
          onCancel={close}
          onConfirm={() => {
            setError(undefined);
            run[confirming].go();
          }}
        />
      )}
    </>
  );
  return { alert: <FormAlert message={error} />, controls: buttons, dialogs };
}
