import { Suspense, useId, useState } from "react";
import { canChat } from "../projectChat/panel";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import { useTalkScreen } from "./useTalkScreen";
import { TaskArtifactsPanel } from "../artifacts/ArtifactsPanel";
import { failureOf, refusalSaid } from "../tasks/failure";
import { TaskTrackerActionsPanel } from "../trackeractions/TrackerActionsPanel";
import { TaskAutonomy } from "../autonomy/TaskAutonomy";
import { taskChatHash } from "../telegram/webapp";
import { isApiError } from "../../api/client";
import { ChunkErrorBoundary } from "../../app/ChunkErrorBoundary";
import { page } from "../../app/page";
import type { Approval, TaskDetail, Project } from "../../api/types";
import { AgentTimeValue, CalendarValue } from "../tasks/badges";
import { Button, buttonClass } from "../../ui/Button";
import { plainText } from "../planDiscussion/plainText";
import { ErrorState, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { errorMessage, useLoadFailed, useShownData } from "../../ui/errors";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import { Tabs } from "../../ui/Tabs";
import { subject } from "../approvals/ApprovalDecision";
import { useApproval } from "../approvals/api";
import { OpenDecisions, useFirstDecisionsRead } from "../decisions/AgentDecisions";
import { decideHash, placeId, useFeedPlace } from "../taskFeed/places";
import { talkPath } from "../taskFeed/talkPath";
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
import { DeskPullRequests } from "../tasks/DeskPullRequests";
import { TaskHeader } from "../tasks/TaskHeader";
import { TaskRelations } from "../tasks/TaskRelations";
import { useTaskLinks } from "../tasks/useTaskLinks";
import { useCappedWait } from "../../ui/useCappedWait";
import "./taskDesk.css";

const RunnerStatusCard = page(() => import("../../app/RunnerStatusCard"), "RunnerStatusCard");
// KIN-564: the steps with attempts and logs load when the desk shows them (the bundle budget).
const StepFeed = page(() => import("../tasks/StepFeed"), "StepFeed");
const UsageLine = page(() => import("../tasks/AttemptRow"), "UsageValue");

/**
 * A task in the workbench's centre (KIN-393; KIN-563; owner 15.12.2026: "I don't need to look at code"): a compact
 * header that says the state, what is needed from the person and what happens next; then tabs: one feed of the steps
 * and what else is known about the task. The chat stands beside it (KIN-435). Code, logs and test output are folded and drawn only when opened.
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
  const oldTab = new URLSearchParams(search).get("tab") === "chat";
  const back = { to: "/tasks", label: t("tasks.back") };
  // A chat link (Telegram's "open the chat", #chat; the former chat tab, ?tab=chat) leads to the task's one chat: the
  // right panel, or its own screen without one.
  if (talkScreen ? hash === taskChatHash || oldTab : oldTab) return <Navigate to={talkPath(id, talkScreen)} replace />;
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
  return <Desk key={q.data.task.id} d={q.data} isOwner={isOwner} talkScreen={talkScreen} />;
}

/** `talkScreen`: no right panel (a phone, the Mini App), so the talk is a screen of its own, one link away. */
function Desk({ d, isOwner, talkScreen }: { d: TaskDetail; isOwner: boolean; talkScreen: boolean }) {
  const { t } = useTranslation();
  const task = d.task;
  const projects = useProjects();
  const approvals = useTaskApprovals(task.id, d.canManage);
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const readingDecisions = useFirstDecisionsRead(d);
  // A task with nothing to show as steps yet opens on what it was asked to do. Chosen once: a poll that brings the plan
  // does not take the open tab away.
  const [first] = useState(() => (d.revision || d.execution ? "steps" : "about"));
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
  // KIN-690: the links stand above the tabs: they come with the page, unless their read is slow.
  const links = useTaskLinks(task);
  const readingLinks = useCappedWait(useFirstLoad(...links.reads));
  const loading = (d.canManage && approvals.isPending) || projects.isPending || readingDecisions || readingReview || readingLinks;
  useFeedPlace(!loading);
  if (loading) return <PageSkeleton title={task.title} />;
  const projectName = projects.data?.find((p) => p.id === task.projectId)?.name ?? task.projectId;
  // The decision stands below as the page's one primary action: the header offers no approval at all, so it cannot
  // point at another request than the one on the screen.
  const others: Approval[] | undefined = decision ? requests?.filter((a) => a.state !== "pending") : requests;
  const unknown = d.canManage && approvals.isError && !requests;
  const card = review && (!decision || !review.canDecide || review.approvalId === decision.id) ? review : undefined;
  const decisionBlock = card ? <MergeReview taskId={task.id} card={card} level={2} />
    : decision && (mayMerge && chat.isPending ? <Skeleton variant="card" /> : <Decision a={decision} />);
  // KIN-563: one feed of the steps and what else is known about the task: tabs right under the header.
  const asked = params.get("tab");
  const tab = asked === "steps" || asked === "about" ? asked : first;
  const select = (id: string) => {
    const next = new URLSearchParams(params);
    next.set("tab", id);
    void navigate({ search: `?${next.toString()}` }, { replace: true, preventScrollReset: true });
  };
  const prs = (d.pullRequests ?? []).filter((p) => p.current !== false);
  // What the header says about a stopped task, unless the decision stands in its place.
  const failure = decisionBlock ? undefined : failureOf(d, holds ?? []);
  const refused = refusalSaid(d, failure)?.pr;
  // What the merge card says about a pull request and the steps behind it is not said a second time.
  const carded = new Set(card?.pulls.map((p) => `${p.repository}#${p.number}`));
  const onCard = new Set((d.execution?.steps ?? []).filter((s) => prs.some((p) => carded.has(`${p.repository}#${p.number}`) && p.branch.endsWith(`--${s.id}`))).map((s) => s.id));
  return (
    <div className="stack wb-desk">
      <TaskHeader d={d} projectName={projectName} approvals={others} blockers={holds} isOwner={isOwner} plain
        first={
          <>
            <OpenDecisions d={d} />
            {!card && !(mayMerge && chat.isPending) && <ReviewLeftover taskId={task.id} level={2} />}
            <TaskAutonomy taskId={task.id} state={task.state} part="notice" />
          </>
        }
        decision={decisionBlock && <div id={placeId(decideHash)} tabIndex={-1}>{decisionBlock}</div>}
        summary={
          <>
            {unknown && (
              <ErrorState title={t("taskPage.waitUnknown")} message={errorMessage(t, approvals.error)} onRetry={() => void approvals.refetch()} />
            )}
            <DeskPullRequests d={d} prs={prs} carded={carded} refused={refused} />
            <ChatWays own={talkScreen ? talkPath(task.id, true) : undefined} project={projects.data?.find((p) => p.id === task.projectId)}
              any={!!projects.data?.some(canChat)} />
            <TaskRelations projectId={task.projectId} links={links} />
          </>
        } />
      <Tabs
        label={t("workbench.deskTabs")}
        selected={tab}
        onSelect={select}
        tabs={[
          {
            id: "steps",
            label: t("tasks.stepsTitle"),
            content: (
              <ChunkErrorBoundary>
                <Suspense fallback={<div className="wb-feed-wait"><Skeleton variant="card" /></div>}>
                  <StepFeed d={d} isOwner={isOwner} onCard={onCard} planShown={!!decision && !card} told={failure?.detail} />
                </Suspense>
              </ChunkErrorBoundary>
            ),
          },
          {
            id: "about",
            label: t("workbench.deskAbout"),
            content: <About d={d} isOwner={isOwner} />,
          },
        ]}
      />
      {/* The files the agents returned and what they did in the tracker: the right panel on a computer, the page on a
          phone (ContextPanelContent); whichever tab is chosen. */}
      <TaskTrackerActionsPanel taskId={task.id} state={task.state} />
      <TaskArtifactsPanel flat taskId={task.id} stepTitles={Object.fromEntries((d.execution?.steps ?? []).map((s) => [s.id, s.title]))} />
    </div>
  );
}

/**
 * The ways to the chats, a quiet row of links that no button competes with: the task's own (`own`, where it is a screen
 * and not the panel beside the page) and, for who has them, the chats above it (KIN-658).
 */
function ChatWays({ own, project, any }: { own?: string; project?: Project; any: boolean }) {
  const { t } = useTranslation();
  if (!any && !own) return null;
  return (
    <nav className="wb-chat-ways" aria-label={t("projectChat.level.label")}>
      {own && <Link className="tap-link" to={own}>{t("taskFeed.title")}</Link>}
      {project && canChat(project) && (
        <Link className="tap-link" to={`/projects/${encodeURIComponent(project.id)}/chat`}>{t("projectChat.level.project")}</Link>
      )}
      {any && <Link className="tap-link" to="/" state={{ view: "chat" }}>{t("projectChat.level.main")}</Link>}
    </nav>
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
        <dt>{t("tasks.exactState")}</dt>
        <dd>{t(`tasks.state_${task.state}`)}</dd>
        {d.startedBy && (
          <>
            <dt>{t(d.planning ? "taskPage.startedBy" : "taskPage.createdBy")}</dt>
            <dd>{d.startedBy}</dd>
          </>
        )}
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
        <dt>{t("tasks.agentTime")}</dt>
        <dd><AgentTimeValue ms={d.time.agentMs} status={d.time.agentStatus} /></dd>
        <dt>{t("tasks.calendar")}</dt>
        <dd><CalendarValue time={d.time} /></dd>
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
