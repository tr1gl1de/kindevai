import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import type { TaskChat as Chat, TaskChatMessage, TaskChatTurn } from "../../api/types";
import { Disclosure } from "../../ui/Disclosure";
import { ActivityFold } from "../../ui/ActivityFold";
import { Button } from "../../ui/Button";
import { Composer } from "../../ui/Composer";
import { errorMessage } from "../../ui/errors";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { formatDuration } from "../../ui/format";
import { numberFormat } from "../../ui/intl";
import { MessageActions } from "../../ui/MessageActions";
import { ChatWelcome, MessageList, type ChatMessage, type ChatSuggestion } from "../../ui/MessageList";
import { codeFileIcon, helpIcon, tasksIcon } from "../../ui/icons";
import { Skeleton } from "../../ui/Skeleton";
import { ToolCallList } from "../../ui/ToolCalls";
import { useMe } from "../identity/api";
import { limitHit } from "../planDiscussion/api";
import { DraftNotice } from "../request/DraftNotice";
import { newRequestKey } from "../request/requestKey";
import { useDraft } from "../request/useDraft";
import { useUnsent } from "../request/useUnsent";
import { MergeReview } from "./MergeReview";
import { RefusedMerge } from "./RefusedMerge";
import { ReviewLeftover } from "./ReviewLeftover";
import { useAskTaskChat, useCancelTaskChat, useLiveAnswer, useRetryTaskChat, useTaskChat, type LiveAnswer } from "./api";
import "./taskChat.css";

/**
 * KIN-421: the task chat — ask the agent about a task in any state (why, how, what is left). The answer comes from an AI
 * CLI on a project runner that reads the task and never changes code (KIN-417…420). Built from the shared chat parts
 * (KIN-429): the history scrolls inside the column, which the screen gives the view's height; the composer sits at its
 * bottom. A question waits for a runner with its reason said; the answer streams with the thinking folded over it; a
 * failed one can be sent again, a waiting or running one stopped, the last question edited and sent anew. Attachments
 * are off. Every text of the agent is untrusted: ui/Markdown keeps it safe.
 */
export function TaskChat({ taskId, canManage, screen = false, decides = true, leftover = true }: {
  taskId: string;
  canManage: boolean;
  screen?: boolean;
  /** False where the page around the chat already stands the review card (KIN-583): one card, not two. */
  decides?: boolean;
  /** False where the page around the chat already shows what outlived the card. */
  leftover?: boolean;
}) {
  const { t } = useTranslation();
  const q = useTaskChat(taskId);
  const userId = useMe(true).data?.id ?? "";
  const root = useFillView<HTMLElement>(screen);
  return (
    <section ref={root} className={screen ? "task-chat task-chat-screen" : "task-chat"} aria-label={t("taskChat.title")}>
      {q.data ? (
        <Conversation taskId={taskId} userId={userId} canManage={canManage} chat={q.data} decides={decides} leftover={leftover} screen={screen} />
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Skeleton variant="card" />
      )}
    </section>
  );
}

/**
 * KIN-428: as a screen the chat takes what is left of the view below its own top edge (its block-size, measured, not
 * guessed): header, back link and title above it are whatever they are in this shell and language. Measured again when the
 * window or Telegram's viewport changes; the keyboard's room is taken by the composer's own inset (ui/Composer).
 */
