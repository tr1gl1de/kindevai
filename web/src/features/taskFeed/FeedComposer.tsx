import { useEffect, useMemo, useRef, useState, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api } from "../../api/client";
import type { DiscussionAttachment, DiscussionThread, TaskDetail } from "../../api/types";
import { Composer } from "../../ui/Composer";
import { FormAlert } from "../../ui/feedback";
import { Icon } from "../../ui/Icon";
import { editIcon, helpIcon, planIcon } from "../../ui/icons";
import { readThread, threadKey } from "../planDiscussion/api";
import { DraftFiles, filesHint, useDraftAttachments } from "../planDiscussion/Attachments";
import { DraftNotice } from "../request/DraftNotice";
import { noNews, type Sending } from "../request/unsent";
import { newRequestKey } from "../request/requestKey";
import type { ChatDraft } from "../request/useDraft";
import type { useUnsent } from "../request/useUnsent";
import { keys as taskKeys, path as taskPath } from "../tasks/queries";
import { usePaused } from "../thinking/paused";
import { useSay, type Talk, type TalkKind } from "./api";
import { readNotes } from "./notesApi";

const ICON = { question: helpIcon, note: editIcon, plan: planIcon };
/** A limit is told from here on, before it is hit; the plan discussion's, which is small, always. */
const NEAR = 0.8;
const near = (b?: { used: number; max: number }) => !!b && b.max > 0 && b.used >= b.max * NEAR;

/** What works on the task now, which an instruction to the agent is written for: the plan, the run and its attempts. */
const runOf = (d: TaskDetail | undefined) =>
  d && JSON.stringify([["RUNNING", "VERIFYING", "BLOCKED"].includes(d.task.state), d.task.planRevision, d.execution?.id,
    (d.execution?.steps ?? []).flatMap((s) => (s.attempts.at(-1)?.state === "RUNNING" ? [s.id, s.attempts.at(-1)!.fence] : []))]);

/**
 * The one field of a task's feed. Its head says what a message does now, in the server's word (`talk`): it is sent as
 * that, and the server refuses it if that is over by then, so it never arrives as something else. The words stay in the
 * field until the server has them. The head is also the place for a choice of modes (KIN-422).
 */
export function FeedComposer({ d, talk, plan, draft, unsent, box, words, failure, onFailure, returned, again, busy, onStop }: {
  d: TaskDetail;
  talk: Talk;
  plan?: DiscussionThread;
  draft: ChatDraft;
  unsent: ReturnType<typeof useUnsent>;
  box: RefObject<HTMLTextAreaElement | null>;
  words: (e: unknown) => string;
  failure?: string;
  onFailure: (words: string | undefined) => void;
  /** The files of a message that was taken back. */
  returned?: { files: DiscussionAttachment[] };
  /** "Ask again" under an answer: a question of its own, the field's words stay. */
  again?: { text: string; n: number };
  /** An answer of this kind is still being written: one at a time. */
  busy: boolean;
  onStop?: () => void;
}) {
  const { t, i18n } = useTranslation();
  const taskId = d.task.id;
  const qc = useQueryClient();
  const post = useSay();
  const paused = usePaused(); // off screen: nothing is sent by a key that still reaches the field
  const kind = talk.kind;
  const { text, setText } = draft;

  // Files belong to the plan discussion only; those uploaded wait there while a message is something else.
  const away = unsent.waiting?.files;
  const drafts = useMemo(() => plan?.drafts?.filter((a) => !away?.some((f) => f.id === a.id)), [plan?.drafts, away]);
  const files = useDraftAttachments(taskId, plan?.attachmentLimits, drafts);
  const { back } = files;
  useEffect(() => {
    if (returned) back(returned.files);
  }, [returned, back]);

  // The task may move on under the writer: said in words once, not only by the changed head.
  const [writtenAs, setWrittenAs] = useState<TalkKind | "" | undefined>();
  const writing = text.trim() !== "";
  if (writing && writtenAs === undefined) setWrittenAs(kind);
  if (!writing && writtenAs !== undefined) setWrittenAs(undefined);
  const changed = writing && writtenAs !== undefined && writtenAs !== kind;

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
  const max = talk.maxMessageChars;
  const send = (value: string) => {
    if (paused || !kind || unsent.sending) return;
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
    const as = kind;
    const list = kind === "plan" ? files.items.flatMap((i) => i.attachment ?? []) : undefined;
    // The promise, not the callbacks of mutate(): those are dropped when the feed is taken down while the words are out.
    // The key is of the words, not of the kind: tried again as something else, the server still gives the first one back.
    unsent.send(value, {
      post: (requestKey, signal) => post.mutateAsync({ taskId, as, text: value, requestKey, attachments: carried, signal }),
      mark: mark(as),
    }, { sent: carried.length ? `${carried.join()}\n${value}` : value, files: list, as }).then(
      (done) => {
        if (done === undefined) return;
        if (carried.length) files.sent(carried); // gone, or waiting with their message
      },
      (e: unknown) => onFailure(unsent.say(e)),
    );
  };

  const asked = useRef(again?.n);
  const askKey = useRef<{ text: string; key: string }>(undefined);
  const asking = useRef(false);
  useEffect(() => {
    if (!again || again.n === asked.current) return;
    asked.current = again.n;
    if (asking.current) return;
    asking.current = true;
    onFailure(undefined);
    // The same key while the same question is tried again after a lost answer.
    askKey.current = askKey.current?.text === again.text ? askKey.current : { text: again.text, key: newRequestKey() };
    post.mutateAsync({ taskId, as: "question", text: again.text, requestKey: askKey.current.key })
      .then(() => {
        askKey.current = undefined;
      }, (e: unknown) => onFailure(words(e)))
      .finally(() => {
        asking.current = false;
      });
  });

  if (!kind) return <><p className="muted">{t("taskFeed.readOnly")}</p>{unsent.status}</>;
  const left = files.items.length;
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
        effect={
          <div className="task-feed-effect" data-kind={kind}>
            <Icon of={ICON[kind]} size={16} />
            <div>
              <p className="task-feed-does">{talk.because && <>{t(`taskFeed.because_${talk.because}`)} </>}{t(`taskFeed.does_${kind}`)}</p>
              {talk.messages && kind !== "question" && (kind === "plan" || near(talk.messages)) && <p>{t(`taskFeed.used_${kind}`, { ...talk.messages })}</p>}
              {talk.retryAfterSec ? <p>{t("taskFeed.hourOver", { minutes: Math.max(1, Math.ceil(talk.retryAfterSec / 60)) })}</p>
                : near(talk.hour) && <p>{t("taskFeed.hourUsed", { ...talk.hour })}</p>}
              {kind !== "plan" && left > 0 && <p>{t("taskFeed.filesStay", { count: left })}</p>}
            </div>
          </div>
        }
        value={text} onChange={(next) => {
          if (failure) onFailure(undefined);
          setText(next);
        }}
        counter={count > max * NEAR ? t("planDiscussion.counter", { n: count, max }) : undefined} near={count > max * NEAR} over={over}
        onSend={send} sending={unsent.sending || post.isPending} streaming={busy} onStop={onStop} sendEmpty quiet // KIN-277: the page's one main button is its next step or decision
        attachments={kind === "plan" && plan?.attachmentLimits ? {
          onFiles: files.add,
          hint: filesHint(t, plan.attachmentLimits, i18n.language),
          children: <DraftFiles items={files.items} onRemove={files.remove} disabled={unsent.sending} />,
        } : undefined} />
    </>
  );
}
