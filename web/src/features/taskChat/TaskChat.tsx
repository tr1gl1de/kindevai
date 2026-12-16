import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { TaskChat as Chat, TaskChatMessage, TaskChatTurn } from "../../api/types";
import { ActivityFold } from "../../ui/ActivityFold";
import { Button } from "../../ui/Button";
import { Composer } from "../../ui/Composer";
import { errorMessage } from "../../ui/errors";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { formatDuration } from "../../ui/format";
import { numberFormat } from "../../ui/intl";
import { MessageActions } from "../../ui/MessageActions";
import { MessageList, type ChatMessage } from "../../ui/MessageList";
import { Skeleton } from "../../ui/Skeleton";
import { useMe } from "../identity/api";
import { limitHit } from "../planDiscussion/api";
import { newRequestKey } from "../request/requestKey";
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
export function TaskChat({ taskId, canManage }: { taskId: string; canManage: boolean }) {
  const { t } = useTranslation();
  const q = useTaskChat(taskId);
  const userId = useMe(true).data?.id ?? "";
  return (
    <section className="task-chat" aria-label={t("taskChat.title")}>
      {q.data ? (
        <Conversation taskId={taskId} userId={userId} canManage={canManage} chat={q.data} />
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Skeleton variant="card" />
      )}
    </section>
  );
}

function Conversation({ taskId, userId, canManage, chat }: { taskId: string; userId: string; canManage: boolean; chat: Chat }) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState("");
  const [failed, setFailed] = useState<string | undefined>();
  const box = useRef<HTMLTextAreaElement>(null);
  const ask = useAskTaskChat(taskId);
  const retry = useRetryTaskChat(taskId);
  const cancel = useCancelTaskChat(taskId);
  const active = chat.active;
  const live = useLiveAnswer(taskId, active?.state === "RUNNING" ? active.id : undefined);
  const asking = chat.messages.find((m) => m.role === "user" && active && m.turn?.id === active.id);
  const mayStop = !!asking && (asking.author === userId || canManage);

  const fail = (err: unknown) => {
    const limit = limitHit(err);
    setFailed(limit
      ? t(`taskChat.limits.${limit.code}`, { limit: limit.limit, minutes: Math.max(1, Math.ceil(limit.retryAfterSec / 60)) })
      : errorMessage(t, err));
  };
  const send = (text: string) => {
    if ([...text].length > chat.maxMessageChars) { // characters, as the server counts
      setFailed(t("taskChat.limits.message_too_long", { limit: chat.maxMessageChars }));
      box.current?.focus();
      return;
    }
    setFailed(undefined);
    ask.mutate({ text, requestKey: newRequestKey() }, { onSuccess: () => setDraft(""), onError: fail });
  };

  const lastQuestion = [...chat.messages].reverse().find((m) => m.role === "user");
  const lastAnswer = chat.messages.at(-1)?.role === "assistant" ? chat.messages.at(-1) : undefined;
  const idle = !active && !ask.isPending;
  const shown: ChatMessage[] = chat.messages.map((m) => {
    if (m.role === "assistant") {
      const question = chat.messages.find((x) => x.id === m.replyTo);
      return {
        id: m.id,
        author: "agent",
        text: m.text,
        actions: (
          <>
            <AnswerFacts m={m} />
            <MessageActions text={m.text}
              onRetry={m === lastAnswer && idle && chat.canAsk && question ? () => send(question.text) : undefined} />
          </>
        ),
      };
    }
    return {
      id: m.id,
      author: "user",
      text: m.text,
      error: m.turn && <TurnState turn={m.turn} retrying={retry.isPending}
        onRetry={chat.canAsk && idle ? () => { setFailed(undefined); retry.mutate(m.id, { onError: fail }); } : undefined} />,
      actions: m === lastQuestion && idle && chat.canAsk ? (
        <MessageActions text={m.text} onEdit={() => {
          setDraft(m.text);
          box.current?.focus();
        }} />
      ) : undefined,
    };
  });
  if (active?.state === "RUNNING") shown.push(streaming(active, live.data, t("taskChat.thinking")));

  return (
    <>
      {chat.messages.length === 0 && <p className="muted task-chat-intro">{t("taskChat.intro")}</p>}
      <MessageList label={t("taskChat.history")} messages={shown} />
      <Waiting chat={chat} />
      {chat.canAsk ? (
        <>
          <FormAlert message={failed} />
          <Composer ref={box} label={t("taskChat.composer")} placeholder={t("taskChat.placeholder")} hint={t("taskChat.hint")}
            value={draft} onChange={setDraft} onSend={send}
            streaming={!!active || ask.isPending}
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

/** The answer being written: what came so far, the thinking folded over it. */
function streaming(turn: TaskChatTurn, live: LiveAnswer | undefined, thinkingTitle: string): ChatMessage {
  const thinking = live?.thinkingOn && live.thinking.trim() ? live.thinking : "";
  const lastLine = thinking.trimEnd().split("\n").at(-1) ?? "";
  return {
    id: `live-${turn.id}-${turn.number}`,
    author: "agent",
    text: live?.answer ?? "",
    streaming: true,
    activity: thinking ? (
      <ActivityFold title={thinkingTitle} summary={lastLine} live={live?.thinkingActive}>
        <p className="task-chat-thinking">{thinking}</p>
      </ActivityFold>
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
    <details className="fold small">
      <summary>{t("taskChat.technical")}</summary>
      <p lang="en">{text}</p>
    </details>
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