function useFillView<T extends HTMLElement>(on: boolean) {
  const el = useRef<T>(null);
  useLayoutEffect(() => {
    const node = el.current;
    if (!on || !node) return;
    // Without the line under the header (ui/notify): it comes and goes, and its height is a variable.
    const top = () => node.getBoundingClientRect().top - (parseFloat(document.documentElement.style.getPropertyValue("--notice-line")) || 0);
    const measure = () => node.style.blockSize = `max(18rem, calc(100dvh - ${Math.max(0, Math.round(top()))}px - var(--notice-line) - var(--bottom-bar) - var(--safe-bottom, 0px) - var(--space-16)))`;
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, [on]);
  return el;
}

function Conversation({ taskId, userId, canManage, chat, decides, leftover, screen }: { taskId: string; userId: string; canManage: boolean; chat: Chat; decides: boolean; leftover: boolean; screen: boolean }) {
  const { t } = useTranslation();
  const place = userId ? `${userId}/chat/task/${taskId}` : "";
  const draft = useDraft(place);
  const { text: written, setText: setDraft } = draft;
  const [failed, setFailed] = useState<string | undefined>();
  const box = useRef<HTMLTextAreaElement>(null);
  const ask = useAskTaskChat();
  const retry = useRetryTaskChat(taskId);
  const cancel = useCancelTaskChat(taskId);
  const active = chat.active;
  const live = useLiveAnswer(taskId, active?.state === "RUNNING" ? active.id : undefined);
  const asking = chat.messages.find((m) => m.role === "user" && active && m.turn?.id === active.id);
  const mayStop = !!asking && (asking.author === userId || canManage);

  const say = (err: unknown) => {
    const limit = limitHit(err);
    return limit
      ? t(`taskChat.limits.${limit.code}`, { limit: limit.limit, minutes: Math.max(1, Math.ceil(limit.retryAfterSec / 60)) })
      : errorMessage(t, err);
  };
  const unsent = useUnsent(place, draft, box, say);
  const fail = (err: unknown) => setFailed(unsent.say(err));
  // One request key per question being sent (KIN-397): kept while the same text is tried again after a lost answer
  // or a server error, so the server gives the first question back instead of a second; new after a success or when
  // the text changes. The composer's is kept with its draft, so a reload while the answer is out repeats it (KIN-580); this
  // one is of "Ask again".
  const again = useRef<{ text: string; key: string } | null>(null);
  // Set at once, before React shows the mutation as pending: a double click or a second Enter sends nothing more. After a
  // success it is lifted only once the history shows what was sent (the button that sent it is gone by then).
  const busy = useRef(false);
  useEffect(() => {
    busy.current = false;
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- a new history is the signal; nothing of it is read
  }, [chat]);
  /** `fromComposer`: the draft is cleared once the question is taken; "Ask again" leaves a draft alone. */
  const send = (text: string, fromComposer = true) => {
    if (busy.current || ask.isPending || unsent.sending) return;
    if ([...text].length > chat.maxMessageChars) { // characters, as the server counts
      setFailed(t("taskChat.limits.message_too_long", { limit: chat.maxMessageChars }));
      box.current?.focus();
      return;
    }
    setFailed(undefined);
    busy.current = true;
    // The promise, not the callbacks of mutate(): those are dropped when the chat is taken down while the question is out.
    const out = fromComposer
      // A question reads and changes nothing: one that waited for the network goes whatever happened meanwhile.
      ? unsent.send(text, { post: (requestKey, signal) => ask.mutateAsync({ taskId, text, requestKey, signal }) })
      : ask.mutateAsync({ taskId, text, requestKey: (again.current = again.current?.text === text ? again.current : { text, key: newRequestKey() }).key });
    out.then(
      (done) => {
        if (!fromComposer) again.current = null;
        if (done === false) busy.current = false; // it waits; the history does not change
      },
      (err: unknown) => {
        busy.current = false;
        fail(err);
      },
    );
  };
  const sendAgain = (messageId: string) => {
    if (busy.current || retry.isPending) return;
    busy.current = true;
    setFailed(undefined);
    retry.mutate(messageId, { onError: (err) => {
      busy.current = false;
      fail(err);
    } });
  };

  const lastQuestion = [...chat.messages].reverse().find((m) => m.role === "user");
  const lastAnswer = chat.messages.at(-1)?.role === "assistant" ? chat.messages.at(-1) : undefined;
  const idle = !active && !ask.isPending && !retry.isPending && !unsent.sending;
  const shown: ChatMessage[] = chat.messages.map((m) => {
    if (m.role === "assistant") {
      const question = chat.messages.find((x) => x.id === m.replyTo);
      return {
        id: m.id,
        author: "agent",
        text: m.text,
        activity: m.tools ? <ToolCallList tools={m.tools} /> : undefined,
        actions: (
          <>
            <AnswerFacts m={m} />
            <MessageActions text={m.text}
              onRetry={m === lastAnswer && idle && chat.canAsk && question ? () => send(question.text, false) : undefined} />
          </>
        ),
      };
    }
    return {
      id: m.id,
      author: "user",
      text: m.text,
      error: m.turn && <TurnState turn={m.turn} retrying={retry.isPending}
        onRetry={chat.canAsk && idle ? () => sendAgain(m.id) : undefined} />,
      actions: m === lastQuestion && idle && chat.canAsk ? (
        <MessageActions text={m.text} onEdit={() => {
          setDraft(m.text);
          box.current?.focus();
        }} />
      ) : undefined,
    };
  });
  if (active?.state === "RUNNING") shown.push(streaming(active, live.data, t("taskChat.thinking")));

  if (unsent.line) shown.push(unsent.line);

  return (
    <>
      {chat.messages.length === 0 && !unsent.line && (
        <ChatWelcome title={chat.canAsk ? t("taskChat.welcome") : undefined} text={t("taskChat.intro")}
          suggestionsLabel={t("taskChat.suggestions")} suggestions={suggestions(t)}
          // KIN-582: a suggestion never replaces typed or restored words.
          onPick={chat.canAsk && !written.trim() ? (text) => {
            setDraft(text);
            box.current?.focus();
          } : undefined} />
      )}
      <MessageList label={t("taskChat.history")} messages={shown} />
      {decides && chat.review && <MergeReview taskId={taskId} card={chat.review} />}
      {leftover && !chat.review && <ReviewLeftover taskId={taskId} />}
      {/* KIN-528: elsewhere the task's header stands above the chat and says it. */}
      {screen && !chat.review && <RefusedMerge taskId={taskId} />}
      <Waiting chat={chat} />
      {chat.canAsk ? (
        <>
          <FormAlert message={failed} />
          {unsent.status}
          <DraftNotice draft={draft} onDiscard={() => box.current?.focus()} />
          <Composer ref={box} label={t("taskChat.composer")} placeholder={t("taskChat.placeholder")} hint={t("taskChat.hint")}
            value={written} onChange={setDraft} onSend={send}
            streaming={!!active || ask.isPending || unsent.sending}
            onStop={mayStop && asking ? () => {
              setFailed(undefined);
              cancel.mutate(asking.id, { onError: fail });
            } : undefined} />
        </>
      ) : (
        <p className="muted">{t("taskChat.readOnly")}</p>
      )}
    </>
  );
}

/** Questions to start an empty chat with: what the intro says the agent answers (why, how, what is left). */
function suggestions(t: TFunction): ChatSuggestion[] {
  return [
    { id: "why", icon: helpIcon, title: t("taskChat.suggest.why.title"), text: t("taskChat.suggest.why.text") },
    { id: "how", icon: codeFileIcon, title: t("taskChat.suggest.how.title"), text: t("taskChat.suggest.how.text") },
    { id: "left", icon: tasksIcon, title: t("taskChat.suggest.left.title"), text: t("taskChat.suggest.left.text") },
  ];
}

/** The answer being written: what came so far, the thinking and the tool calls (KIN-497) folded over it. */
function streaming(turn: TaskChatTurn, live: LiveAnswer | undefined, thinkingTitle: string): ChatMessage {
  const thinking = live?.thinkingOn && live.thinking.trim() ? live.thinking : "";
  const lastLine = thinking.trimEnd().split("\n").at(-1) ?? "";
  return {
    id: `live-${turn.id}-${turn.number}`,
    author: "agent",
    text: live?.answer ?? "",
    streaming: true,
    activity: thinking || live?.tools ? (
      <>
        {thinking && (
          <ActivityFold title={thinkingTitle} summary={lastLine} status={live?.thinkingActive ? "running" : undefined}>
            <p className="task-chat-thinking">{thinking}</p>
          </ActivityFold>
        )}
        <ToolCallList tools={live?.tools} />
      </>
    ) : undefined,
  };
}

/** Why the question waits, while it does: the reason in words; the server's detail (managers only) folded. */
function Waiting({ chat }: { chat: Chat }) {
  const { t } = useTranslation();
  const queued = chat.active?.state === "QUEUED";
  return (
    <output className="task-chat-status">
      {queued && (
        <>
          <p className="muted small">{chat.wait ? t(`taskChat.wait.${chat.wait.code}`) : t("taskChat.queued")}</p>
          {chat.wait?.detail && <Technical text={chat.wait.detail} />}
        </>
      )}
    </output>
  );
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
  const facts = [m.agent, m.model].filter(Boolean) as string[];
  if (m.workMs) facts.push(t("taskChat.took", { time: formatDuration(m.workMs, i18n.language) }));
  if (m.usage?.costUsd) {
    facts.push(numberFormat(i18n.language, { style: "currency", currency: "USD", maximumFractionDigits: 4 }).format(m.usage.costUsd));
  }
  return (
    <>
      {facts.length > 0 && <p className="muted small task-chat-facts">{facts.join(" · ")}</p>}
      {m.freshSession && <p className="muted small">{t("taskChat.freshSession")}</p>}
    </>
  );
}
