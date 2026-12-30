import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useMatch } from "react-router";
import type { TaskDetail } from "../../api/types";
import { Button } from "../../ui/Button";
import { errorMessage, useLoadFailed, useShownData } from "../../ui/errors";
import { ErrorState } from "../../ui/feedback";
import { stopIcon } from "../../ui/icons";
import { Icon } from "../../ui/Icon";
import { MessageList, type ChatMessage } from "../../ui/MessageList";
import { Skeleton } from "../../ui/Skeleton";
import { useCappedWait } from "../../ui/useCappedWait";
import { useTaskBlockers } from "../blockers/api";
import { useTaskDecisions, decisionsOff } from "../decisions/api";
import { isOpen, limitHit, useCancelMessage, useDiscussion } from "../planDiscussion/api";
import { retryableId, taskPlace, useRefreshOnNews } from "../planDiscussion/DiscussionPanel";
import { useUnsentLine } from "../request/useUnsent";
import { useCancelTaskChat, useLiveAnswer, useRetryTaskChat, useTaskChat } from "../taskChat/api";
import { useTask, useTaskApprovals } from "../tasks/api";
import { taskChatHash } from "../telegram/webapp";
import { AttemptToolCalls } from "../thinking/AttemptTools";
import { AttemptThinking } from "../thinking/ThinkingBlock";
import { movedTo, openKinds, useSaying, useTalk, type TalkKind } from "./api";
import { useReadEarlier, useWholeChat, useWholePlan } from "./earlier";
import { mergeFeed, type FeedLine } from "./feed";
import { FeedField, type FeedFieldHandle } from "./FeedField";
import { holdMessage, lineMessage, liveMessage } from "./lines";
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
  // A chat link to the classic page (#chat, KIN-145): the tab stands under the header, so it is brought into view.
  // "Write in the task chat" (writeState) leads on to its field: Feed focuses it, maybe before this effect.
  const { hash, key, state } = useLocation();
  const linked = as === "tab" && hash === taskChatHash && !!q.data;
  const write = linked && (state as { write?: unknown } | null)?.write === true ? key : undefined;
  useEffect(() => {
    if (!linked || root.current?.querySelector("textarea:focus")) return;
    root.current?.scrollIntoView?.({ block: "start" });
    root.current?.focus({ preventScroll: true });
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- `key` is the trigger: the same link pressed again
  }, [linked, key, root]);
  return (
    <section ref={root} tabIndex={as === "tab" ? -1 : undefined} className={`chat-column task-feed task-feed-${as}`} {...(heading ? { "aria-labelledby": titleId } : { "aria-label": t("taskFeed.title") })}>
      {heading && <h2 id={titleId}>{t("taskFeed.title")}</h2>}
      {q.isPending ? (
        <Skeleton variant="card" />
      ) : failed || !q.data ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Feed key={`${userId}/${taskId}`} d={q.data} userId={userId} write={write} />
      )}
    </section>
  );
}

