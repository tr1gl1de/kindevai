import { Suspense, useContext, useEffect, useId, useRef, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import { useTalkScreen } from "./useTalkScreen";
import { TaskArtifactsPanel } from "../artifacts/ArtifactsPanel";
import { TaskTrackerActionsPanel } from "../trackeractions/TrackerActionsPanel";
import { TaskAutonomy } from "../autonomy/TaskAutonomy";
import { MergeTogether } from "../tasks/MergeTogether";
import { taskCIHash } from "../tasks/PullRequestsSection";
import { taskChatHash } from "../telegram/webapp";
import { isApiError } from "../../api/client";
import { ChunkErrorBoundary } from "../../app/ChunkErrorBoundary";
import { page } from "../../app/page";
import type { Approval, PullRequest, TaskDetail } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { ContextPanelSlotContext } from "../../ui/ContextPanelSlot";
import { plainText } from "../planDiscussion/plainText";
import { ExternalLink } from "../../ui/ExternalLink";
import { ErrorState, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { errorMessage, useLoadFailed, useShownData } from "../../ui/errors";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import { Tabs } from "../../ui/Tabs";
import { chatIcon, stepsIcon, tasksIcon } from "../../ui/icons";
import { subject } from "../approvals/ApprovalDecision";
import { useApproval } from "../approvals/api";
import { OpenDecisions, talkHasDecisions, useFirstDecisionsRead } from "../decisions/AgentDecisions";
import { TalkHiddenContext } from "./RightTalk";
import { RiskBadge } from "../approvals/badges";
import { useTaskBlockers } from "../blockers/api";
import { useProjects } from "../projects/queries";
import { TaskRequest } from "../request/TaskRequest";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useTaskChat } from "../taskChat/api";
import { MergeReview } from "../taskChat/MergeReview";
import { ReviewLeftover } from "../taskChat/ReviewLeftover";
import { tasksPath, useTask, useTaskApprovals } from "../tasks/api";
import { AgentTimeValue, StepStateBadge } from "../tasks/badges";
import { decidable } from "../tasks/taskActivity";
import { TaskHeader } from "../tasks/TaskHeader";
import { WhatWasDone } from "../tasks/WhatWasDone";
import { PrBadges, TestsBadge, VerdictBadge } from "../tasks/workBadges";
import { Disclosure } from "../../ui/Disclosure";

const RunnerStatusCard = page(() => import("../../app/RunnerStatusCard"), "RunnerStatusCard");
// KIN-421: the task chat loads when its tab is first chosen.
// KIN-564: the steps with attempts and logs load when the desk shows them (the bundle budget).
const StepsSection = page(() => import("../tasks/StepsSection"), "StepsSection");
const TaskChat = page(() => import("../taskChat/TaskChat"), "TaskChat");

/**
 * A task in the workbench's centre (KIN-393, variant B's page; owner 15.12.2026: "I don't need to look at code"): first
 * what is needed from the person — the task's state and next step, and the decision with its risk and answers — then what
 * was done in plain words, then the plan, the checks and the details, folded. No diff, code, log or test output anywhere:
 * file names at most as a folded list with a count; the pull request on GitHub is one link away. The conversation with
 * the agent is the right panel's (KIN-394). The classic page stays at the same address until the shell is switched on.
 */
export function TaskDesk({ isOwner }: { isOwner: boolean }) {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const q = useTask(id);
  const failed = useLoadFailed(q);
  const { hash, search } = useLocation();
  // No right panel (narrower than 1024 px, the Mini App): the talk is a screen of its own, one button away.
  const talkScreen = useTalkScreen();
  const back = { to: "/tasks", label: t("tasks.back") };
  // A chat link (Telegram's "open the chat", #chat) lands on the talk: its own screen without a right panel.
  if (talkScreen && hash === taskChatHash) return <Navigate to={`/tasks/${encodeURIComponent(id)}/talk`} replace />;
  // KIN-428: the same for the task chat: no tab squeezed under the header, a screen of its own (`/tasks/:id/chat`).
  if (talkScreen && new URLSearchParams(search).get("tab") === "chat") return <Navigate to={`/tasks/${encodeURIComponent(id)}/chat`} replace />;
  if (q.isPending) return <PageSkeleton back={back} title={t("tasks.detailTitle")} />;
  if (isApiError(q.error, "not_found") || isApiError(q.error, "forbidden")) {
    return (
      <>
        <PageHeading>{t("tasks.notFound")}</PageHeading>
        <p>{t("tasks.notFoundText")}</p>
        <Link to="/tasks">{t("tasks.openList")}</Link>
      </>
    );
  }
  if (failed || !q.data) return <PageError title={t("tasks.detailTitle")} back={back} message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  return <Desk d={q.data} isOwner={isOwner} talkScreen={talkScreen} />;
}

/** `talkScreen`: no right panel (a phone, the Mini App), so the talk is a screen of its own, one link away. */
function Desk({ d, isOwner, talkScreen }: { d: TaskDetail; isOwner: boolean; talkScreen: boolean }) {
  const { t } = useTranslation();
  const task = d.task;
  const projects = useProjects();
  const approvals = useTaskApprovals(task.id, d.canManage);
  const [params] = useSearchParams();
  const navigate = useNavigate();
  // KIN-569: with the right panel open the talk in it says what happens to a request; the page stays silent then.
  const talkHidden = useContext(TalkHiddenContext); // KIN-579: the project's chat stands in the talk's place
  const talkSays = useContext(ContextPanelSlotContext) instanceof HTMLElement && !talkHidden && talkHasDecisions(d);
  const readingDecisions = useFirstDecisionsRead(d);
  const blockers = useTaskBlockers(task.id, task.state !== "COMPLETED" && task.state !== "CANCELLED");
  // KIN-574: they decide what the person does: refused ones offer nothing, old ones say so.
  const requests = useShownData(approvals);
  const holds = useShownData(blockers)?.blockers;
  const decision = decidable(d, requests);
  // KIN-583: the merge into dev is decided here, on the same card as in the task chat (its read, no other). Who does
  // not manage the task sees no requests: the card tells them who decides.
  const mayMerge = task.state === "VERIFYING"
    && (decision ? decision.scope === "integrate_dev" && decision.reason === "plan" : !d.canManage);
  const chat = useTaskChat(task.id, mayMerge);
  const talk = useShownData(chat);
  const review = mayMerge ? talk?.review : undefined;
  // On the first load the card and the reason a task stands still come with the page: both are tall and would push
  // everything down.
  const readingReview = useFirstLoad(approvals, chat, blockers);
  if ((d.canManage && approvals.isPending) || projects.isPending || readingDecisions || readingReview) return <PageSkeleton title={task.title} />;
  const projectName = projects.data?.find((p) => p.id === task.projectId)?.name ?? task.projectId;
  // The decision stands below as the page's one primary action: the header offers no approval at all, so it cannot
  // point at another request than the one on the screen.
  const others: Approval[] | undefined = decision ? requests?.filter((a) => a.state !== "pending") : requests;
  const unknown = d.canManage && approvals.isError && !requests;
  const card = review && (!decision || !review.canDecide || review.approvalId === decision.id) ? review : undefined;
  const decisionBlock = card ? <MergeReview taskId={task.id} card={card} level={2} />
    : decision && (mayMerge && chat.isPending ? <Skeleton variant="card" /> : <Decision a={decision} />);
  // KIN-421: the task and the chat with the agent about it, as two tabs; ?tab=chat opens the chat.
  // KIN-564: and the steps with their attempts, logs and thinking (the classic page's component), ?tab=steps.
  const asked = params.get("tab");
  const tab = asked === "chat" || asked === "steps" ? asked : "task";
  // #ci needs no tab here: the pull requests with their CI stand in the header, always shown, and scroll into view.
  const stepsOpen = asked === "steps";
  const select = (id: string) => {
    const next = new URLSearchParams(params);
    if (id === "chat" || id === "steps") next.set("tab", id);
    else next.delete("tab");
    const search = next.toString();
    void navigate({ search: search ? `?${search}` : "" }, { replace: true, preventScrollReset: true });
  };
  const steps = (
    <ChunkErrorBoundary>
      <Suspense fallback={<Skeleton variant="card" />}>
        <StepsSection d={d} isOwner={isOwner} />
      </Suspense>
    </ChunkErrorBoundary>
  );
  const stepCount = (n: number) => t("workbench.deskStepCount", { count: n });
  const checked = checkedSteps(d);
  const summary = (
    <div className="stack">
      <TaskAutonomy taskId={task.id} state={task.state} />
      <TaskRequest d={d} />
      <div className="card disclosure-group">
        <Folded title={t("workbench.deskPlan")} meta={d.revision && stepCount(d.revision.steps.length)}>
          <Plan d={d} />
        </Folded>
        <Folded title={t("workbench.deskChecks")} meta={checksResult(t, checked)}>
          <Checks d={d} />
        </Folded>
        <Folded title={t("tasks.details")} meta={projectName}>
          <dl className="details">
            <dt>{t("tasks.project")}</dt>
            <dd>
              <Link to={tasksPath(task)} className="touch-link">{projectName}</Link>
            </dd>
            <dt>{t("tasks.createdAt")}</dt>
            <dd><RelativeTime iso={task.createdAt} /></dd>
            <dt>{t("tasks.updatedAt")}</dt>
            <dd><RelativeTime iso={task.updatedAt} /></dd>
            <dt>{t("tasks.agentTime")}</dt>
            <dd><AgentTimeValue ms={d.time.agentMs} status={d.time.agentStatus} /></dd>
          </dl>
          {/* The machine and its CLI limits: details, not the talk (the right panel is the conversation). */}
          <ChunkErrorBoundary>
            <Suspense fallback={<Skeleton variant="card" />}>
              <RunnerStatusCard taskId={task.id} isOwner={isOwner} />
            </Suspense>
          </ChunkErrorBoundary>
        </Folded>
        {/* KIN-564: no tab on a phone or in the Mini App: the steps are a section of the screen, open when linked (?tab=steps). */}
        {talkScreen && (
          <Folded title={t("tasks.stepsTitle")} meta={d.execution && stepCount(d.execution.steps.length)} open={stepsOpen} id="desk-steps">
            {steps}
          </Folded>
        )}
      </div>
      {/* The files the agents returned: the right panel on a computer, the page on a phone (ContextPanelContent). */}
      <TaskTrackerActionsPanel taskId={task.id} state={task.state} />
      <TaskArtifactsPanel taskId={task.id} stepTitles={Object.fromEntries((d.execution?.steps ?? []).map((s) => [s.id, s.title]))} />
    </div>
  );
  // The first screen (KIN-399): what is needed from the person, then what was done; the facts, the other actions and the
  // rest below.
  return (
    <div className="stack wb-desk">
      <TaskHeader d={d} projectName={projectName} approvals={others} blockers={holds} isOwner={isOwner} plain
        first={
          <>
            <OpenDecisions d={d} quiet={talkSays} />
            {!card && <ReviewLeftover taskId={task.id} level={2} />}
          </>
        }
        decision={decisionBlock}
        summary={
          <>
            {unknown && (
              <ErrorState title={t("taskPage.waitUnknown")} message={errorMessage(t, approvals.error)} onRetry={() => void approvals.refetch()} />
            )}
            {talkScreen && (
              <p>
                <Link to={`/tasks/${encodeURIComponent(task.id)}/talk`} className={buttonClass("secondary")}>{t("workbench.talkOpen")}</Link>
                {" "}
                <Link to={`/tasks/${encodeURIComponent(task.id)}/chat`} className={buttonClass("secondary")}>{t("workbench.chatOpen")}</Link>
              </p>
            )}
            <WhatWasDone d={d} pullRequests={false} />
            <PullRequests prs={(d.pullRequests ?? []).filter((p) => p.current !== false)} />
          </>
        } />
      {/* KIN-428: no right panel (a phone, the Mini App): the chat is a screen of its own, so no tab is left to choose. */}
      {talkScreen ? summary : (
      <Tabs
        label={t("workbench.deskTabs")}
        selected={tab}
        onSelect={select}
        tabs={[
          {
            id: "task",
            label: t("workbench.deskSummary"),
            icon: tasksIcon,
            content: summary,
          },
          { id: "steps", label: t("tasks.stepsTitle"), icon: stepsIcon, content: steps },
          {
            id: "chat",
            label: t("workbench.deskChat"),
            icon: chatIcon,
            content: (
              <ChunkErrorBoundary>
                <Suspense fallback={<Skeleton variant="card" />}>
                  <TaskChat taskId={task.id} canManage={d.canManage} decides={!card} leftover={false} />
                </Suspense>
              </ChunkErrorBoundary>
            ),
          },
        ]}
      />
      )}
    </div>
  );
}

/**
 * The change on GitHub, in words (KIN-399): each pull request as a link with its CI and merge marks, whether all of them
 * merge together; no branches, commits or GitHub's own sentences. A CI blocker's link (#ci) lands here.
 */
function PullRequests({ prs }: { prs: PullRequest[] }) {
  const { t } = useTranslation();
  const heading = useRef<HTMLHeadingElement>(null);
  const toCI = useLocation().hash === taskCIHash && prs.length > 0;
  useEffect(() => {
    if (!toCI) return;
    heading.current?.scrollIntoView?.({ block: "start" });
    heading.current?.focus({ preventScroll: true });
  }, [toCI]);
  if (prs.length === 0) return null;
  return (
    <section id={taskCIHash.slice(1)} aria-labelledby="desk-prs" className="section">
      <h2 id="desk-prs" ref={heading} tabIndex={-1}>{t("tasks.prsTitle")}</h2>
      <MergeTogether prs={prs} />
      <ul className="plain-list stack">
        {prs.map((p) => (
          <li key={`${p.repository} ${p.branch}`} className="row">
            {p.url && p.number ? (
              <ExternalLink href={p.url} className="touch-link">{t("tasks.prLink", { repository: p.repository, n: p.number })}</ExternalLink>
            ) : (
              <strong>{p.repository}</strong>
            )}
            <PrBadges p={p} />
            {p.state === "open" && (p.ciRound ?? 0) > 0 && <span className="muted">{t("tasks.ciRound", { n: p.ciRound ?? 0, max: p.ciMaxRounds ?? 0 })}</span>}
            {p.mergeWaitsForOthers && <span className="muted">{t("tasks.mergeWaitsForOthers")}</span>}
          </li>
        ))}
      </ul>
    </section>
  );
}

/**
 * The request that waits, first on the page (KIN-399): what is decided, in a sentence, and how risky it is, with the one
 * main button to the request itself. The decision is taken there, where everything it allows is shown in full (KIN-370).
 */
function Decision({ a }: { a: Approval }) {
  const { t } = useTranslation();
  const id = useId();
  const q = useApproval(a.id);
  const review = useShownData(q);
  const href = `/approvals/${encodeURIComponent(a.id)}`;
  return (
    <section className="card wb-decision" aria-labelledby={id}>
      <h2 id={id}>{t(`approvals.subject_${subject(a)}`, { number: a.planRevision })}</h2>
      {review ? (
        <p className="wb-plan-summary">{plainText(review.revision.plan.summary, t("planDiscussion.codeLeftOut"))}</p>
      ) : q.isPending ? (
        <Skeleton />
      ) : (
        <p className="muted small">
          {t("workbench.deskSummaryFailed")}{" "}
          <Button size="sm" variant="ghost" onClick={() => void q.refetch()}>{t("app.retry")}</Button>
        </p>
      )}
      <p>
        <RiskBadge risk={a.risk} /> {t(`approvals.risk_${a.risk}`)}
      </p>
      <p>
        <Link to={href} className={buttonClass("primary")}>{t("workbench.deskDecide")}</Link>
      </p>
    </section>
  );
}

/** A part of the desk that opens; `meta` says what is inside without opening it. */
function Folded({ title, meta, children, open, id: anchor }: { title: string; meta?: ReactNode; children: ReactNode; open?: boolean; id?: string }) {
  const id = useId();
  return (
    <section aria-labelledby={id} id={anchor}>
      <Disclosure variant="section" title={title} titleId={id} headingLevel={2} meta={meta} reveal={open}>
        {children}
      </Disclosure>
    </section>
  );
}

/** The approved plan in words: its summary and its steps with where each stands. */
function Plan({ d }: { d: TaskDetail }) {
  const { t } = useTranslation();
  if (!d.revision) return <p className="muted">{t("workbench.deskNoPlan")}</p>;
  const state = new Map((d.execution?.steps ?? []).map((s) => [s.key, s.state]));
  return (
    <>
      {d.revision.summary && <p className="wb-plan-summary">{d.revision.summary}</p>}
      <ol>
        {d.revision.steps.map((s) => {
          const st = state.get(s.key);
          return (
            <li key={s.key}>
              {s.title} {st && <StepStateBadge state={st} />}
            </li>
          );
        })}
      </ol>
    </>
  );
}

/** What was checked, as results only: tests and the second agent's verdict with a count (the pull requests stand above). */
/** The steps that have test results or the second agent's verdict. */
const checkedSteps = (d: TaskDetail) => (d.execution?.steps ?? []).filter((s) => s.review?.handoff || s.review?.verdict);

/** The checks in one phrase: how many steps failed, or that all passed; nothing while some step's result is unknown. */
function checksResult(t: TFunction, steps: ReturnType<typeof checkedSteps>) {
  const failed = steps.filter((s) => s.review?.handoff?.testStatus === "failed" || s.review?.verdict?.verdict === "changes_requested").length;
  if (failed > 0) return t("workbench.deskChecksFailed", { count: failed, total: steps.length });
  const passed = steps.length > 0 && steps.every((s) => s.review?.handoff?.testStatus === "passed");
  return passed ? t("workbench.deskChecksPassed") : undefined;
}

function Checks({ d }: { d: TaskDetail }) {
  const { t } = useTranslation();
  const steps = checkedSteps(d);
  if (steps.length === 0) return <p className="muted">{t("workbench.deskNoChecks")}</p>;
  return (
    <>
      {steps.length > 0 && (
        <ul className="plain-list stack">
          {steps.map((s) => (
            <li key={s.id} className="row">
              <strong>{s.title}</strong>
              {s.review?.handoff && <TestsBadge status={s.review.handoff.testStatus} />}
              {s.review?.verdict && (
                <>
                  <VerdictBadge verdict={s.review.verdict.verdict} />
                  {s.review.verdict.findings.length > 0 && (
                    <span className="muted">{t("workbench.deskFindings", { count: s.review.verdict.findings.length })}</span>
                  )}
                </>
              )}
            </li>
          ))}
        </ul>
      )}
    </>
  );
}
