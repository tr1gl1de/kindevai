import { useId, useRef, useState, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api } from "../../api/client";
import type { TaskDetail, ToolCalls } from "../../api/types";
import { Composer } from "../../ui/Composer";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { RelativeTime } from "../../ui/RelativeTime";
import { ChatWelcome, MessageList, type ChatMessage } from "../../ui/MessageList";
import { Skeleton } from "../../ui/Skeleton";
import { useCappedWait } from "../../ui/useCappedWait";
import { DiscussionPanel } from "../planDiscussion/DiscussionPanel";
import { limitHit, useDiscussion } from "../planDiscussion/api";
import { plainText } from "../planDiscussion/plainText";
import { OpenDecisions, useDecisionLines, useFirstDecisionsRead } from "../decisions/AgentDecisions";
import { keys as taskKeys, path as taskPath, useTask } from "../tasks/queries";
import { AttemptThinking } from "../thinking/ThinkingBlock";
import { AttemptToolCalls } from "../thinking/AttemptTools";
import { ToolCallList } from "../../ui/ToolCalls";
import { DraftNotice } from "../request/DraftNotice";
import { useDraft, type ChatDraft } from "../request/useDraft";
import { useUnsent } from "../request/useUnsent";
import { notesKey, readNotes, useAgentNotes, usePostAgentNote, type AgentNotes } from "./notesApi";

const WORKING = ["RUNNING", "VERIFYING", "BLOCKED"];

/**
 * The conversation with the agent about one task (KIN-394; owner, 15.12.2026: "a dialogue about the task in a chat with
 * the AI agent"): the plan chat while the plan may change; while the agent works, what it thinks now (KIN-371) and the
 * messages to it, each saying when the agent reads or read it (KIN-398). Knows nothing of where it stands: the right
 * panel on a computer, a screen of its own on a phone (KIN-395). The agent's and the people's words are text only.
 */
export function TaskTalk({ taskId, userId, heading = true }: { taskId: string; userId: string; heading?: boolean }) {
  const { t } = useTranslation();
  const q = useTask(taskId);
  const failed = useLoadFailed(q);
  const titleId = useId();
  // As a screen of its own the page's heading names it already: no second one.
  return (
    <section className={heading ? "stack wb-talk" : "stack wb-talk wb-talk-screen"} {...(heading ? { "aria-labelledby": titleId } : { "aria-label": t("workbench.talkTitle") })}>
      {heading && <h2 id={titleId}>{t("workbench.talkTitle")}</h2>}
      {q.isPending ? (
        <Skeleton variant="card" />
      ) : failed || !q.data ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Talk d={q.data} userId={userId} />
      )}
    </section>
  );
}

function Talk({ d, userId }: { d: TaskDetail; userId: string }) {
  const { t } = useTranslation();
  // While the plan may change the talk is the plan chat, with its own history and field.
  const planOpen = d.task.state === "READY" || d.task.state === "AWAITING_APPROVAL";
  // KIN-569: the cards and the chat under them come in together, so neither pushes the other down.
  const readingDecisions = useFirstDecisionsRead(d);
  const planChat = useDiscussion(d.task.id, planOpen && !!d.revision);
  // KIN-604: the plan chat has been on screen: the history that takes its place when the work starts holds nothing back.
  const [planShown, setPlanShown] = useState(false);
  const holdPlan = useCappedWait(planOpen && !!d.revision && (readingDecisions || (planChat.isPending && planChat.errorUpdateCount === 0)));
  if (planOpen && d.revision) {
    // Only the first read is waited for: a failed one is pending again when the panel below reads it, and waiting for
    // that would take the panel away, which reads again, without end. The panel shows the failure and its Retry.
    if (holdPlan) return <Skeleton variant="card" />;
    if (!planShown) setPlanShown(true);
    return (
      <>
        {/* KIN-569: the planner's options are cards to answer, above the chat they were asked in. */}
        <OpenDecisions d={d} />
        <DiscussionPanel taskId={d.task.id} currentRevision={d.task.planRevision} canManage={d.canManage} level={3} plain />
      </>
    );
  }
  if (!d.revision && !WORKING.includes(d.task.state)) return <p className="muted">{t("workbench.talkNoPlan")}</p>;
  return <History d={d} userId={userId} shownBefore={planShown} />;
}

interface Said {
  key: string;
  /** KIN-497: the tool calls of the turn that wrote a plan chat answer. */
  tools?: ToolCalls;
  at: string;
  who: "you" | "someone" | "agent";
  /** What the agent's line is: an answer in the plan chat or a step's report. */
  label?: string;
  text: string;
  foot?: string;
}

