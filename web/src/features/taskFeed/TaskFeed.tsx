import { useEffect, useId, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { useMatch } from "react-router";
import type { DiscussionAttachment, TaskDetail } from "../../api/types";
import { Button } from "../../ui/Button";
import { errorMessage, useLoadFailed, useShownData } from "../../ui/errors";
import { ErrorState } from "../../ui/feedback";
import { codeFileIcon, helpIcon, stopIcon, tasksIcon } from "../../ui/icons";
import { Icon } from "../../ui/Icon";
import { ChatWelcome, MessageList, type ChatMessage } from "../../ui/MessageList";
import { Skeleton } from "../../ui/Skeleton";
import { useCappedWait } from "../../ui/useCappedWait";
import { useTaskDecisions, decisionsOff } from "../decisions/api";
import { isOpen, limitHit, useCancelMessage, useDiscussion } from "../planDiscussion/api";
import { retryableId, taskPlace, useRefreshOnNews } from "../planDiscussion/DiscussionPanel";
import { takeLeft } from "../request/textDrafts";
import { leftAt } from "../request/unsent";
import { useDraft, type ChatDraft } from "../request/useDraft";
import { useUnsent } from "../request/useUnsent";
import { useCancelTaskChat, useLiveAnswer, useRetryTaskChat, useTaskChat } from "../taskChat/api";
import { useTask, useTaskApprovals } from "../tasks/api";
import { AttemptToolCalls } from "../thinking/AttemptTools";
import { AttemptThinking } from "../thinking/ThinkingBlock";
import { movedTo, useTalk, type TalkKind } from "./api";
import { reachFurther } from "./earlier";
import { mergeFeed } from "./feed";
import { FeedComposer } from "./FeedComposer";
import { lineMessage, liveMessage } from "./lines";
import { useAgentNotes } from "./notesApi";
import { useFillView } from "./useFillView";
import "./taskFeed.css";

const WORKING = ["RUNNING", "VERIFYING", "BLOCKED"];
const LIVE = [...WORKING, "READY", "AWAITING_APPROVAL"];

/**
 * KIN-435: the one chat of a task. Everything said and done about it stands in one time order: questions and answers, the
 * plan discussion, instructions to the agent, what the agent asked, the steps, the plan's versions, the merge. One field
 * writes into it; what a message does the server decides and says before it is sent. What a person decides (an agent's
 * question, a plan, a merge) has its one form on the task's page: here a line leads to it.
 * `as`: the right panel of the workbench, a screen of its own (a phone, the Mini App), a tab of the classic page.
 * Every text of an agent is untrusted: plain, or through ui/Markdown.
 */
export function TaskFeed({ taskId, userId, as, heading = false }: { taskId: string; userId: string; as: "panel" | "screen" | "tab"; heading?: boolean }) {
  const { t } = useTranslation();
  const q = useTask(taskId);
  const failed = useLoadFailed(q);
  const titleId = useId();
  const root = useFillView<HTMLElement>(as === "screen");
  return (
    <section ref={root} className={`chat-column task-feed task-feed-${as}`} {...(heading ? { "aria-labelledby": titleId } : { "aria-label": t("taskFeed.title") })}>
      {heading && <h2 id={titleId}>{t("taskFeed.title")}</h2>}
      {q.isPending ? (
        <Skeleton variant="card" />
      ) : failed || !q.data ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Feed key={userId} d={q.data} userId={userId} />
      )}
    </section>
  );
}

/** Words begun in the fields that stood here before (KIN-580 keeps them a day), taken once into the one field. */
function useOldDrafts(userId: string, taskId: string, draft: ChatDraft) {
  const now = useRef(draft);
  useEffect(() => {
    now.current = draft;
  });
  useEffect(() => {
    if (!userId) return;
    for (const old of [`${userId}/chat/note/${taskId}`, `${userId}/chat/plan/${taskId}`]) {
      for (const place of [old, leftAt(old)]) {
        const m = takeLeft(place, true);
        if (m?.text) now.current.putBack({ ...m, sent: m.sent?.replace(/^\n/, "") }, true);
      }
    }
  }, [userId, taskId]);
}

