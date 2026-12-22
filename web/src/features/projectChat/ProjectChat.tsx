import { useEffect, useRef, useState, type RefObject } from "react";
import { useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { ProjectChatMessage, ProjectChatPage } from "../../api/types";
import { Composer } from "../../ui/Composer";
import { Button } from "../../ui/Button";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { MessageList, type ChatMessage } from "../../ui/MessageList";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import { ActionCards, byMessage } from "./ActionCards";
import { keys, oldestFirst, readNewest, useAwaiting, useProjectActions, useProjectChat, usePostProjectMessage, useRunStream } from "./api";
import { ProjectStream } from "./ProjectStream";
import { usePaused } from "../thinking/paused";
import { DraftNotice } from "../request/DraftNotice";
import { noNews } from "../request/unsent";
import { useDraft, type ChatDraft } from "../request/useDraft";
import { useUnsent } from "../request/useUnsent";
import "./projectChat.css";

/** The server's limit of one message: BYTES of the trimmed UTF-8 text (internal/orchestrator/domain MaxTextLen, `len(text)`). */
export const MAX_BYTES = 8000;
const NEAR = 0.9;
const bytes = (text: string) => new TextEncoder().encode(text).length;
const EMPTY: ChatMessage[] = [];

/**
 * Extension points for the action cards and the live answer (KIN-543): `decorate` adds `under` / `activity` / `actions`
 * to the line a stored message becomes; `tail` are lines after the stored ones (the answer being streamed).
 */
export interface ProjectChatSlots {
  decorate?: (m: ProjectChatMessage) => Pick<ChatMessage, "under" | "activity" | "actions">;
  tail?: ChatMessage[];
}

/**
 * The project's orchestrator chat: one conversation per project, the same on every device (it lives on the server).
 * Words are text only (the assistant's too); the list is the shared MessageList, the field the shared Composer.
 */
export function ProjectChat({ projectId, userId, decorate, tail = EMPTY }: { projectId: string; userId: string } & ProjectChatSlots) {
  const { t } = useTranslation();
  const q = useProjectChat(projectId);
  const stored = oldestFirst(q.data?.pages);
  const waiting = useAwaiting(stored);
  const qc = useQueryClient();
  const acts = useProjectActions(projectId, waiting, !q.isError);
  const newest = stored.at(-1)?.id;
  useEffect(() => {
    if (newest) void qc.invalidateQueries({ queryKey: ["project-actions", projectId] });
  }, [newest, projectId, qc]);
  // Cards follow the lines on screen: older actions are read until they reach back to the oldest line shown.
  const found = (acts.data?.pages ?? []).flatMap((pg) => pg.actions);
  const oldestLine = stored[0]?.createdAt;
  const oldestAction = found.reduce<string | undefined>((o, a) => (o === undefined || a.createdAt < o ? a.createdAt : o), undefined);
  const wantMore = !!oldestLine && !!oldestAction && oldestAction > oldestLine;
  const { hasNextPage: moreActions, isFetchingNextPage: loadingActions, fetchNextPage: nextActions } = acts;
  useEffect(() => {
    if (wantMore && moreActions && !loadingActions) void nextActions();
  }, [wantMore, moreActions, loadingActions, nextActions]);
  const grouped = byMessage(found);
  const lines: ChatMessage[] = stored.map((m) => {
    const cards = grouped.get(m.id);
    const own = decorate?.(m);
    const mine = m.role === "user" && m.authorId === userId;
    const name = m.role === "user" ? (mine ? t("projectChat.you") : t("projectChat.someone")) : undefined;
    return {
      ...own,
      under: cards ? <>{own?.under}<ActionCards actions={cards} projectId={projectId} /></> : own?.under,
      id: m.id,
      author: m.role === "system" ? "notice" : m.role === "user" ? "user" : "agent",
      authorName: name,
      text: m.text,
      // The agent's words are plain text here too: no Markdown from the model's output until it is checked (KIN-543).
      body: <p className="project-chat-text">{m.text}</p>,
      meta: <>{name ?? t("projectChat.orchestrator")} · <RelativeTime iso={m.createdAt} /></>,
    };
  });
  const taken = new Set([...stored.map((m) => m.id), "waiting"]);
  // KIN-539: the run's steps, live; a stable id per run, dropped when the stored line of the same id exists.
  const run = useRunStream(projectId, !q.isError).data;
  const stream: ChatMessage[] =
    run?.runId && (run.running || run.state === "waiting" || (run.tools?.calls.length ?? 0) > 0)
      ? [{ id: `stream-${run.runId}`, author: "agent", text: "", body: <ProjectStream tools={run.tools} capped={run.capped} running={run.running} /> }]
      : EMPTY;
  const all = [...lines, ...[...stream, ...tail].filter((x) => !taken.has(x.id))];
  if (waiting) {
    all.push({ id: "waiting", author: "agent", text: t("projectChat.waiting"), body: <p>{t("projectChat.waiting")}</p>, streaming: true });
  }

  // By person and project: the chat is taken down when another project's stands in its place (KIN-579), the draft is not.
  const place = `${userId}/chat/project/${projectId}`;
  const draft = useDraft(place);
  const box = useRef<HTMLTextAreaElement>(null);
  const unsent = useUnsent(place, draft, box, (e) => errorMessage(t, e));
  if (unsent.line) all.push(unsent.line);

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
      {/* A chat that could not be read yet still shows what waits to go into it. */}
      {!q.data && unsent.line && <MessageList label={t("projectChat.history")} messages={[unsent.line]} />}
      <Sender projectId={projectId} userId={userId} draft={draft} unsent={unsent} box={box} />
    </section>
  );
}