/**
 * Everything said about the task once the plan is fixed (KIN-399), oldest first: the plan chat, the messages to the agent
 * with when it read them, and each step's report as the agent's own line; what the agent thinks now while it works; the
 * field to write to it. KIN-430: on the shared chat parts (KIN-429), as the task chat and the plan chat — the list
 * scrolls inside the column, the composer at its bottom (Enter sends). People's and agents' words are text only.
 */
function History({ d, userId, shownBefore }: { d: TaskDetail; userId: string; shownBefore: boolean }) {
  const { t } = useTranslation();
  const working = WORKING.includes(d.task.state);
  const chat = useDiscussion(d.task.id, !!d.revision);
  const notes = useAgentNotes(d.task.id, working);
  const running = (d.execution?.steps ?? []).flatMap((s) => {
    const a = s.attempts.at(-1);
    return a && a.state === "RUNNING" ? [{ s, a }] : [];
  });
  const said: Said[] = [];
  const hidden = t("planDiscussion.codeLeftOut");
  for (const m of chat.data?.messages ?? []) {
    if (m.role === "system") continue;
    said.push(m.role === "user"
      ? { key: `chat-${m.id}`, at: m.createdAt, who: m.author === userId ? "you" : "someone", text: m.text, foot: t("workbench.talkAboutPlan") }
      : { key: `chat-${m.id}`, at: m.createdAt, who: "agent", label: t("workbench.talkAnswer"), text: m.text, tools: m.tools });
  }
  for (const n of notes.data?.notes ?? []) {
    said.push({ key: `note-${n.id}`, at: n.createdAt, who: n.author === userId ? "you" : "someone", text: n.text,
      foot: !n.read ? t("workbench.noteNext") : n.read.attempt === 0 ? t("workbench.noteReading", { step: n.read.stepTitle })
        : t("workbench.noteRead", { step: n.read.stepTitle, n: n.read.attempt }) });
  }
  for (const s of d.execution?.steps ?? []) {
    const done = [...s.attempts].reverse().find((a) => a.state === "SUCCEEDED" && a.role !== "reviewer" && a.role !== "publisher");
    if (s.report && done) said.push({ key: `report-${s.id}`, at: done.finishedAt ?? done.startedAt, who: "agent", label: t("workbench.talkStepDone", { step: s.title }), text: s.report });
  }
  // Every line without code (owner, 15.12.2026), in time order; a line without a time goes first, ties keep their order.
  // KIN-481: the agent's decision requests stand among them by time, each a card to answer or what became of it.
  const decisions = useDecisionLines(d, userId);
  // KIN-604: neither read has answered for good: nothing has come and nothing has failed (retrying, or offline).
  const unreadChat = !!d.revision && chat.data === undefined && !chat.isError;
  const unreadNotes = notes.data === undefined && !notes.isError;
  // One placeholder for the first reads, so nothing is put above or below what is already on screen. Not for long, and
  // only once: after it the cards, the running turn and the field stand, with a placeholder for what is still to come.
  const holding = useCappedWait(!shownBefore && ((unreadChat && chat.errorUpdateCount === 0) || (unreadNotes && notes.errorUpdateCount === 0)));
  const [drawn, setDrawn] = useState(shownBefore);
  if (!holding && !drawn) setDrawn(true);
  const chatFailed = useLoadFailed(chat);
  const notesFailed = useLoadFailed(notes);
  const shown: ChatMessage[] = said
    .map((x, i) => ({ ...x, text: plainText(x.text, hidden), i, ms: Date.parse(x.at) || 0 }))
    .filter((x) => x.text !== "")
    .map((x) => {
      const name = x.who === "agent" ? undefined : x.who === "you" ? t("workbench.noteYou") : t("workbench.noteSomeone");
      return { ms: x.ms, i: x.i, message: ({
        id: x.key,
        author: x.who === "agent" ? "agent" : "user",
        authorName: name,
        text: x.text,
        meta: <span>{x.label ?? name} · <RelativeTime iso={x.at} /></span>,
        // Words without code are text, never Markdown.
        body: x.who === "agent" ? <p className="wb-note-text">{x.text}</p> : undefined,
        activity: x.tools && <ToolCallList tools={x.tools} />,
        under: x.foot && <p className="small muted">{x.foot}</p>,
      } satisfies ChatMessage) as ChatMessage };
    })
    .concat(decisions.lines.map((x, i) => ({ ...x, i: said.length + i })))
    .sort((x, y) => x.ms - y.ms || x.i - y.i)
    .map((x) => x.message);
  const nothingSaid = shown.length === 0;
  // The agent's current turn: what it works on and what it thinks, together, as the last line of the talk.
  for (const { s, a } of running) {
    shown.push({
      id: `turn-${s.id}/${a.fence}`,
      author: "agent",
      text: t("workbench.talkWorkingOn", { step: s.title }),
      body: <p>{t("workbench.talkWorkingOn", { step: s.title })}</p>,
      streaming: true,
      activity: (
        <>
          <AttemptThinking taskId={d.task.id} stepId={s.id} fence={a.fence} agent={a.agent} live />
          <AttemptToolCalls taskId={d.task.id} stepId={s.id} fence={a.fence} live />
        </>
      ),
    });
  }
  const place = `${userId}/chat/note/${d.task.id}`;
  const draft = useDraft(place);
  const box = useRef<HTMLTextAreaElement>(null);
  const say = (err: unknown) => {
    const limit = limitHit(err);
    return limit ? t(`planDiscussion.limits.${limit.code}`, { limit: limit.limit, minutes: Math.max(1, Math.ceil(limit.retryAfterSec / 60)) })
      : errorMessage(t, err);
  };
  const unsent = useUnsent(place, draft, box, say);
  // What waited to go into the plan chat when the work began: it was not sent, and its words can still go to the agent.
  const plan = useUnsent(`${userId}/chat/plan/${d.task.id}`, draft, box, say);
  if (plan.line) shown.push({ ...plan.line, id: "unsent-plan" });
  if (unsent.line) shown.push(unsent.line);
  if (holding && !drawn) return <Skeleton variant="card" />;
  const unread = unreadChat || unreadNotes;
  const failed = chatFailed ? chat : notesFailed ? notes : undefined;
  return (
    <div className="chat-column wb-talk-chat">
      {nothingSaid && !unsent.line && !plan.line && !unread && !failed && <ChatWelcome title={working ? t("workbench.talkWelcome") : undefined} text={t(working ? "workbench.talkEmptyWorking" : "workbench.talkEmptyDone")} />}
      {shown.length > 0 && <MessageList label={t("workbench.talkHistory")} messages={shown} />}
      {unread && <Skeleton />}
      {failed && <ErrorState message={errorMessage(t, failed.error)} onRetry={() => void failed.refetch()} />}
      {decisions.around}
      {plan.status}
      {notes.data?.canWrite && <NoteComposer taskId={d.task.id} userId={userId} max={notes.data.maxMessageChars} draft={draft} unsent={unsent} box={box} />}
    </div>
  );
}

