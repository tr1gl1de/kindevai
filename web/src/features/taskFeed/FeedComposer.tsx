import { lazy, Suspense, useEffect, useMemo, useRef, useState, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api } from "../../api/client";
import type { DiscussionThread, TaskDetail } from "../../api/types";
import { Composer } from "../../ui/Composer";
import { FormAlert } from "../../ui/feedback";
import { useNotify } from "../../ui/notify";
import { Segmented } from "../../ui/Segmented";
import { SETTLE_MS } from "../../ui/settle";
import { readThread, threadKey } from "../planDiscussion/api";
import { DraftFiles, filesHint, useDraftAttachments } from "../planDiscussion/Attachments";
import { DraftNotice } from "../request/DraftNotice";
import { noNews, type Sending, type Unsent } from "../request/unsent";
import type { ChatDraft } from "../request/useDraft";
import type { useUnsent } from "../request/useUnsent";
import { keys as taskKeys, path as taskPath } from "../tasks/queries";
import { usePaused } from "../thinking/paused";
import { modesOf, movedTo, useSay, useSaying, type Said, type Talk, type TalkKind } from "./api";
import type { Answering } from "./FeedField";
import { readNotes } from "./notesApi";

const InterruptConfirm = lazy(() => import("./InterruptConfirm").then((m) => ({ default: m.InterruptConfirm })));

/** The length of a message is told from this share of its limit on; the messages that may still be sent, when so few are left. */
const NEAR = 0.8;
const FEW = 5;
const few = (b?: { used: number; max: number }) => !!b && b.max > 0 && b.max - b.used <= FEW;
/** Whether another attempt comes, which would read an instruction, is not known then. */
const STANDS = ["BLOCKED", "VERIFYING"];

/** What works on the task now, which an instruction to the agent is written for: the plan, the run and its attempts. */
const runOf = (d: TaskDetail | undefined) =>
  d && JSON.stringify([["RUNNING", "VERIFYING", "BLOCKED"].includes(d.task.state), d.task.planRevision, d.execution?.id,
    (d.execution?.steps ?? []).flatMap((s) => (s.attempts.at(-1)?.state === "RUNNING" ? [s.id, s.attempts.at(-1)!.fence] : []))]);

/**
 * The one field of a task's feed. Its head offers what a message can be now (KIN-422), in the server's word (`talk`), and
 * the line beside Send says what that does. It is sent as that, and the server refuses it if that is over by then, so it
 * never arrives as something else. The words stay in the field until the server has them.
 */