function Sender({ projectId, userId, draft, unsent, box }: {
  projectId: string;
  userId: string;
  draft: ChatDraft;
  unsent: ReturnType<typeof useUnsent>;
  box: RefObject<HTMLTextAreaElement | null>;
}) {
  const { t } = useTranslation();
  const post = usePostProjectMessage();
  const paused = usePaused(); // off screen: nothing is sent by a key that still reaches the field
  const qc = useQueryClient();
  const { text, setText } = draft;
  const [failed, setFailed] = useState<string | undefined>();
  // The limit is the server's, in UTF-8 bytes; the person hears of it only near it, in characters of the kind they type.
  const size = bytes(text.trim());
  const near = size > MAX_BYTES * NEAR;
  const over = size > MAX_BYTES;
  const characters = near ? Math.abs(MAX_BYTES - size) / (size / [...text.trim()].length) : 0;
  const send = (value: string) => {
    if (paused) return;
    const wrong = !value ? t("projectChat.emptyMessage") : bytes(value) > MAX_BYTES ? t("projectChat.tooLong") : undefined;
    setFailed(wrong);
    if (wrong) {
      box.current?.focus();
      return;
    }
    // The promise, not the callbacks of mutate(): those are dropped when the chat is taken down while the words are on their way.
    unsent.send(value, {
      post: (requestKey, signal) => post.mutateAsync({ projectId, text: value, requestKey, signal }),
      // The orchestrator acts on what it is told: "merge it" may mean something else after an answer nobody has read.
      mark: () => {
        const seen = new Set(oldestFirst(qc.getQueryData<InfiniteData<ProjectChatPage>>(keys.chat(projectId))?.pages).map((m) => m.id));
        return async (tried) => noNews(seen, (await readNewest(projectId)).messages.map((m) => ({ id: m.id, text: m.text, mine: m.authorId === userId })), value, tried);
      },
    }).catch((err: unknown) => setFailed(unsent.say(err))); // the text stays: nothing is lost
  };
  return (
    <>
      <FormAlert message={failed} />
      {unsent.status}
      <DraftNotice draft={draft} onDiscard={() => box.current?.focus()} />
      <Composer ref={box} label={t("projectChat.label")} placeholder={t("projectChat.placeholder")} near={near} over={over}
        counter={near ? t(over ? "projectChat.over" : "projectChat.left", { n: over ? Math.ceil(characters) : Math.floor(characters) }) : undefined}
        value={text} onChange={setText} onSend={send} sending={unsent.sending} sendEmpty quiet />
    </>
  );
}
