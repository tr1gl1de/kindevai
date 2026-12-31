import type { ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { AgentDecision, Blocker, DiscussionMessage, TaskChatMessage, TaskChatTurn, TaskDetail } from "../../api/types";
import { ActivityFold } from "../../ui/ActivityFold";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { formatDuration } from "../../ui/format";
import { Icon, type IconNode } from "../../ui/Icon";
import { decisionsIcon, errorIcon, infoIcon, mergedIcon, planIcon, pullRequestIcon, successIcon, warningIcon } from "../../ui/icons";
import { numberFormat } from "../../ui/intl";
import { MessageActions } from "../../ui/MessageActions";
import type { ChatMessage } from "../../ui/MessageList";
import { RelativeTime } from "../../ui/RelativeTime";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { ToolCallList } from "../../ui/ToolCalls";
import { MessageArtifacts } from "../artifacts/ArtifactsPanel";
import { blockerAction } from "../blockers/BlockerItem";
import { whoIs } from "../blockers/who";
import { optionLabel } from "../decisions/AgentDecisions";
import { MessageAttachments } from "../planDiscussion/Attachments";
import { ConflictNotice, noticeText, RetryButton } from "../planDiscussion/DiscussionPanel";
import { plainText, short } from "../planDiscussion/plainText";
import type { LiveAnswer } from "../taskChat/api";
import { revisionPath } from "../tasks/api";
import { failureOf } from "../tasks/failure";
import { failureTodo, failureWords } from "../tasks/FailureBlock";
import { canWork } from "../tasks/taskActivity";
import { PLANNER_KEY, type FeedLine } from "./feed";
import { askHash, decideHash, holdHash, stepHash } from "./places";

export interface LineContext {
  t: TFunction;
  taskId: string;
  userId: string;
  revision: number;
  /** The reader may answer the agent's questions. */
  canAnswer: boolean;
  canDeleteFiles?: boolean;
  /** No page beside the feed tells of the agent's questions: the feed does. */
  tellsDecisions: boolean;
  /** Puts a question back into the field; only for the line it is given for. */
  onEdit: (key: string) => ((text: string) => void) | undefined;
  /** "Send again" for a question whose answer did not come; "Ask again" under an answer. */
  onRetry: (key: string) => (() => void) | undefined;
  retrying: boolean;
  /** The task stands still or waits for its checks: whether another attempt comes is not known. */
  held: boolean;
  /** The plan message that may be sent again. */
  retryable?: string;
  /** The one line that stands out: what waits for the person first (calm-ui: one noticeable thing). */
  asks?: string;
}

/** A line of the feed as a message of the shared chat list. Undefined: nothing of it is left to show. */
export function lineMessage(l: FeedLine, c: LineContext): ChatMessage | undefined {
  const { t } = c;
  const person = (author: string, iso: string, about: string, text: string): Pick<ChatMessage, "author" | "authorName" | "other" | "say" | "by"> => {
    const mine = author === c.userId;
    const name = mine ? t("chat.you") : t("taskFeed.someone");
    return {
      author: "user", authorName: name, other: !mine, by: { id: author, name, at: iso, about },
      say: mine ? undefined : t("taskFeed.saidBy", { name, text: short(text, 100) }),
    };
  };
  const code = t("planDiscussion.codeLeftOut");
  switch (l.kind) {
    case "question": {
      const edit = c.onEdit(l.key);
      return {
        ...person(l.m.author, l.m.createdAt, t("taskFeed.as_question"), l.m.text), id: l.key, text: l.m.text,
        error: l.m.turn && <TurnState turn={l.m.turn} retrying={c.retrying} onRetry={c.onRetry(l.key)} />,
        actions: edit && <MessageActions text={l.m.text} onEdit={() => edit(l.m.text)} />,
      };
    }
    case "answer":
      return {
        id: l.key, author: "agent", text: l.m.text, by: { id: agentId("chat", l.m), name: t("chat.agent"), at: l.m.createdAt },
        activity: l.m.tools ? <ToolCallList tools={l.m.tools} /> : undefined,
        actions: <><AnswerFacts m={l.m} /><MessageActions text={l.m.text} onRetry={c.onRetry(l.key)} /></>,
      };
    case "plan":
      return planMessage(l.m, l.answers, l.key, c, person, code);
    case "note": {
      const { n } = l;
      return {
        ...person(n.author, n.createdAt, t("taskFeed.as_note"), n.text), id: l.key, text: plainText(n.text, code),
        under: <p className="small muted">{!n.read ? t(c.held ? "taskFeed.noteHeld" : "workbench.noteNext") : n.read.attempt === 0 ? t("workbench.noteReading", { step: n.read.stepTitle })
          : t("workbench.noteRead", { step: n.read.stepTitle, n: n.read.attempt })}</p>,
      };
    }
    case "news": {
      const { m } = l;
      if (m.notice === "revision_created" && m.revision) {
        return event(l.key, m.createdAt, planIcon, t("planDiscussion.notices.revision_created", { revision: m.revision }),
          m.revision < c.revision ? t("planDiscussion.revisionReplaced", { n: c.revision }) : undefined,
          <Link className="tap-link" to={revisionPath(c.taskId, m.revision)}>
            {m.revision > 1 ? t("planDiscussion.diffLink", { n: m.revision - 1 }) : t("planDiscussion.planLink", { n: m.revision })}
          </Link>);
      }
      if (m.notice === "conflict_resolved" || m.notice === "conflict_stopped") {
        return { id: l.key, author: "notice", text: t("taskFeed.conflict"), say: t("taskFeed.conflict"), body: <ConflictNotice m={m} />, meta: <RelativeTime iso={m.createdAt} /> };
      }
      if (m.notice === "sdk_install_failed") return event(l.key, m.createdAt, warningIcon, noticeText(t, m), undefined, undefined, "warning");
      return event(l.key, m.createdAt, m.notice?.startsWith("merged_") ? mergedIcon : infoIcon, noticeText(t, m));
    }
    case "decision":
      return decisionMessage(l.d, l.key, c);
    case "step": {
      const { s } = l;
      // The report of a failed step is of an attempt before the failure.
      const said = s.report && !l.failed ? plainText(s.report, code) : "";
      const page = <Link className="tap-link" to={{ pathname: `/tasks/${encodeURIComponent(c.taskId)}`, search: "?tab=steps", hash: stepHash(s.id) }}>{t("taskFeed.toStep")}</Link>;
      return event(l.key, new Date(l.ms).toISOString(), l.failed ? errorIcon : successIcon,
        t(l.failed ? "taskFeed.stepFailed" : "workbench.talkStepDone", { step: s.title }), said && short(said), page, l.failed ? "danger" : undefined);
    }
    case "merged":
      return event(l.key, l.pr.updatedAt, mergedIcon, t("taskFeed.merged", { repository: l.pr.repository, n: l.pr.number ?? 0, base: l.pr.base || "dev" }));
    case "waits":
      return event(l.key, new Date(l.ms).toISOString(), l.what === "merge" ? pullRequestIcon : planIcon,
        l.what === "merge" ? t("taskFeed.mergeWaits") : t("taskFeed.planWaits", { n: l.revision }), undefined,
        <Link className="tap-link" to={`/tasks/${encodeURIComponent(c.taskId)}${decideHash}`}>{t("taskFeed.toDecision")}</Link>, "warning", false, c.asks === l.key);
  }
}

/**
 * Why the task stands still (KIN-583, KIN-528), under everything else: what happened, what to do or who does it, and the way
 * to where that is done. `silent`: the page beside the chat says it aloud. The button itself stays on the page. Words only from the server's codes: no text of a CLI or of GitHub.
 */
export function holdMessage(t: TFunction, d: TaskDetail, blockers: Blocker[] | undefined, silent: boolean, asks: boolean): ChatMessage | undefined {
  const failure = failureOf(d, blockers ?? []);
  if (!failure || failure.cause?.kind === "decision") return undefined; // the question has a line of its own
  const { cause } = failure;
  const { happened, words } = failureWords(t, d, failure, !!blockers);
  const todo = cause && !cause.actionable && cause.who.kind !== "system" ? `${t("blockers.who")}: ${whoIs(t, cause.who)}`
    : !cause && !canWork(d) ? `${t("blockers.who")}: ${t("blockers.whoIs_task_worker")}`
    : words ? words.todo : cause ? failureTodo(t, cause)
    : t(d.task.state === "FAILED" ? "failure.advise_failed" : "failure.advise_blocked");
  const page = `/tasks/${encodeURIComponent(d.task.id)}`;
  // What is settled on the task's page is settled at its reason: that is where the button stands.
  const elsewhere = cause && !/^\/tasks\//.test(cause.where.href) ? cause : undefined;
  // Waiting is asked of the person only when they can act; a stop the system or somebody else ends is a quiet line.
  const theirs = cause ? cause.actionable : canWork(d);
  // One line for one stop: its cause may become known better, and that is not another piece of news.
  return event(`hold-${d.task.state}-${d.task.blockReason ?? ""}`, cause?.since ?? d.task.updatedAt, warningIcon, happened, todo,
    <Link className="tap-link" to={elsewhere ? elsewhere.where.href : page + holdHash}>{elsewhere ? blockerAction(t, elsewhere) : t("taskFeed.toHold")}</Link>, theirs ? "warning" : undefined, silent, asks && theirs);
}

/** What happened, in a line: a mark, the words, the way to where it stands on the page. `waits`: it asks for the person. */
function event(id: string, iso: string, icon: IconNode, words: string, detail?: string, link?: ReactNode, tone?: "danger" | "warning", silent = false, waits = false): ChatMessage {
  return {
    id,
    author: "notice",
    text: words,
    say: silent ? undefined : words,
    body: (
      <div className="chat-notice feed-event" data-waits={waits || undefined} data-failed={tone === "danger" || undefined}>
        <Icon of={icon} size={16} className={`chat-notice-icon${tone ? ` chat-notice-${tone}` : ""}`} />
        <div className="chat-notice-body">
          <p className="chat-notice-head">{words}</p>
          {detail && <p className="chat-notice-detail">{detail}</p>}
          <p className="row small muted feed-event-meta">{link}<RelativeTime iso={iso} /></p>
        </div>
      </div>
    ),
  };
}

/** Which agent spoke: all are "Agent" by name. */
const agentId = (role: "chat" | "plan", m: { agent?: string; model?: string }) => [role, m.agent, m.model].join("/");

function planMessage(m: DiscussionMessage, answers: AgentDecision | undefined, id: string, c: LineContext,
  person: (author: string, iso: string, about: string, text: string) => Pick<ChatMessage, "author" | "authorName" | "other" | "say" | "by">, code: string): ChatMessage | undefined {
  const { t } = c;
  const files = (m.attachments?.length ?? 0) + (m.artifacts?.length ?? 0) > 0 && (
    <>
      {m.attachments && m.attachments.length > 0 && <MessageAttachments taskId={c.taskId} files={m.attachments} canDelete={c.canDeleteFiles} />}
      {m.artifacts && m.artifacts.length > 0 && <MessageArtifacts taskId={c.taskId} files={m.artifacts} />}
    </>
  );
  const words = answers ? (answers.answerText || optionLabel(t, answers, answers.answer ?? "")) : plainText(m.text, code);
  if (m.role === "assistant") {
    return {
      id, author: "agent", text: words, by: { id: agentId("plan", m), name: t("chat.agent"), at: m.createdAt, about: t("taskFeed.aboutPlan", { n: m.planRevision }) },
      activity: m.tools && <ToolCallList tools={m.tools} />,
      body: <p className="chat-plain-text">{words}</p>, under: files || undefined,
      actions: words ? <MessageActions text={m.text} /> : undefined,
    };
  }
  const edit = answers ? undefined : c.onEdit(id);
  return {
    ...person(m.author, m.createdAt, answers ? t("taskFeed.as_answer") : t("taskFeed.aboutPlan", { n: m.planRevision }), words), id, text: words,
    body: answers && <><span className="task-feed-asked muted small">{short(answers.question)}</span>{words}</>,
    under: files || undefined,
    error: m.status === "CANCELLED" ? <p className="muted small">{t("planDiscussion.cancelled")}</p> : m.status === "FAILED" ? (
      <>
        <p>{t("taskChat.failed")}</p>
        {m.reason && <TechnicalDetails>{m.reason}</TechnicalDetails>}
        {c.retryable === m.id && <RetryButton taskId={c.taskId} id={m.id} />}
      </>
    ) : undefined,
    actions: edit && m.text ? <MessageActions text={m.text} onEdit={() => edit(m.text)} /> : undefined,
  };
}

/** An agent's question: while it waits, a line that leads to its form on the page; then what became of it. */
function decisionMessage(d: AgentDecision, id: string, c: LineContext): ChatMessage {
  const { t } = c;
  const question = short(d.question);
  const silent = !c.tellsDecisions;
  if (d.state === "open") {
    return event(id, d.createdAt, decisionsIcon, t(d.kind === "confirm" ? "decisions.headingConfirm" : "decisions.heading"), question,
      <Link className="tap-link" to={`/tasks/${encodeURIComponent(c.taskId)}${askHash(d.id)}`}>{t(c.canAnswer ? "taskFeed.toAnswer" : "taskFeed.toQuestion")}</Link>, "warning", silent, c.asks === id);
  }
  const planner = d.stepKey === PLANNER_KEY;
  const words = d.state === "answered"
    ? t(d.answeredBy === c.userId ? "taskFeed.answeredByYou" : "taskFeed.answeredBySomeone", { answer: short(d.answerText || optionLabel(t, d, d.answer ?? "")) })
    : d.state === "expired" ? t(planner ? "decisions.expiredPlanner" : "decisions.expired")
    : planner ? t("decisions.cancelledPlanner") : t(d.reason === "runner_lost" ? "decisions.cancelledRunnerLost" : "decisions.cancelled");
  return event(id, d.closedAt ?? d.createdAt, decisionsIcon, words, question, undefined, undefined, silent);
}

/** The answer being written: what came so far, the thinking and the tool calls (KIN-497) folded over it. */
export function liveMessage(t: TFunction, turn: TaskChatTurn, live: LiveAnswer | undefined, stop: ReactNode, waits?: { words: string; detail?: string }): ChatMessage {
  const id = `live-${turn.id}-${turn.number}`;
  if (turn.state === "QUEUED") {
    const words = waits?.words ?? t("taskChat.queued");
    return {
      id, author: "agent", text: words, status: words, streaming: true,
      body: <p className="muted small">{words}</p>,
      under: waits?.detail && <Technical text={waits.detail} />, actions: stop,
    };
  }
  const thinking = live?.thinkingOn && live.thinking.trim() ? live.thinking : "";
  return {
    id, author: "agent", text: live?.answer ?? "", streaming: true, actions: stop,
    activity: thinking || live?.tools ? (
      <>
        {thinking && (
          <ActivityFold title={t("taskChat.thinking")} summary={thinking.trimEnd().split("\n").at(-1) ?? ""} status={live?.thinkingActive ? "running" : undefined}>
            <p className="chat-plain-text">{thinking}</p>
          </ActivityFold>
        )}
        <ToolCallList tools={live?.tools} />
      </>
    ) : undefined,
  };
}

/** A server sentence: folded, in its own language (ux.md: codes and server sentences only as technical details). */
function Technical({ text }: { text: string }) {
  const { t } = useTranslation();
  return (
    <Disclosure variant="technical" title={t("taskChat.technical")}>
      <p className="small" lang="en">{text}</p>
    </Disclosure>
  );
}

/** Under a question: a failure with the way to send it again, or that it was stopped. */
function TurnState({ turn, retrying, onRetry }: { turn: TaskChatTurn; retrying: boolean; onRetry?: () => void }) {
  const { t } = useTranslation();
  if (turn.state === "FAILED") {
    return (
      <>
        <p>{t("taskChat.failed")}</p>
        {turn.reason && <Technical text={turn.reason} />}
        {onRetry && (
          <Button size="sm" loading={retrying} loadingText={t("taskChat.retrying")} onClick={onRetry}>{t("taskChat.retry")}</Button>
        )}
      </>
    );
  }
  if (turn.state === "CANCELLED") return <p className="muted small">{t("taskChat.cancelled")}</p>;
  return null;
}

/** Who answered, what it took and cost, and whether it started without its earlier session. */
function AnswerFacts({ m }: { m: TaskChatMessage }) {
  const { t, i18n } = useTranslation();
  // At most three facts (calm-ui): the model says which agent it was.
  const facts = [m.model || m.agent].filter(Boolean) as string[];
  if (m.workMs) facts.push(t("taskChat.took", { time: formatDuration(m.workMs, i18n.language) }));
  if (m.usage?.costUsd) {
    facts.push(numberFormat(i18n.language, { style: "currency", currency: "USD", maximumFractionDigits: 4 }).format(m.usage.costUsd));
  }
  return (
    <>
      {facts.length > 0 && <p className="muted small task-feed-facts">{facts.join(" · ")}</p>}
      {m.freshSession && <p className="muted small">{t("taskChat.freshSession")}</p>}
    </>
  );
}

