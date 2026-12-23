import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { errorMessage } from "../../ui/errors";
import { TextAreaField } from "../../ui/Field";
import { FormAlert } from "../../ui/feedback";
import { useNotify } from "../../ui/notify";
import { useMe } from "../identity/api";
import { limitHit } from "../planDiscussion/api";
import { DraftNotice } from "../request/DraftNotice";
import { useDraft } from "../request/useDraft";
import { useAgentNotes } from "../taskFeed/notesApi";
import { useInterruptTask } from "./api";

/** The most a message may be (KIN-532, in characters, as the server counts them); the server's own limit may be lower. */
const MAX_MESSAGE = 1000;

/**
 * KIN-551: the message to a working task (KIN-532). The running attempt stops at a safe point and resumes with it; when
 * nothing runs at this moment, the message waits for the next start. The answer says which of the two happened.
 */
export function InterruptDialog({ taskId, onClose }: { taskId: string; onClose: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const interrupt = useInterruptTask(taskId);
  // KIN-609: the words are this task's and outlive the dialog, until the server took them. The same draft as the task
  // chat's field (planDiscussion taskPlace), which interrupts too (KIN-422): one message, wherever it is written.
  const me = useMe(true).data?.id;
  const draft = useDraft(me ? `${me}/chat/task/${taskId}` : "", "interrupt");
  const message = draft.text;
  const [error, setError] = useState<string>();
  const field = useRef<HTMLTextAreaElement>(null);
  // The server's limit counts characters (runes) of the trimmed text: so do we, not UTF-16 units.
  const limit = Math.min(useAgentNotes(taskId, false).data?.maxMessageChars || MAX_MESSAGE, MAX_MESSAGE);
  const text = message.trim();
  const used = [...text].length;
  return (
    <ConfirmDialog
      title={t("tasks.interruptTitle")}
      text={t("tasks.interruptText")}
      confirmLabel={t("tasks.interruptSend")}
      cancelLabel={t("tasks.interruptKeep")}
      tone="primary"
      busy={interrupt.isPending}
      confirmDisabled={text === "" || used > limit}
      initialFocus={field}
      onCancel={onClose}
      onConfirm={() => {
        setError(undefined);
        // Not the callbacks of mutate(): those are dropped when the dialog is closed while the message is on its way.
        interrupt.mutateAsync(text).then(
          (r) => {
            draft.delivered(text);
            notify(t(`tasks.interruptDone_${r.status}`));
            onClose();
          },
          (e: unknown) => {
            const hit = limitHit(e);
            setError(isApiError(e, "not_interruptible") ? t("tasks.notInterruptible")
              : hit ? t(`tasks.interruptLimit_${hit.code}`, { limit: hit.limit || limit, minutes: Math.max(1, Math.ceil(hit.retryAfterSec / 60)) })
              : errorMessage(t, e));
          },
        );
      }}
    >
      <FormAlert message={error} />
      <DraftNotice draft={draft} onDiscard={() => field.current?.focus()} />
      <TextAreaField
        ref={field}
        label={t("tasks.interruptLabel")}
        hint={t("tasks.interruptHint", { limit })}
        value={message}
        error={used > limit ? t("tasks.interruptLimit_message_too_long", { limit }) : undefined}
        rows={4}
        onChange={(e) => draft.setText(e.target.value)}
      />
    </ConfirmDialog>
  );
}
