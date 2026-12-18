import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { errorMessage } from "../../ui/errors";
import { TextAreaField } from "../../ui/Field";
import { FormAlert } from "../../ui/feedback";
import { useNotify } from "../../ui/notify";
import { useInterruptTask } from "./api";

/** The agent's note limit (KIN-532): the server refuses a longer message. */
const MAX_MESSAGE = 1000;

/**
 * KIN-551: the message to a working task (KIN-532). The running attempt stops at a safe point and resumes with it; when
 * nothing runs at this moment, the message waits for the next start. The answer says which of the two happened.
 */
export function InterruptDialog({ taskId, onClose }: { taskId: string; onClose: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const interrupt = useInterruptTask(taskId);
  const [message, setMessage] = useState("");
  const [error, setError] = useState<string>();
  const field = useRef<HTMLTextAreaElement>(null);
  const text = message.trim();
  return (
    <ConfirmDialog
      title={t("tasks.interruptTitle")}
      text={t("tasks.interruptText")}
      confirmLabel={t("tasks.interruptSend")}
      cancelLabel={t("tasks.interruptKeep")}
      tone="primary"
      busy={interrupt.isPending}
      confirmDisabled={text === ""}
      initialFocus={field}
      onCancel={onClose}
      onConfirm={() => {
        setError(undefined);
        interrupt.mutate(text, {
          onSuccess: (r) => {
            notify(t(`tasks.interruptDone_${r.status}`));
            onClose();
          },
          onError: (e) => setError(isApiError(e, "not_interruptible") ? t("tasks.notInterruptible") : errorMessage(t, e)),
        });
      }}
    >
      <FormAlert message={error} />
      <TextAreaField
        ref={field}
        label={t("tasks.interruptLabel")}
        hint={t("tasks.interruptHint")}
        value={message}
        maxLength={MAX_MESSAGE}
        rows={4}
        onChange={(e) => setMessage(e.target.value)}
      />
    </ConfirmDialog>
  );
}