function Feed({ d, userId }: { d: TaskDetail; userId: string }) {
  const onPage = useMatch("/tasks/:id") !== null; // the page has the forms of the agent's questions, and tells of them
  const { t } = useTranslation();
  const qc = useQueryClient();
  const taskId = d.task.id;
  const manages = !!d.canManage;
  const chatQ = useTaskChat(taskId);
  const planQ = useDiscussion(taskId, !!d.revision);
  const notesQ = useAgentNotes(taskId, WORKING.includes(d.task.state));
  const decisionsQ = useTaskDecisions(taskId, LIVE.includes(d.task.state));
  const talkQ = useTalk(d);
  // What was read before stays through a failed read; what may no longer be seen goes (KIN-574).
  const chat = useShownData(chatQ);
  const plan = useShownData(planQ);
  const notes = useShownData(notesQ);
  const decisions = useShownData(decisionsQ);
  const approvals = useShownData(useTaskApprovals(taskId, manages));
  const talk = useShownData(talkQ);
  useRefreshOnNews(taskId, plan);

  const box = useRef<HTMLTextAreaElement>(null);
  const place = taskPlace(userId || undefined, taskId);
  const draft = useDraft(place);
  useOldDrafts(userId, taskId, draft);
  const [failure, setFailure] = useState<string>();
  const [returned, setReturned] = useState<{ files: DiscussionAttachment[] }>();
  const words = (e: unknown): string => {
    const moved = movedTo(e);
    if (moved) return moved.now ? t("taskFeed.moved", { now: t(`taskFeed.becomes_${moved.now}`) }) : t("taskFeed.movedNone");
    const hit = limitHit(e);
    return hit ? t(`taskFeed.limits.${hit.code}`, { limit: hit.limit, minutes: Math.max(1, Math.ceil(hit.retryAfterSec / 60)) }) : errorMessage(t, e);
  };
  const unsent = useUnsent(place, draft, box, words, (m) => m.files?.length && setReturned({ files: m.files }));

  const active = chat?.active ?? undefined;
  const live = useLiveAnswer(taskId, active?.state === "RUNNING" ? active.id : undefined);
  const retry = useRetryTaskChat(taskId);
  const cancelChat = useCancelTaskChat(taskId);
  const cancelPlan = useCancelMessage(taskId);
  const kind = talk?.kind || undefined;

  const asking = active && chat?.messages.find((m) => m.role === "user" && m.turn?.id === active.id);
  const planning = plan?.messages.find(isOpen);
  const mayStop = (author?: string) => !!author && (author === userId || manages);
  const stopChat = asking && mayStop(asking.author) ? () => cancelChat.mutate(asking.id, { onError: (e) => setFailure(words(e)) }) : undefined;
  const stopPlan = planning && mayStop(planning.author) ? () => cancelPlan.mutate(planning.id, { onError: (e) => setFailure(words(e)) }) : undefined;
  // Stop takes Send's place where the field waits for that answer; the answer of another kind has its own.
  const stopKey = (stop: (() => void) | undefined, of: TalkKind) => (stop && kind !== of ? (
    <Button size="sm" variant="ghost" icon={<Icon of={stopIcon} size={16} />} onClick={stop}>{t("chat.stop")}</Button>
  ) : undefined);

  const { lines, earlier } = mergeFeed({ detail: d, chat, plan, notes: notes?.notes, decisions: decisions?.decisions, approvals });
  const newest = [...lines].reverse();
  const lastQuestion = newest.find((l) => l.kind === "question");
  const lastAnswer = newest.find((l) => l.kind === "answer");
  const lastPlan = newest.find((l) => l.kind === "plan" && l.m.role === "user");
  const idle = !active && !retry.isPending && !unsent.sending;
  const [asked, setAsked] = useState<{ text: string; n: number }>();
  const edit = (text: string) => {
    draft.putBack({ text });
    box.current?.focus();
  };
  const sendAgain = (id: string) => {
    if (retry.isPending) return;
    setFailure(undefined);
    retry.mutate(id, { onError: (e) => setFailure(words(e)) });
  };
  const shown: ChatMessage[] = lines.flatMap((l) => lineMessage(l, {
    t, taskId, userId, revision: d.task.planRevision, canAnswer: !!decisions?.canAnswer, canDeleteFiles: plan?.canDeleteAttachments,
    tellsDecisions: !onPage, retrying: retry.isPending, retryable: plan && retryableId(plan),
    // An edited message is a new one of the kind the field sends now: offered only where that is the same.
    onEdit: (key) => ((kind === "question" && idle && key === lastQuestion?.key) || (kind === "plan" && !plan?.inFlight && key === lastPlan?.key) ? edit : undefined),
    onRetry: (key) => {
      if (!idle || !chat?.canAsk) return undefined;
      if (l.kind === "question") return () => sendAgain(l.m.id);
      const again = l.kind === "answer" && key === lastAnswer?.key && kind === "question" ? l.to?.text : undefined;
      return again ? () => setAsked((x) => ({ text: again, n: (x?.n ?? 0) + 1 })) : undefined;
    },
  }) ?? []);
  const said = shown.length;

  if (planning) {
    const run = plan?.running;
    const waits = planning.status === "PENDING";
    shown.push({
      id: `planning-${planning.id}`, author: "agent", text: waits ? t("taskChat.queued") : "", streaming: true,
      status: waits ? t("taskChat.queued") : undefined,
      body: waits ? <p className="muted small">{t("taskChat.queued")}</p> : undefined,
      activity: run && (
        <>
          <AttemptThinking taskId={taskId} stepId={run.stepId} fence={run.fence} agent={run.agent} live />
          <AttemptToolCalls taskId={taskId} stepId={run.stepId} fence={run.fence} live />
        </>
      ),
      actions: stopKey(stopPlan, "plan"),
    });
  }
  // The agent's current turns: what they work on and what they think, together.
  for (const s of d.execution?.steps ?? []) {
    const a = s.attempts.at(-1);
    if (a?.state !== "RUNNING") continue;
    const now = t("workbench.talkWorkingOn", { step: s.title });
    shown.push({
      id: `turn-${s.id}/${a.fence}`, author: "agent", text: now, status: now, body: <p>{now}</p>, streaming: true,
      activity: (
        <>
          <AttemptThinking taskId={taskId} stepId={s.id} fence={a.fence} agent={a.agent} live />
          <AttemptToolCalls taskId={taskId} stepId={s.id} fence={a.fence} live />
        </>
      ),
    });
  }
  if (active) {
    shown.push(liveMessage(t, active, live.data, stopKey(stopChat, "question"),
      chat?.wait ? { words: t(`taskChat.wait.${chat.wait.code}`), detail: chat.wait.detail } : undefined));
  }

  // A part that could not be read is a line of its own: the others stand (AC 5).
  const sources = [
    { id: "chat", q: chatQ, data: chat, failed: t("taskFeed.failed_chat") },
    { id: "plan", q: planQ, data: plan, failed: t("taskFeed.failed_plan") },
    { id: "notes", q: notesQ, data: notes, failed: t("taskFeed.failed_notes") },
    { id: "decisions", q: decisionsQ, data: decisions, failed: t("decisions.loadFailed") },
  ];
  for (const s of sources) {
    if (!s.q.isError || s.data !== undefined || decisionsOff(s.q.error) || (s.id === "decisions" && onPage)) continue; // the page says that one
    shown.push({
      id: `failed-${s.id}`, author: "notice", text: s.failed, say: s.failed, tail: true,
      body: <p className="row muted">{s.failed} <Button size="sm" variant="secondary" onClick={() => void s.q.refetch()}>{t("app.retry")}</Button></p>,
    });
  }
  if (unsent.line) {
    const files = (unsent.waiting?.files ?? []).map((f) => f.name).join(", ");
    shown.push({
      ...unsent.line,
      under: files ? <><p className="small muted">{files}</p>{unsent.line.under}</> : unsent.line.under,
    });
  }

  // One placeholder for the first reads, so that nothing is put above what is already on screen; not for long, and once.
  const reading = [chatQ, notesQ, talkQ, ...(d.revision ? [planQ] : []), ...(LIVE.includes(d.task.state) ? [decisionsQ] : [])]
    .some((q) => q.isPending && q.errorUpdateCount === 0);
  const holding = useCappedWait(reading);
  const [drawn, setDrawn] = useState(false);
  if (!holding && !drawn) setDrawn(true);
  if (!drawn) return <Skeleton variant="card" />;

  const suggest = kind === "question" && !draft.text.trim();
  return (
    <>
      {shown.length === 0 && !reading && (
        <ChatWelcome title={kind && t(`taskFeed.welcome_${kind}`)} text={t(kind ? `taskFeed.empty_${kind}` : "taskFeed.empty")}
          suggestionsLabel={t("taskChat.suggestions")}
          suggestions={kind === "question" ? [
            { id: "why", icon: helpIcon, title: t("taskChat.suggest.why.title"), text: t("taskChat.suggest.why.text") },
            { id: "how", icon: codeFileIcon, title: t("taskChat.suggest.how.title"), text: t("taskChat.suggest.how.text") },
            { id: "left", icon: tasksIcon, title: t("taskChat.suggest.left.title"), text: t("taskChat.suggest.left.text") },
          ] : undefined}
          onPick={suggest ? (text) => {
            draft.setText(text);
            box.current?.focus();
          } : undefined} />
      )}
      {shown.length > 0 && (
        <MessageList label={t("taskFeed.history")} messages={shown}
          before={said > 0 && earlier === "more" ? (
            <Button className="task-feed-earlier" size="sm" variant="secondary" loading={chatQ.isFetching && chat?.earlier}
              onClick={() => {
                reachFurther(qc, taskId);
                void chatQ.refetch();
                void planQ.refetch();
              }}>{t("taskFeed.earlier")}</Button>
          ) : said > 0 && earlier === "gone" ? <p className="muted small">{t("taskFeed.gone")}</p> : undefined} />
      )}
      {shown.length === 0 && reading && <Skeleton />}
      {talk ? (
        <FeedComposer d={d} talk={talk} plan={plan} draft={draft} unsent={unsent} box={box} words={words}
          failure={failure} onFailure={setFailure} returned={returned} again={asked}
          busy={kind === "question" ? !!active : kind === "plan" && !!plan?.inFlight}
          onStop={kind === "question" ? stopChat : kind === "plan" ? stopPlan : undefined} />
      ) : talkQ.isError ? (
        <ErrorState message={t("taskFeed.failed_talk")} onRetry={() => void talkQ.refetch()} />
      ) : (
        <Skeleton />
      )}
    </>
  );
}