/** `write`: the key of the link that asked for the field; it takes the focus once it is there. */
function Feed({ d, userId, write }: { d: TaskDetail; userId: string; write?: string }) {
  const onPage = useMatch("/tasks/:id") !== null; // the page has the forms of the agent's questions, and tells of them
  const { t } = useTranslation();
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
  const approvalsQ = useTaskApprovals(taskId, manages);
  const approvals = useShownData(approvalsQ);
  const talk = useShownData(talkQ);
  useRefreshOnNews(taskId, plan);

  const chatAll = useWholeChat(taskId, chat);
  const planAll = useWholePlan(taskId, plan);
  const readEarlier = useReadEarlier(taskId);
  const stopped = d.task.state === "BLOCKED" || d.task.state === "FAILED";
  const blockersQ = useTaskBlockers(taskId, stopped);
  const blockers = useShownData(blockersQ)?.blockers;
  // What holds the task is told only when it was read after the task had stopped: an older read names another cause.
  const stand = stopped ? `${d.task.state} ${d.task.blockReason ?? ""}` : undefined;
  const [holdRead, setHoldRead] = useState<string>();
  if (holdRead !== undefined && holdRead !== stand) setHoldRead(undefined);
  const { refetch: readBlockers } = blockersQ;
  useEffect(() => {
    if (stand === undefined) return;
    let current = true;
    void readBlockers().then(() => current && setHoldRead(stand)); // a read that failed counts: the task itself says enough
    return () => {
      current = false;
    };
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- `updatedAt` is the trigger: the task changed, its reasons are read again
  }, [stand, d.task.updatedAt, readBlockers]);
  const holdKnown = stand !== undefined && holdRead === stand;

  // The field keeps its words to itself: a key pressed in it does not draw the history again.
  const box = useRef<HTMLTextAreaElement>(null);
  // The button that reads earlier messages is off while it works: the focus stays in the list. After a read the button is
  // above what is being read, or gone with the last page, so the list takes it; after a failed read the button keeps it.
  const earlierIn = useRef<HTMLElement>(null);
  const readingEarlier = readEarlier.isPending;
  const earlierFailed = readEarlier.isError;
  const earlierAsked = readEarlier.submittedAt; // a quick answer may come with no render in between that says "pending"
  const earlierLeft = !!chatAll?.earlier || !!planAll?.earlier;
  useEffect(() => {
    const log = earlierIn.current;
    if (readingEarlier || !log) return;
    const button = log.querySelector<HTMLElement>(".task-feed-earlier");
    const at = document.activeElement;
    if (at && at !== document.body && at !== button) earlierIn.current = null; // the person has gone on
    else ((earlierFailed && button) || log).focus({ preventScroll: true });
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- `earlierAsked` and `earlierLeft` are triggers
  }, [readingEarlier, earlierLeft, earlierFailed, earlierAsked]);
  const field = useRef<FeedFieldHandle>(null);
  const [failure, setFailure] = useState<string>();
  const words = (e: unknown): string => {
    const moved = movedTo(e);
    if (moved) return moved.now ? t("taskFeed.moved", { now: t(`taskFeed.becomes_${moved.now}`) }) : t("taskFeed.movedNone");
    const hit = limitHit(e);
    return hit ? t(`taskFeed.limits.${hit.code}`, { limit: hit.limit, minutes: Math.max(1, Math.ceil(hit.retryAfterSec / 60)) }) : errorMessage(t, e);
  };
  const place = taskPlace(userId || undefined, taskId);
  const unsentLine = useUnsentLine(place, words, () => field.current?.back(), box, talk && openKinds(talk));
  const sending = useSaying(taskId);

  const active = chat?.active ?? undefined;
  const live = useLiveAnswer(taskId, active?.state === "RUNNING" ? active.id : undefined);
  const retry = useRetryTaskChat(taskId);
  const cancelChat = useCancelTaskChat(taskId);
  const cancelPlan = useCancelMessage(taskId);
  const [kind, setKind] = useState<TalkKind>(); // what the field sends now: the person may have chosen it (KIN-422)
  const may = (as: TalkKind) => !!talk && openKinds(talk).includes(as);

  const asking = active && chat?.messages.find((m) => m.role === "user" && m.turn?.id === active.id);
  const planning = plan?.messages.find(isOpen);
  const mayStop = (author?: string) => !!author && (author === userId || manages);
  const stopChat = asking && mayStop(asking.author) ? () => cancelChat.mutate(asking.id, { onError: (e) => setFailure(words(e)) }) : undefined;
  const stopPlan = planning && mayStop(planning.author) ? () => cancelPlan.mutate(planning.id, { onError: (e) => setFailure(words(e)) }) : undefined;
  // Stop takes Send's place where the field waits for that answer; the answer of another kind has its own.
  const stopKey = (stop: (() => void) | undefined, of: TalkKind) => (stop && kind !== of ? (
    <Button size="sm" variant="ghost" icon={<Icon of={stopIcon} size={16} />} onClick={stop}>{t("chat.stop")}</Button>
  ) : undefined);

  const { lines, waiting, earlier } = mergeFeed({ detail: d, chat: chatAll, plan: planAll, notes: notes?.notes, decisions: decisions?.decisions, approvals });
  // What a history held when it was first read, and its older pages, are not news: a late one comes in among known lines.
  const [first, setFirst] = useState<Partial<Record<"chat" | "plan" | "notes" | "decisions", ReadonlySet<string>>>>({});
  const born = {
    chat: chat?.messages.map((m) => `chat-${m.id}`), plan: plan?.messages.map((m) => `plan-${m.id}`),
    notes: notes?.notes.map((n) => `note-${n.id}`), decisions: decisions?.decisions.map((x) => `decision-${x.id}`),
  };
  const parts = Object.keys(born) as (keyof typeof born)[];
  if (parts.some((k) => born[k] && !first[k])) setFirst(Object.fromEntries(parts.map((k) => [k, first[k] ?? (born[k] && new Set(born[k]))])));
  const read = new Set([...(born.chat ?? []), ...(born.plan ?? [])]);
  const isOld = (l: FeedLine) => parts.some((k) => first[k]?.has(l.key)) || (/^(chat|plan)-/.test(l.key) && !read.has(l.key));

  const newest = [...lines].reverse();
  const lastQuestion = newest.find((l) => l.kind === "question");
  const lastAnswer = newest.find((l) => l.kind === "answer");
  const lastPlan = newest.find((l) => l.kind === "plan" && l.m.role === "user");
  const idle = !active && !retry.isPending && !sending;
  const edit = (as: TalkKind) => (text: string) => field.current?.edit(text, as);
  const sendAgain = (id: string) => {
    if (retry.isPending) return;
    setFailure(undefined);
    retry.mutate(id, { onError: (e) => setFailure(words(e)) });
  };
  const drawn = (l: FeedLine) => lineMessage(l, {
    t, taskId, userId, revision: d.task.planRevision, canAnswer: !!decisions?.canAnswer, canDeleteFiles: plan?.canDeleteAttachments,
    tellsDecisions: !onPage, asks: waiting[0]?.key, retrying: retry.isPending, held: d.task.state === "BLOCKED" || d.task.state === "VERIFYING", retryable: plan && retryableId(plan),
    // An edited message is a new one of its kind: offered only while that can be sent.
    onEdit: (key) => (may("question") && idle && key === lastQuestion?.key ? edit("question")
      : may("plan") && !plan?.inFlight && key === lastPlan?.key ? edit("plan") : undefined),
    onRetry: (key) => {
      if (!idle || !chat?.canAsk) return undefined;
      if (l.kind === "question") return () => sendAgain(l.m.id);
      const again = l.kind === "answer" && key === lastAnswer?.key && may("question") ? l.to?.text : undefined;
      return again ? () => field.current?.ask(again) : undefined;
    },
  });
  const shown: ChatMessage[] = lines.flatMap((l) => {
    const m = drawn(l);
    return m ? { ...m, old: isOld(l) } : [];
  });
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
  if (unsentLine) shown.push(unsentLine);
  // Last of all, what waits for the person: a decision, or a task that stands still.
  const hold = holdKnown ? holdMessage(t, d, blockers, onPage, waiting.length === 0) : undefined;
  for (const m of [...waiting.map(drawn), hold]) if (m) shown.push({ ...m, tail: true });

  // One placeholder for the first reads, so that nothing is put above what is already on screen; not for long, and once.
  const reading = [chatQ, notesQ, talkQ, ...(d.revision ? [planQ] : []), ...(LIVE.includes(d.task.state) ? [decisionsQ] : []), ...(manages ? [approvalsQ] : [])]
    .some((q) => q.isPending && q.errorUpdateCount === 0) || (stopped && !holdKnown);
  const holding = useCappedWait(reading);
  const [open, setOpen] = useState(false);
  if (!holding && !open) setOpen(true);
  const asked = useRef<string>(undefined);
  const fieldThere = open && !!talk;
  useEffect(() => {
    if (!write || !fieldThere || asked.current === write) return;
    asked.current = write;
    const at = document.activeElement;
    // The person has gone on while the chat was loading: their place stays.
    if (!at || at === document.body || at.classList.contains("task-feed")) box.current?.focus();
  }, [write, fieldThere]);
  if (!open) return <Skeleton variant="card" />;

  return (
    <>
      {shown.length > 0 && (
        <MessageList label={t("taskFeed.history")} messages={shown}
          before={said > 0 && earlier.length > 0 ? (
            <Button className="task-feed-earlier" size="sm" variant="secondary" loading={readEarlier.isPending}
              onClick={({ currentTarget }) => {
                setFailure(undefined);
                earlierIn.current = currentTarget.closest<HTMLElement>("[role=log]");
                readEarlier.mutate(earlier, { onError: (e) => setFailure(words(e)) });
              }}>{t("taskFeed.earlier")}</Button>
          ) : undefined} />
      )}
      {shown.length === 0 && reading && <Skeleton />}
      <FeedField ref={field} box={box} place={place} d={d} userId={userId} talk={talk} plan={plan} notes={notes?.notes} words={words}
        failure={failure} onFailure={setFailure} empty={shown.length === 0 && !reading}
        onKind={setKind} answering={{ question: active && { stop: stopChat }, plan: plan?.inFlight ? { stop: stopPlan } : undefined }}>
        {talk ? undefined : talkQ.isError ? (
          <ErrorState message={t("taskFeed.failed_talk")} onRetry={() => void talkQ.refetch()} />
        ) : (
          <Skeleton />
        )}
      </FeedField>
    </>
  );
}