export function FeedComposer({ d, talk, kind, onChoose, onSent, plan, draft, unsent, box, failure, onFailure, returned, answering }: {
  d: TaskDetail;
  talk: Talk;
  /** What a message is now: the person's choice, else the server's default. */
  kind?: TalkKind;
  onChoose: (kind: TalkKind) => void;
  /** The message has left the field: its choice went with it. */
  onSent: () => void;
  plan?: DiscussionThread;
  draft: ChatDraft;
  unsent: ReturnType<typeof useUnsent>;
  box: RefObject<HTMLTextAreaElement | null>;
  failure?: string;
  onFailure: (words: string | undefined) => void;
  /** The message that was taken back: its files, and what it was written as. */
  returned?: Unsent;
  answering: Answering;
}) {
  const { t, i18n } = useTranslation();
  const taskId = d.task.id;
  const qc = useQueryClient();
  const post = useSay(taskId);
  const saying = useSaying(taskId);
  const paused = usePaused(); // off screen: nothing is sent by a key that still reaches the field
  const notify = useNotify();
  const { text, setText } = draft;
  const modes = modesOf(talk);
  const mode = modes.find((m) => m.kind === kind);
  const answer = kind && answering[kind];
  // The words an interrupt is asked about; gone when there is nothing left to interrupt.
  const [asking, setAsking] = useState<string>();
  if (asking !== undefined && kind !== "interrupt") setAsking(undefined);
  // The closed mode that was pressed: its reason stands where the mode's line does, until something else is done.
  const [closed, setClosed] = useState<TalkKind>();
  const why = modes.find((m) => m.kind === closed)?.because;

  // Files belong to the plan discussion only; those uploaded wait there while a message is something else.
  const away = unsent.waiting?.files;
  const drafts = useMemo(() => plan?.drafts?.filter((a) => !away?.some((f) => f.id === a.id)), [plan?.drafts, away]);
  const files = useDraftAttachments(taskId, plan?.attachmentLimits, drafts);
  const { back } = files;
  useEffect(() => {
    if (returned?.files) back(returned.files);
  }, [returned, back]);

  // The task may move on under the writer: said in words once, not only by the changed head. The words were written for what
  // the field said when they were begun (kept with the draft), or, for a message that was taken back, for what it was sent as.
  const [writtenAs, setWrittenAs] = useState<TalkKind>();
  const writing = text.trim() !== "";
  const written = !writing ? undefined : (draft.as ?? writtenAs ?? kind);
  if (written !== writtenAs) setWrittenAs(written);
  const changed = written !== undefined && written !== kind;
  // What the person was told the words would go as now: only a press after that sends them so.
  const told = useRef<{ kind?: TalkKind; at: number }>(undefined);
  useEffect(() => {
    if (told.current?.kind !== kind) told.current = undefined;
  }, [kind]);
  /** Says it at the first press, and sends nothing. A press right after it was a double one, or a key held down. */
  const mustRead = () => {
    if (!changed) return false;
    const now = performance.now();
    const read = !!told.current && told.current.kind === kind && now - told.current.at >= SETTLE_MS;
    if (!read) told.current = { kind, at: now };
    return !read;
  };

  const mark = (as: TalkKind): Sending["mark"] => {
    if (as === "question") return undefined; // it means the same whenever it is asked
    if (as === "plan") {
      // Written about the plan and the answers on screen: not for others that came meanwhile.
      return () => {
        const seen = new Set((qc.getQueryData<DiscussionThread>(threadKey(taskId)) ?? plan)?.messages.map((m) => m.id));
        return async (tried, requestKey) => noNews(seen, (await readThread(taskId)).messages, requestKey, tried);
      };
    }
    // The next attempt reads it: if another one works by now, the words may be about something that is over.
    return () => {
      const run = runOf(qc.getQueryData<TaskDetail>(taskKeys.one(taskId)));
      return async (tried, requestKey) => {
        if (runOf(await api<TaskDetail>("GET", taskPath(taskId))) === run) return true;
        // Arrived already: sending it again gives that one back.
        return tried && !!requestKey && (await readNotes(taskId)).notes.some((n) => n.requestKey === requestKey);
      };
    };
  };

  const count = [...text.trim()].length; // characters, as the server counts
  const max = mode?.maxMessageChars ?? talk.maxMessageChars;
  const send = (value: string) => {
    if (paused || !kind || unsent.sending) return;
    if (mustRead()) {
      onFailure(t("taskFeed.pressAgain", { now: t(`taskFeed.becomes_${kind}`) }));
      return;
    }
    const carried = kind === "plan" ? files.ids : [];
    const wrong = kind === "plan" && files.busy ? t("planDiscussion.attachments.stillUploading")
      : kind === "plan" && files.failed ? t("planDiscussion.attachments.removeFailedFirst")
      : !value && carried.length === 0 ? t("workbench.noteEmpty")
      : [...value].length > max ? t("taskFeed.limits.message_too_long", { limit: max }) : undefined;
    onFailure(wrong);
    if (wrong) {
      box.current?.focus();
      return;
    }
    if (kind === "interrupt") setAsking(value);
    else go(value, kind);
  };
  const interrupted = (r: Said) => {
    if (r.interrupted) notify(t(`tasks.interruptDone_${r.interrupted.status}`));
  };
  const go = (value: string, as: TalkKind) => {
    const carried = as === "plan" ? files.ids : [];
    const list = as === "plan" ? files.items.flatMap((i) => i.attachment ?? []) : undefined;
    // The promise, not the callbacks of mutate(): those are dropped when the feed is taken down while the words are out.
    // The key is of the words, not of the kind or of the files the server took: tried again, it gives the first one back.
    unsent.send(value, {
      post: (requestKey, signal) => post.mutateAsync({ taskId, as, text: value, requestKey, attachments: carried, signal }).then(interrupted),
      mark: mark(as),
    }, { files: list, as }).then(
      (done) => {
        if (done === undefined) return;
        onSent();
        if (carried.length) files.sent(carried); // gone, or waiting with their message
      },
      (e: unknown) => {
        const now = movedTo(e)?.now;
        if (now) told.current = { kind: now, at: performance.now() }; // the refusal says it
        onFailure(unsent.say(e));
      },
    );
  };

  if (!kind || !mode) return <><p className="muted">{t("taskFeed.readOnly")}</p>{unsent.status}</>;
  const left = files.items.length;
  const choice = modes.filter((m) => !m.because).length > 1;
  const does = t(kind === "note" && STANDS.includes(d.task.state) ? "taskFeed.does_note_held" : `taskFeed.does_${kind}`);
  // One thing alone can be sent: the reason stands in sight. The same one is said once.
  const reasons = choice ? [] : [...new Set([talk.because, ...modes.map((m) => m.because)])].filter((x) => x !== undefined);
  const used = mode.messages && kind !== "question" && few(mode.messages) ? t(kind === "plan" ? "taskFeed.used_plan" : "taskFeed.used_note", { ...mode.messages }) : undefined;
  const hour = talk.retryAfterSec ? t("taskFeed.hourOver", { minutes: Math.max(1, Math.ceil(talk.retryAfterSec / 60)) })
    : few(talk.hour) ? t("taskFeed.hourUsed", { ...talk.hour }) : undefined;
  const notes = [...reasons.map((r) => t(`taskFeed.because_${r}`)), used, hour, kind !== "plan" && left > 0 ? t("taskFeed.filesStay", { count: left }) : undefined].filter(Boolean);
  const over = count > max;
  return (
    <>
      <FormAlert message={failure} />
      {unsent.status}
      <output className={changed && !failure ? "small task-feed-changed" : "visually-hidden"}>
        {changed && !failure ? t("taskFeed.changed", { now: t(`taskFeed.becomes_${kind}`) }) : ""}
      </output>
      <DraftNotice draft={draft} files={kind === "plan" && !!plan?.attachmentLimits} onDiscard={() => box.current?.focus()} />
      <Composer ref={box} label={t("taskFeed.field")} placeholder={t(`taskFeed.placeholder_${kind}`)} sendLabel={t(`taskFeed.send_${kind}`)}
        sendIcon={choice} hint={<span className={why ? "task-feed-why" : undefined}>{why ? t(`taskFeed.because_${why}`) : does}</span>}
        effect={(choice || notes.length > 0) && (
          <div className="task-feed-effect">
            {choice && (
              <Segmented fill className="task-feed-modes" label={t("taskFeed.modes")} hideLegend value={kind}
                options={modes.map((m) => ({ value: m.kind, label: t(`taskFeed.mode_${m.kind}`), unavailable: m.because && t(`taskFeed.because_${m.because}`) }))}
                onUnavailable={setClosed} onChange={(as) => {
                  setClosed(undefined);
                  onFailure(undefined);
                  onChoose(as);
                }} />
            )}
            {notes.map((n) => <p key={n}>{n}</p>)}
          </div>
        )}
        value={text} onChange={(next) => {
          if (failure) onFailure(undefined);
          setClosed(undefined);
          setText(next);
        }}
        counter={count > max * NEAR ? t("planDiscussion.counter", { n: count, max }) : undefined} near={count > max * NEAR} over={over}
        onSend={send} sending={unsent.sending || saying} streaming={!!answer} onStop={answer?.stop} sendEmpty quiet // KIN-277: the page's one main button is its next step or decision
        attachments={kind === "plan" && plan?.attachmentLimits ? {
          onFiles: (picked) => {
            draft.renew();
            files.add(picked);
          },
          hint: filesHint(t, plan.attachmentLimits, i18n.language),
          children: <DraftFiles items={files.items} onRemove={(key) => {
            draft.renew();
            files.remove(key);
          }} disabled={unsent.sending} />,
        } : undefined} />
      <output className="visually-hidden">{why ? t(`taskFeed.because_${why}`) : ""}</output>
      {asking !== undefined && (
        <Suspense fallback={null}>
          <InterruptConfirm stops={mode.stops ?? []} onCancel={() => setAsking(undefined)} onConfirm={() => {
            setAsking(undefined);
            go(asking, "interrupt");
          }} />
        </Suspense>
      )}
    </>
  );
}