/** What works on the task now, which a message to the agent is written for: the plan, the run and its attempts. */
const runOf = (d: TaskDetail | undefined) =>
  d && JSON.stringify([WORKING.includes(d.task.state), d.task.planRevision, d.execution?.id,
    (d.execution?.steps ?? []).flatMap((s) => (s.attempts.at(-1)?.state === "RUNNING" ? [s.id, s.attempts.at(-1)!.fence] : []))]);

/** The field to write to the agent while it works: it reads the message at the start of its next attempt (KIN-398). */
function NoteComposer({ taskId, userId, max, draft, unsent, box }: {
  taskId: string;
  userId: string;
  max: number;
  draft: ChatDraft;
  unsent: ReturnType<typeof useUnsent>;
  box: RefObject<HTMLTextAreaElement | null>;
}) {
  const { t } = useTranslation();
  const post = usePostAgentNote();
  const qc = useQueryClient();
  const { text, setText } = draft;
  const [failed, setFailed] = useState<string | undefined>();
  const send = (value: string) => {
    const wrong = !value ? t("workbench.noteEmpty") : [...value].length > max ? t("workbench.noteTooLong", { max }) : undefined; // characters, as the server counts
    setFailed(wrong);
    if (wrong) {
      box.current?.focus();
      return;
    }
    // The promise, not the callbacks of mutate(): those are dropped when the field is taken down while the words are out.
    unsent.send(value, {
      post: (requestKey, signal) => post.mutateAsync({ taskId, text: value, requestKey, signal }),
      // The next attempt reads it: if another one works by now, the words may be about something that is over.
      mark: () => {
        const run = runOf(qc.getQueryData<TaskDetail>(taskKeys.one(taskId)));
        const seen = new Set(qc.getQueryData<AgentNotes>(notesKey(taskId))?.notes.map((n) => n.id));
        return async (tried) => {
          if (runOf(await api<TaskDetail>("GET", taskPath(taskId))) === run) return true;
          // Arrived already: sending it again gives that one back.
          return tried && (await readNotes(taskId)).notes.some((n) => !seen.has(n.id) && n.author === userId && n.text === value);
        };
      },
    }).catch((err: unknown) => setFailed(unsent.say(err)));
  };
  return (
    <>
      <FormAlert message={failed} />
      {unsent.status}
      <DraftNotice draft={draft} onDiscard={() => box.current?.focus()} />
      <Composer ref={box} label={t("workbench.noteLabel")} placeholder={t("workbench.notePlaceholder")} hint={t("workbench.noteHint", { max })} value={text} onChange={setText}
        onSend={send} sending={unsent.sending} sendEmpty quiet />
    </>
  );
}
