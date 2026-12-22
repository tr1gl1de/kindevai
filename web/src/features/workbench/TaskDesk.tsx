import { Suspense, useContext, useEffect, useId, useRef } from "react";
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
import { chatIcon, infoIcon, stepsIcon } from "../../ui/icons";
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
import { useTask, useTaskApprovals } from "../tasks/api";
import { decidable } from "../tasks/taskActivity";
import { TaskHeader } from "../tasks/TaskHeader";
import { mergeRefusalOf } from "../tasks/mergeRefusal";
import { PrBadges } from "../tasks/workBadges";

const RunnerStatusCard = page(() => import("../../app/RunnerStatusCard"), "RunnerStatusCard");
// KIN-421: the task chat loads when its tab is first chosen.
// KIN-564: the steps with attempts and logs load when the desk shows them (the bundle budget).
const StepFeed = page(() => import("../tasks/StepFeed"), "StepFeed");
const UsageLine = page(() => import("../tasks/AttemptRow"), "UsageValue");
const TaskChat = page(() => import("../taskChat/TaskChat"), "TaskChat");

/**
 * A task in the workbench's centre (KIN-393; KIN-563; owner 15.12.2026: "I don't need to look at code"): a compact
 * header that says the state, what is needed from the person and what happens next; then tabs: one feed of the steps,
 * what else is known about the task, and the chat. Code, logs and test output are folded and drawn only when opened.
 * The classic page stays at the same address for a browser that chose the classic frame.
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
  // KIN-563: one feed of the steps, what else is known about the task, and the chat: tabs right under the header.
  const asked = params.get("tab");
  // A task with nothing to show as steps yet opens on what it was asked to do.
  const first = d.revision || d.execution ? "steps" : "about";
  const tab = asked === "chat" || asked === "steps" || asked === "about" ? asked : first;
  const select = (id: string) => {
    const next = new URLSearchParams(params);
    if (id === first) next.delete("tab");
    else next.set("tab", id);
    const search = next.toString();
    void navigate({ search: search ? `?${search}` : "" }, { replace: true, preventScrollReset: true });
  };
  const prs = (d.pullRequests ?? []).filter((p) => p.current !== false);
  // What the merge card says about a pull request and the steps behind it is not said a second time.
  const carded = new Set(card?.pulls.map((p) => `${p.repository}#${p.number}`));
  const onCard = new Set((d.execution?.steps ?? []).filter((s) => prs.some((p) => carded.has(`${p.repository}#${p.number}`) && p.branch.endsWith(`--${s.id}`))).map((s) => s.id));
  const chatTab = {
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
  };
  return (
    <div className="stack wb-desk">
      <TaskHeader d={d} projectName={projectName} approvals={others} blockers={holds} isOwner={isOwner} plain
        first={
          <>
            <OpenDecisions d={d} quiet={talkSays} />
            {!card && <ReviewLeftover taskId={task.id} level={2} />}
            <TaskAutonomy taskId={task.id} state={task.state} part="notice" />
          </>
        }
        decision={decisionBlock}
        summary={
          <>
            {unknown && (
              <ErrorState title={t("taskPage.waitUnknown")} message={errorMessage(t, approvals.error)} onRetry={() => void approvals.refetch()} />
            )}
            {talkScreen && (
              <p className="row">
                <Link to={`/tasks/${encodeURIComponent(task.id)}/talk`} className={buttonClass("secondary")}>{t("workbench.talkOpen")}</Link>
                <Link to={`/tasks/${encodeURIComponent(task.id)}/chat`} className={buttonClass("secondary")}>{t("workbench.chatOpen")}</Link>
              </p>
            )}
            <PullRequests d={d} prs={prs} carded={carded} />
          </>
        } />
      {/* KIN-428: no right panel (a phone, the Mini App): the chat is a screen of its own, not a tab. */}
      <Tabs
        label={t("workbench.deskTabs")}
        selected={tab}
        onSelect={select}
        tabs={[
          {
            id: "steps",
            label: t("tasks.stepsTitle"),
            icon: stepsIcon,
            content: (
              <ChunkErrorBoundary>
                <Suspense fallback={<Skeleton variant="card" />}>
                  <StepFeed d={d} isOwner={isOwner} onCard={onCard} planShown={!!decision && !card} />
                </Suspense>
              </ChunkErrorBoundary>
            ),
          },
          {
            id: "about",
            label: t("workbench.deskAbout"),
            icon: infoIcon,
            content: <About d={d} isOwner={isOwner} />,
          },
          ...(talkScreen ? [] : [chatTab]),
        ]}
      />
      {/* The files the agents returned and what they did in the tracker: the right panel on a computer, the page on a
          phone (ContextPanelContent); whichever tab is chosen. */}
      <TaskTrackerActionsPanel taskId={task.id} state={task.state} />
      <TaskArtifactsPanel taskId={task.id} stepTitles={Object.fromEntries((d.execution?.steps ?? []).map((s) => [s.id, s.title]))} />
    </div>
  );
}

