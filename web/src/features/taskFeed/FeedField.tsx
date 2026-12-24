import { useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type ReactNode, type Ref, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import type { DiscussionThread, TaskDetail } from "../../api/types";
import { codeFileIcon, helpIcon, tasksIcon } from "../../ui/icons";
import { ChatWelcome } from "../../ui/MessageList";
import { newRequestKey } from "../request/requestKey";
import { takeLeft } from "../request/textDrafts";
import { leftAt, type Unsent } from "../request/unsent";
import { useDraft, type ChatDraft } from "../request/useDraft";
import { useUnsent } from "../request/useUnsent";
import { kindNow, openKinds, useSay, type Talk, type TalkKind } from "./api";
import { FeedComposer } from "./FeedComposer";
import type { AgentNote } from "./notesApi";

/** What the history asks of the field. */
export interface FeedFieldHandle {
  /** Puts a message back into it, to change and send anew. */
  edit: (text: string, as: TalkKind) => void;
  /** Takes the message that waits back into it. */
  back: () => void;
  /** Asks a question again, on its own: the field's words stay. */
  ask: (text: string) => void;
}

/** Of a kind that is being answered, with what stops it for who may. */
export type Answering = Partial<Record<TalkKind, { stop?: () => void }>>;

/** Words begun in the fields that stood here before (KIN-580 keeps them a day), taken once into the one field. */
function useOldDrafts(userId: string, taskId: string, draft: ChatDraft) {
  const now = useRef(draft);
  useEffect(() => {
    now.current = draft;
  });
  useEffect(() => {
    if (!userId) return;
    for (const as of ["note", "plan"] as const) {
      const old = `${userId}/chat/${as}/${taskId}`;
      for (const place of [old, leftAt(old)]) {
        const m = takeLeft(place, true);
        if (m?.text) now.current.putBack({ ...m, as, sent: m.sent?.replace(/^\n/, "") }, true);
      }
    }
  }, [userId, taskId]);
}

/**
 * The words being written about a task, and what an empty chat offers to begin with. Apart from the history (TaskFeed), so
 * that a key pressed here draws this field alone. `children` stands in the field's place while it is not known what a
 * message does.
 */
export function FeedField({ ref, box, place, d, userId, talk, plan, notes, words, failure, onFailure, empty, answering, onKind, children }: {
  ref: Ref<FeedFieldHandle>;
  box: RefObject<HTMLTextAreaElement | null>;
  place: string;
  d: TaskDetail;
  userId: string;
  talk?: Talk;
  plan?: DiscussionThread;
  notes?: AgentNote[];
  words: (e: unknown) => string;
  failure?: string;
  onFailure: (words: string | undefined) => void;
  /** Nothing was said or done yet. */
  empty: boolean;
  /** The answers that are still being written, by kind: one at a time of each. */
  answering: Answering;
  /** What the field sends now: the person's choice, else the server's word. */
  onKind: (kind: TalkKind | undefined) => void;
  children?: ReactNode;
}) {
  const { t } = useTranslation();
  const taskId = d.task.id;
  // The choice is for one message (KIN-422): it goes with it, and when it is not allowed any more. Words that were begun
  // keep theirs with the draft.
  const [picked, setPicked] = useState<TalkKind>();
  if (picked && talk && !openKinds(talk).includes(picked)) setPicked(undefined);
  const draft = useDraft(place, talk && kindNow(talk, picked));
  const kind = talk && kindNow(talk, draft.text.trim() ? draft.as : picked);
  useLayoutEffect(() => onKind(kind), [onKind, kind]);
  useOldDrafts(userId, taskId, draft);
  const [returned, setReturned] = useState<Unsent>();
  const unsent = useUnsent(place, draft, box, words, setReturned);

  // An interrupt whose answer was lost, here or before a reload, had arrived when its own key is among the stored notes. That
  // alone tells it: anything else leaves the words here, and sending them asks again.
  useEffect(() => {
    const key = draft.as === "interrupt" && !unsent.sending ? draft.keySent() : undefined;
    if (!key || !notes?.some((n) => n.requestKey === key)) return;
    draft.delivered(draft.text.trim());
    // oxlint-disable-next-line react/set-state-in-effect -- the server's list answers for a send that got no answer
    setPicked(undefined);
    onFailure(undefined);
  }, [draft, notes, unsent.sending, onFailure]);

  const post = useSay(taskId);
  const askKey = useRef<{ text: string; key: string }>(undefined);
  const asking = useRef(false);
  const ask = (text: string) => {
    if (asking.current) return;
    asking.current = true;
    onFailure(undefined);
    // The same key while the same question is tried again after a lost answer.
    askKey.current = askKey.current?.text === text ? askKey.current : { text, key: newRequestKey() };
    post.mutateAsync({ taskId, as: "question", text, requestKey: askKey.current.key })
      .then(() => {
        askKey.current = undefined;
      }, (e: unknown) => onFailure(words(e)))
      .finally(() => {
        asking.current = false;
      });
  };
  const put = (text: string, as: TalkKind) => {
    draft.putBack({ text, as });
    box.current?.focus();
  };
  useImperativeHandle(ref, () => ({ edit: put, back: unsent.cancel, ask }));

  const about = kind === "interrupt" ? "note" : kind; // both speak to the agent that works
  return (
    <>
      {empty && (
        <ChatWelcome title={about && t(`taskFeed.welcome_${about}`)} text={t(about ? `taskFeed.empty_${about}` : "taskFeed.empty")}
          suggestionsLabel={t("taskChat.suggestions")}
          suggestions={kind === "question" ? [
            { id: "why", icon: helpIcon, title: t("taskChat.suggest.why.title"), text: t("taskChat.suggest.why.text") },
            { id: "how", icon: codeFileIcon, title: t("taskChat.suggest.how.title"), text: t("taskChat.suggest.how.text") },
            { id: "left", icon: tasksIcon, title: t("taskChat.suggest.left.title"), text: t("taskChat.suggest.left.text") },
          ] : undefined}
          onPick={kind === "question" && !draft.text.trim() ? (text) => put(text, "question") : undefined} />
      )}
      {talk ? (
        <FeedComposer d={d} talk={talk} kind={kind} onChoose={(as) => {
          setPicked(as);
          if (draft.text.trim()) draft.choose(as);
        }} onSent={() => setPicked(undefined)} plan={plan} draft={draft} unsent={unsent} box={box}
          failure={failure} onFailure={onFailure} returned={returned} answering={answering} />
      ) : children}
    </>
  );
}
