import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { ProjectChatMessage } from "../../api/types";
import { Composer } from "../../ui/Composer";
import { Button } from "../../ui/Button";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { MessageList, type ChatMessage } from "../../ui/MessageList";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import { awaitingAnswer, oldestFirst, useProjectChat, usePostProjectMessage } from "./api";
import "./projectChat.css";

/** The server's limit of one message, in characters (internal/orchestrator/domain MaxTextLen). */
export const MAX_CHARS = 4000;

/**
 * Extension points for the action cards and the live answer (KIN-543): `decorate` adds `under` / `activity` / `actions`
 * to the line a stored message becomes; `tail` are lines after the stored ones (the answer being streamed).
 */
export interface ProjectChatSlots {
  decorate?: (m: ProjectChatMessage) => Partial<ChatMessage>;
  tail?: ChatMessage[];
}

/**
 * The project's orchestrator chat: one conversation per project, the same on every device (it lives on the server).
 * Words are text only (the assistant's too); the list is the shared MessageList, the field the shared Composer.
 */
export function ProjectChat({ projectId, userId, decorate, tail = [] }: { projectId: string; userId: string } & ProjectChatSlots) {
  const { t } = useTranslation();
  const q = useProjectChat(projectId);
  const stored = oldestFirst(q.data?.pages);
  const lines: ChatMessage[] = stored.map((m) => {
    const mine = m.role === "user" && m.authorId === userId;
    const name = m.role === "user" ? (mine ? t("projectChat.you") : t("projectChat.someone")) : undefined;
    return {
      id: m.id,
      author: m.role === "system" ? "notice" : m.role === "user" ? "user" : "agent",
      authorName: name,
      text: m.text,
      // The agent's words are plain text here too: no Markdown from the model's output until it is checked (KIN-543).
      body: <p className="project-chat-text">{m.text}</p>,
      meta: <>{name ?? t("projectChat.orchestrator")} · <RelativeTime iso={m.createdAt} /></>,
      ...decorate?.(m),
    };
  });
  const all = [...lines, ...tail];
  if (awaitingAnswer(stored)) {
    all.push({ id: "waiting", author: "agent", text: t("projectChat.waiting"), body: <p>{t("projectChat.waiting")}</p>, streaming: true });
  }

  return (
    <section className="chat-column project-chat" aria-label={t("projectChat.title")}>
      {q.isPending ? (
        <Skeleton variant="card" />
      ) : q.isError && !q.data ? (
        <ErrorState message={isApiError(q.error, "not_found") ? t("projectChat.unavailable") : errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <>
          {q.hasNextPage && (
            <Button variant="secondary" size="md" onClick={() => void q.fetchNextPage()} disabled={q.isFetchingNextPage}>
              {t("projectChat.older")}
            </Button>
          )}
          {all.length === 0 ? <p className="muted project-chat-empty">{t("projectChat.empty")}</p> : <MessageList label={t("projectChat.history")} messages={all} />}
        </>
      )}
      <Sender projectId={projectId} />
    </section>
  );
}

function Sender({ projectId }: { projectId: string }) {
  const { t } = useTranslation();
  const post = usePostProjectMessage(projectId);
  const [text, setText] = useState("");
  const [failed, setFailed] = useState<string | undefined>();
  const box = useRef<HTMLTextAreaElement>(null);
  const busy = useRef(false); // set before React shows the request as pending: a second Enter sends nothing more
  const send = (value: string) => {
    if (busy.current || post.isPending) return;
    const wrong = !value ? t("projectChat.emptyMessage") : [...value].length > MAX_CHARS ? t("projectChat.tooLong", { max: MAX_CHARS }) : undefined;
    setFailed(wrong);
    if (wrong) {
      box.current?.focus();
      return;
    }
    busy.current = true;
    post.mutate(value, {
      onSuccess: () => {
        busy.current = false;
        setText((now) => (now.trim() === value ? "" : now)); // words typed meanwhile stay
      },
      onError: (err) => {
        busy.current = false;
        setFailed(errorMessage(t, err)); // the text stays: nothing is lost
      },
    });
  };
  return (
    <>
      <FormAlert message={failed} />
      <Composer ref={box} label={t("projectChat.label")} placeholder={t("projectChat.placeholder")} hint={t("projectChat.hint", { max: MAX_CHARS })}
        value={text} onChange={setText} onSend={send} sending={post.isPending} sendEmpty quiet />
    </>
  );
}
