import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject, type UIEvent } from "react";
import { useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { ProjectChatMessage, ProjectChatPage } from "../../api/types";
import { Composer } from "../../ui/Composer";
import { Button } from "../../ui/Button";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { ChatWelcome, MessageList, type ChatMessage } from "../../ui/MessageList";
import { Icon } from "../../ui/Icon";
import { Markdown } from "../../ui/Markdown";
import { addIcon, backIcon, queuesIcon, stepsIcon, tasksIcon } from "../../ui/icons";
import { Skeleton } from "../../ui/Skeleton";
import { useCappedWait } from "../../ui/useCappedWait";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { ActionCards, byMessage, destructive, singles } from "./ActionCards";
import { keys, oldestFirst, readNewest, reportLines, useAwaiting, useProjectActions, useProjectChat, usePostProjectMessage, useRunStream, type ChatScope } from "./api";
import { useWaitingLines } from "./Waiting";
import { useProject, useProjects } from "../projects/api";
import { Notice, useNoticeHeadline } from "./Notice";
import { useCommandMenu } from "./Commands";
import { canChat } from "./panel";
import { ProjectStream } from "./ProjectStream";
import { MessageReport, useReportWords, useSaidReports } from "./ReportCard";
import { RunLine, RunTodo, useRunWords } from "./RunLine";
import { short } from "../planDiscussion/plainText";
import { usePaused } from "../thinking/paused";
import { DraftNotice } from "../request/DraftNotice";
import { noNews } from "../request/unsent";
import { useDraft, type ChatDraft } from "../request/useDraft";
import { useUnsent } from "../request/useUnsent";
import { Uncovered } from "./Uncovered";
import { WorkStatus } from "./WorkStatus";
import { clip } from "./text";
import type { ChatAttachment } from "../../api/types";
import { DraftFiles, filesHint, SentFiles, useDraftFiles } from "../planDiscussion/Attachments";
import { chatFiles, chatFileUrl, useChatFileLimits } from "./api";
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

/** The model's own answer: the only words drawn as Markdown. A line with a code is the platform's (KIN-698). */
const answers = (m: ProjectChatMessage) => m.role === "assistant" && !m.code;

/**
 * The orchestrator's chat, one component for every scope (KIN-656): a project's (`projectId`) or the person's own over all
 * of their projects (`null`). One conversation each, the same on every device (it lives on the server). The answers
 * are untrusted Markdown (ui/Markdown), everything else is text; the list is the shared MessageList, the field the shared
 * Composer.
 */
export function OrchestratorChat({ projectId, userId, screen, decorate, tail = EMPTY, onUnavailable }: {
  projectId: ChatScope;
  userId: string;
  /** A page of its own (phone, Mini App): the column is as tall as the view, so the composer stands still while it loads. */
  screen?: boolean;
  /** KIN-657: the chat over all projects turned out not to be the person's (404): it shows nothing and says so here. */
  onUnavailable?: () => void;
} & ProjectChatSlots) {
  const { t } = useTranslation();
  const q = useProjectChat(projectId);
  // KIN-574: what was read before stays through a failed read, and the app says it may be old.
  const data = useShownData(q);
  const failed = q.isError && data === undefined;
  const stored = oldestFirst(data?.pages);
  const paused = usePaused();
  const asked = useAwaiting(stored);
  const everywhere = projectId === null;
  const listed = useProjects(everywhere).data;
  const managed = everywhere ? listed?.filter(canChat) : undefined;
  const projects = everywhere ? new Map(managed?.map((p) => [p.id, p.name])) : undefined;
  const waits = useWaitingLines(projectId, userId, !failed, projects);
  const named = useProject(projectId ?? "", !everywhere).data?.name;
  const gone = everywhere && failed && isApiError(q.error, "not_found");
  useEffect(() => {
    if (gone) onUnavailable?.();
  }, [gone, onUnavailable]);
  // KIN-539: the run's steps, live; KIN-582: its state is what says the orchestrator is busy.
  const live = useRunStream(projectId, !failed);
  const run = useShownData(live);
  const working = !!run?.runId && (run.state === "waiting" || run.state === "running" || run.running);
  // KIN-703: the words of the answer as they are written, until the stored line that they became is here.
  const written = run?.reply;
  const reply = written && (working || written.base !== undefined) && !stored.some((m) => answers(m) && m.cursor > (written.base ?? Infinity)) ? written : undefined;
  const waiting = asked || working;
  const qc = useQueryClient();
  const acts = useProjectActions(projectId, waiting, !failed);
  // KIN-631: the cards stand under the lines and the run under them all: drawn one after another they push what is being
  // read out of place. The history comes with both, or without the one that is late.
  const reading = useCappedWait(useFirstLoad(q, acts.first, live, waits.first));
  const newest = stored.at(-1)?.id;
  useEffect(() => {
    if (newest) void qc.invalidateQueries({ queryKey: ["project-actions", projectId] });
  }, [newest, projectId, qc]);
  // A run that ends leaves its answer and its cards: read them now, not at the next idle poll.
  const was = useRef(working);
  useEffect(() => {
    if (was.current && !working) {
      void qc.invalidateQueries({ queryKey: keys.chat(projectId) });
      void qc.invalidateQueries({ queryKey: ["project-actions", projectId] });
      void qc.invalidateQueries({ queryKey: ["agent-queues"] });
      void qc.invalidateQueries({ queryKey: ["blockers"] });
    }
    was.current = working;
  }, [working, projectId, qc]);
  // KIN-703: a run that follows another between two reads: the answer of the one before is read now.
  const runId = run?.runId;
  const ran = useRef(runId);
  useEffect(() => {
    if (ran.current && ran.current !== runId) void qc.invalidateQueries({ queryKey: keys.chat(projectId) });
    ran.current = runId;
  }, [runId, projectId, qc]);
  // KIN-635: the focus stays in the log (as in the task's feed). After a read the button is above what is being read, or
  // gone with the last page, so the log itself takes it; after a failed read nothing moved and the button keeps it.
  const olderIn = useRef<HTMLElement>(null);
  const { isFetchingNextPage: readingOlder, hasNextPage: olderLeft, isFetchNextPageError: olderFailed } = q;
  const olderPages = q.data?.pages.length; // a quick answer may come with no render in between that says "reading"
  useEffect(() => {
    const log = olderIn.current;
    if (readingOlder || !log) return;
    const button = log.querySelector<HTMLElement>(".project-chat-older");
    const at = document.activeElement;
    if (at && at !== document.body && at !== button) olderIn.current = null; // the person has gone on
    else ((olderFailed && button) || log).focus({ preventScroll: true });
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- `olderPages` and `olderLeft` are the triggers
  }, [readingOlder, olderLeft, olderFailed, olderPages]);
  const headline = useNoticeHeadline();
  const reportWords = useReportWords();
  const runWords = useRunWords();
  const box = useRef<HTMLTextAreaElement>(null);
  // Cards follow the lines on screen: older actions are read until they reach back to the oldest line shown.
  const found = acts.actions;
  const oldestLine = stored[0]?.createdAt;
  const oldestAction = found.reduce<string | undefined>((o, a) => (o === undefined || a.createdAt < o ? a.createdAt : o), undefined);
  const wantMore = !!oldestLine && !!oldestAction && oldestAction > oldestLine;
  const { hasNextPage: moreActions, isFetchingNextPage: loadingActions, fetchNextPage: nextActions } = acts;
  useEffect(() => {
    if (wantMore && moreActions && !loadingActions) void nextActions();
  }, [wantMore, moreActions, loadingActions, nextActions]);
  // What a tap came to, said once (the card's buttons are gone by then).
  const [said, setSaid] = useState({ words: "", n: 0 });
  const say = (words: string) => setSaid((last) => ({ words, n: last.n + 1 }));
  const grouped = byMessage(found);
  const reports = reportLines(stored);
  useSaidReports(reports, say);
  // One main button: the oldest action still waiting for a tap on a card of its own (candidates of a choice are equals).
  const primaryId = stored.flatMap((m) => singles(grouped.get(m.id) ?? [])).sort((a, b) => a.cursor - b.cursor)
    .find((a) => a.status === "pending_confirmation" && !destructive(a))?.id;
  const lines: ChatMessage[] = stored.map((m) => {
    const cards = grouped.get(m.id);
    const own = decorate?.(m);
    const mine = m.role === "user" && m.authorId === userId;
    const name = m.role === "user" ? (mine ? t("projectChat.you") : t("projectChat.someone")) : undefined;
    // "uncovered" is a platform line without a card of its own: its text, as it is.
    const notice = m.role !== "user" && !!m.code && m.code !== "uncovered";
    // KIN-705: a report's progress and files. A platform line about a report is the card itself; any other line keeps
    // its words and has what it carries under them.
    const attached = m.role !== "user" && m.code !== "withheld" && (!!m.report || !!m.files?.length);
    const latest = !!m.report && reports.get(m.report.id) === m;
    const card = attached && <MessageReport message={m} latest={latest} projectId={projectId} />;
    // The files a person sent with the message: names are their text, drawn as text; a message may be files alone.
    const sent = m.role === "user" && m.attachments?.length ? m.attachments : undefined;
    const below = sent ? <>{own?.under}<SentFiles files={sent} url={(id) => chatFileUrl(projectId, id)} /></> : own?.under;
    const words = m.text || (sent ?? []).map((a) => a.name).join(", ");
    return {
      ...own,
      under: cards || (card && !notice)
        ? <>{below}{!notice && card}{cards && <ActionCards actions={cards} projectId={projectId} projects={projects} primaryId={primaryId} stale={acts.stale} onSaid={say} />}</>
        : below,
      id: m.id,
      author: m.role === "system" ? "notice" : m.role === "user" ? "user" : "agent",
      authorName: name,
      other: m.role === "user" && !mine,
      say: m.role === "user" && !mine ? t("taskFeed.saidBy", { name: t("projectChat.someone"), text: short(words, 100) }) : undefined,
      text: notice ? (card && m.report ? reportWords(m.report, latest, m.params?.untrusted?.title) : headline(m)) : words,
      // `breaks`: a line of the answer stays a line, as the plain text showed it.
      body: notice ? (m.report ? card : <><Notice message={m} projectId={projectId} projects={projects} />{card}</>) : answers(m) ? <Markdown text={m.text} breaks /> : <p className="chat-plain-text">{m.text}</p>,
      by: { id: m.role === "user" ? (m.authorId ?? m.id) : m.role, name: name ?? t("projectChat.orchestrator"), at: m.createdAt },
    };
  });
  // A platform word that already says what to do about the wait stands last: it is not said twice.
  const last = stored.at(-1);
  const waitSaid = last?.code === "run_failed" && !!last.params?.retrying;
  const taken = new Set([...stored.map((m) => m.id), "working"]);
  const steps = run?.tools?.calls.length ? <ProjectStream tools={run.tools} capped={run.capped} running={run.running} /> : null;
  // What a finished run did stays as a quiet block; it is not an answer, so it is not announced as one.
  const stream: ChatMessage[] = run?.runId && !working && !reply && steps
    ? [{ id: `stream-${run.runId}`, author: "notice", text: "", body: steps }]
    : EMPTY;
  const all = [...lines, ...[...stream, ...tail].filter((x) => !taken.has(x.id)), ...waits.lines];
  if (waiting || reply) {
    // One line from the question to the answer, under one id: said once, and nothing moves when the run appears.
    const text = working || reply ? runWords(run!, everywhere) : t("projectChat.waiting");
    all.push({
      id: "working",
      author: "agent",
      text,
      streaming: true,
      status: text,
      // The words stand where the stored answer will, with its line over them: nothing moves when it takes their place.
      by: reply && { id: "assistant", name: t("projectChat.orchestrator"), at: reply.at },
      body: working || reply
        ? (
          <div className="stack">
            {reply && <Markdown text={reply.text} breaks streaming />}
            {working && (
              <RunLine key={run!.runId} projectId={projectId} run={run!}
                onStopped={(over) => {
                  if (over) say(t("projectChat.run.over"));
                  box.current?.focus();
                }} />
            )}
            {working && !waitSaid && <RunTodo run={run!} />}
            {steps}
          </div>
        )
        : <div className="row run-line"><p className="line run-line-words muted">{text}</p></div>,
    });
  }

  // By person and project: the chat is taken down when another project's stands in its place (KIN-579), the draft is not.
  const place = everywhere ? `${userId}/chat/orchestrator` : `${userId}/chat/project/${projectId}`;
  const title = t(everywhere ? "projectChat.main.title" : "projectChat.title");
  const history = t(everywhere ? "projectChat.main.history" : "projectChat.history");
  const draft = useDraft(place);
  // The files of a message that waited and was taken back: they return to the field with its words.
  const [returned, setReturned] = useState<{ place: string; files: ChatAttachment[] }>();
  const unsent = useUnsent(place, draft, box, (e) => errorMessage(t, e), (m) => m.files && setReturned({ place, files: m.files }));
  if (unsent.line) all.push(unsent.line);
  const first = managed?.[0]?.name;
  const suggestions = everywhere ? [
    { id: "waits", icon: queuesIcon, title: t("projectChat.main.suggest.waitsTitle"), text: t("projectChat.main.suggest.waitsText") },
    { id: "status", icon: tasksIcon, title: t("projectChat.main.suggest.nowTitle"), text: t("projectChat.main.suggest.nowText") },
    { id: "new", icon: addIcon, title: t("projectChat.main.suggest.newTitle"), text: `${first ? t("projectChat.main.suggest.newIn", { project: first }) : t("projectChat.main.suggest.newText")} ` },
    { id: "task", icon: stepsIcon, title: t("projectChat.main.suggest.taskTitle"), text: `${t("projectChat.main.suggest.taskText")} ` },
  ] : [
    { id: "status", icon: tasksIcon, title: t("projectChat.suggest.statusTitle"), text: t("projectChat.suggest.statusText") },
    { id: "new", icon: addIcon, title: t("projectChat.suggest.newTitle"), text: `${t("projectChat.suggest.newText")} ` },
    { id: "split", icon: stepsIcon, title: t("projectChat.suggest.splitTitle"), text: `${t("projectChat.suggest.splitText")} ` },
  ];
  const pick = (text: string) => {
    draft.setText(text);
    box.current?.focus();
  };
  const empty = !draft.text.trim(); // a suggestion never replaces typed or restored words

  const keepPlace = useKeptLog(place, !!data && !reading);
  if (gone && onUnavailable) return null;
  return (
    <section className={screen ? "chat-column project-chat project-chat-screen" : "chat-column project-chat"} aria-label={title} ref={keepPlace.ref} onScrollCapture={keepPlace.onScroll}>
      {everywhere ? <h2 className="chat-scope">{t("projectChat.main.scope")}</h2> : (
        <p className="row chat-scope">
          <Link className="tap-link chat-task-link line" to="/" state={{ view: "chat" }}>
            <Icon of={backIcon} size={16} />
            <span>{t("projectChat.allProjects")}</span>
          </Link>
          {named && <span className="chat-scope-name">{t("projectChat.scopeProject", { name: clip(named, 80) })}</span>}
        </p>
      )}
      {!failed && <WorkStatus projectId={projectId} projects={projects} waiting={waits.mine} waitingKnown={waits.known} paused={paused} />}
      {q.isPending || reading ? (
        <Skeleton variant="card" />
      ) : failed ? (
        <ErrorState message={isApiError(q.error, "not_found") ? t(everywhere ? "projectChat.main.unavailable" : "projectChat.unavailable") : errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <>
          {all.length === 0 && !q.hasNextPage ? (
            <ChatWelcome title={t("projectChat.welcome")} text={t(everywhere ? "projectChat.main.empty" : "projectChat.empty")} suggestionsLabel={t("projectChat.suggest.label")} suggestions={suggestions} onPick={empty ? pick : undefined} />
          ) : <MessageList label={history} messages={all} before={q.hasNextPage ? (
            <Button className="project-chat-older" variant="secondary" size="md" loading={q.isFetchingNextPage}
              onClick={({ currentTarget }) => {
                olderIn.current = currentTarget.closest<HTMLElement>("[role=log]");
                void q.fetchNextPage();
              }}>{t("projectChat.older")}</Button>
          ) : undefined} />}
        </>
      )}
      {/* A chat that could not be read yet still shows what waits to go into it. */}
      {(!data || reading) && unsent.line && <MessageList label={history} messages={[unsent.line]} />}
      <output className="visually-hidden">{said.words && <span key={said.n}>{said.words}</span>}</output>
      {everywhere && run?.uncovered?.length ? <Uncovered list={run.uncovered} /> : null}
      <Sender key={place} projectId={projectId} draft={draft} unsent={unsent} box={box} returned={returned?.place === place ? returned.files : undefined} />
    </section>
  );
}

/** Where each chat was being read, while the app is open. A chat read at its end has none: it opens at the end. */
const places = new Map<string, number>();

/** KIN-658: leaving for a task or another chat and coming back finds the chat where it was read. */
function useKeptLog(place: string, ready: boolean) {
  const ref = useRef<HTMLElement>(null);
  const restored = useRef(false);
  useLayoutEffect(() => {
    if (!ready || restored.current) return;
    restored.current = true;
    const log = ref.current?.querySelector("[role=log]");
    const top = places.get(place);
    if (log && top !== undefined) log.scrollTop = top;
  }, [ready, place]);
  const onScroll = (e: UIEvent) => {
    const el = e.target as HTMLElement;
    if (el.getAttribute("role") !== "log" || !restored.current) return;
    if (el.scrollHeight - el.scrollTop - el.clientHeight <= 1) places.delete(place);
    else places.set(place, el.scrollTop);
  };
  return { ref, onScroll };
}

/**
 * The chat's field. With the server's limits (useChatFileLimits) it takes files too: by its button, by drop and by
 * paste. Each is uploaded as the person's draft and goes with the next message, which may be files alone.
 */
function Sender({ projectId, draft, unsent, box, returned }: {
  projectId: ChatScope;
  draft: ChatDraft;
  unsent: ReturnType<typeof useUnsent>;
  box: RefObject<HTMLTextAreaElement | null>;
  /** The files of a message taken back from waiting. */
  returned?: ChatAttachment[];
}) {
  const { t, i18n } = useTranslation();
  const post = usePostProjectMessage();
  const paused = usePaused(); // off screen: nothing is sent by a key that still reaches the field
  const qc = useQueryClient();
  const { text, setText } = draft;
  const [failed, setFailed] = useState<string | undefined>();
  const limits = useChatFileLimits(projectId).data;
  const store = useMemo(() => chatFiles(projectId), [projectId]);
  const att = useDraftFiles(store, limits);
  const { back } = att;
  useEffect(() => {
    if (returned) back(returned);
  }, [returned, back]);
  // The limit is the server's, in UTF-8 bytes; the person hears of it only near it, in characters of the kind they type.
  const size = bytes(text.trim());
  const near = size > MAX_BYTES * NEAR;
  const over = size > MAX_BYTES;
  const characters = near ? Math.abs(MAX_BYTES - size) / (size / [...text.trim()].length) : 0;
  const commands = useCommandMenu(projectId, text, setText, box);
  const send = (value: string) => {
    if (paused) return;
    const wrong = att.busy ? t("planDiscussion.attachments.stillUploading")
      : att.failed ? t("planDiscussion.attachments.removeFailedFirst")
      : !value && att.ids.length === 0 ? t("projectChat.emptyMessage")
      : bytes(value) > MAX_BYTES ? t("projectChat.tooLong") : undefined;
    setFailed(wrong);
    if (wrong) {
      box.current?.focus();
      return;
    }
    const ids = att.ids;
    const files = att.items.flatMap((i) => i.attachment ?? []);
    // The promise, not the callbacks of mutate(): those are dropped when the chat is taken down while the words are on their way.
    unsent.send(value, {
      post: (requestKey, signal) => post.mutateAsync({ projectId, text: value, requestKey, attachments: ids.length ? ids : undefined, signal }),
      // The orchestrator acts on what it is told: "merge it" may mean something else after an answer nobody has read.
      mark: () => {
        const seen = new Set(oldestFirst(qc.getQueryData<InfiniteData<ProjectChatPage>>(keys.chat(projectId))?.pages).map((m) => m.id));
        return async (tried, requestKey) => noNews(seen, (await readNewest(projectId)).messages, requestKey, tried);
      },
    }, ids.length ? { files } : undefined).then(
      (done) => {
        if (done !== undefined) att.sent(ids); // gone, or waiting with their message
      },
      // The text and the files stay: nothing is lost. A draft the server no longer has is said as what it is.
      (err: unknown) => setFailed(isApiError(err, "unknown_attachment") ? t("projectChat.filesGone") : unsent.say(err)),
    );
  };
  // A change of the files makes it another message, with a key of its own (as in the plan chat).
  const attachments = limits && {
    onFiles: (picked: File[]) => {
      draft.renew();
      att.add(picked);
    },
    hint: filesHint(t, limits, i18n.language),
    children: <DraftFiles items={att.items} disabled={unsent.sending} onRemove={(key) => {
      draft.renew();
      att.remove(key);
    }} />,
  };
  return (
    <>
      <FormAlert message={failed} />
      {unsent.status}
      <DraftNotice draft={draft} files={!!limits} onDiscard={() => box.current?.focus()} />
      <Composer ref={box} attachments={attachments} label={t("projectChat.label")} placeholder={t("projectChat.placeholder")} near={near} over={over}
        counter={near ? t(over ? "projectChat.over" : "projectChat.left", { n: over ? Math.ceil(characters) : Math.floor(characters) }) : undefined}
        value={text} onChange={setText} onSend={send} sending={unsent.sending} suggest={commands} sendEmpty quiet />
    </>
  );
}
