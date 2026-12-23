import { useEffect, useImperativeHandle, useRef, useState, type ReactNode, type Ref, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import type { DiscussionThread, TaskDetail } from "../../api/types";
import { codeFileIcon, helpIcon, tasksIcon } from "../../ui/icons";
import { ChatWelcome } from "../../ui/MessageList";
import { newRequestKey } from "../request/requestKey";
import { takeLeft } from "../request/textDrafts";
import { leftAt, type Unsent } from "../request/unsent";
import { useDraft, type ChatDraft } from "../request/useDraft";
import { useUnsent } from "../request/useUnsent";
import { useSay, type Talk } from "./api";
import { FeedComposer } from "./FeedComposer";

/** What the history asks of the field. */
export interface FeedFieldHandle {
  /** Puts a message back into it, to change and send anew. */
  edit: (text: string) => void;
  /** Takes the message that waits back into it. */
  back: () => void;
  /** Asks a question again, on its own: the field's words stay. */
  ask: (text: string) => void;
}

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
export function FeedField({ ref, box, place, d, userId, talk, plan, words, failure, onFailure, empty, busy, onStop, children }: {
  ref: Ref<FeedFieldHandle>;
  box: RefObject<HTMLTextAreaElement | null>;
  place: string;
  d: TaskDetail;
  userId: string;
  talk?: Talk;
  plan?: DiscussionThread;
  words: (e: unknown) => string;
  failure?: string;
  onFailure: (words: string | undefined) => void;
  /** Nothing was said or done yet. */
  empty: boolean;
  busy: boolean;
  onStop?: () => void;
  children?: ReactNode;
}) {
  const { t } = useTranslation();
  const taskId = d.task.id;
  const draft = useDraft(place, talk?.kind || undefined);
  useOldDrafts(userId, taskId, draft);
  const [returned, setReturned] = useState<Unsent>();
  const unsent = useUnsent(place, draft, box, words, setReturned);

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
  const put = (text: string) => {
    draft.putBack({ text });
    box.current?.focus();
  };
  useImperativeHandle(ref, () => ({ edit: put, back: unsent.cancel, ask }));

  const kind = talk?.kind || undefined;
  return (
    <>
      {empty && (
        <ChatWelcome title={kind && t(`taskFeed.welcome_${kind}`)} text={t(kind ? `taskFeed.empty_${kind}` : "taskFeed.empty")}
          suggestionsLabel={t("taskChat.suggestions")}
          suggestions={kind === "question" ? [
            { id: "why", icon: helpIcon, title: t("taskChat.suggest.why.title"), text: t("taskChat.suggest.why.text") },
            { id: "how", icon: codeFileIcon, title: t("taskChat.suggest.how.title"), text: t("taskChat.suggest.how.text") },
            { id: "left", icon: tasksIcon, title: t("taskChat.suggest.left.title"), text: t("taskChat.suggest.left.text") },
          ] : undefined}
          onPick={kind === "question" && !draft.text.trim() ? put : undefined} />
      )}
      {talk ? (
        <FeedComposer d={d} talk={talk} plan={plan} draft={draft} unsent={unsent} box={box}
          failure={failure} onFailure={onFailure} returned={returned} busy={busy} onStop={onStop} />
      ) : children}
    </>
  );
}