/** What the task was asked to do, what the agent does on its own, and the dates and the machine. */
function About({ d, isOwner }: { d: TaskDetail; isOwner: boolean }) {
  const { t } = useTranslation();
  const task = d.task;
  const e = d.execution;
  return (
    <div className="stack">
      <TaskRequest d={d} />
      <TaskAutonomy taskId={task.id} state={task.state} part="rest" />
      <dl className="details">
        <dt>{t("tasks.createdAt")}</dt>
        <dd><RelativeTime iso={task.createdAt} /></dd>
        <dt>{t("tasks.updatedAt")}</dt>
        <dd><RelativeTime iso={task.updatedAt} /></dd>
        {e && (
          <>
            <dt>{t("tasks.execution")}</dt>
            <dd>{t("tasks.executionValue", { state: t(`tasks.step_${e.state}`), revision: e.planRevision })}</dd>
          </>
        )}
        {e?.usage && (
          <>
            <dt>{t("tasks.usage")}</dt>
            <dd><Suspense fallback={null}><UsageLine u={e.usage} /></Suspense></dd>
          </>
        )}
      </dl>
      {/* The machine and its CLI limits: details, not the talk (the right panel is the conversation). */}
      <ChunkErrorBoundary>
        <Suspense fallback={<Skeleton variant="card" />}>
          <RunnerStatusCard taskId={task.id} isOwner={isOwner} />
        </Suspense>
      </ChunkErrorBoundary>
    </div>
  );
}

/**
 * The change on GitHub, in words (KIN-399): each pull request as a link with its CI and merge marks, whether all of them
 * merge together; no branches, commits or GitHub's own sentences. A CI blocker's link (#ci) lands here. A pull request
 * the merge card shows is not listed again unless it has something the card does not say (KIN-563).
 */
function PullRequests({ d, prs, carded }: { d: TaskDetail; prs: PullRequest[]; carded: ReadonlySet<string> }) {
  const { t } = useTranslation();
  const heading = useRef<HTMLHeadingElement>(null);
  const toCI = useLocation().hash === taskCIHash && prs.length > 0;
  const rows = prs.filter((p) => !carded.has(`${p.repository}#${p.number}`) || p.merge || p.mergeWaitsForOthers || toCI);
  useEffect(() => {
    if (!toCI) return;
    heading.current?.scrollIntoView?.({ block: "start" });
    heading.current?.focus({ preventScroll: true });
  }, [toCI]);
  // KIN-528: a refused merge is told above with its own link to GitHub: the row keeps only what that does not say.
  const refused = mergeRefusalOf(d)?.pr;
  // The status line already says which round of fixes runs (KIN-277).
  const fixing = d.task.state === "RUNNING" || d.task.state === "VERIFYING" ? prs.find((p) => p.state === "open" && p.ci === "failed") : undefined;
  if (rows.length === 0) return null;
  return (
    <section id={taskCIHash.slice(1)} aria-labelledby="desk-prs" className="desk-prs">
      <h2 id="desk-prs" ref={heading} tabIndex={-1}>{t("tasks.prsTitle")}</h2>
      <MergeTogether prs={prs} />
      <ul className="plain-list">
        {rows.map((p) => {
          const told = !!refused?.url && refused.repository === p.repository && refused.branch === p.branch;
          const name = t("tasks.prLink", { repository: p.repository, n: p.number ?? 0 });
          return (
            <li key={`${p.repository} ${p.branch}`} className="row">
              {p.url && p.number && !told ? <ExternalLink href={p.url} className="touch-link">{name}</ExternalLink>
                : <strong>{p.number ? name : p.repository}</strong>}
              <PrBadges p={told ? { ...p, merge: undefined } : p} />
              {p.state === "open" && (p.ciRound ?? 0) > 0 && p !== fixing && <span className="muted">{t("tasks.ciRound", { n: p.ciRound ?? 0, max: p.ciMaxRounds ?? 0 })}</span>}
              {p.mergeWaitsForOthers && <span className="muted">{t("tasks.mergeWaitsForOthers")}</span>}
            </li>
          );
        })}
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
