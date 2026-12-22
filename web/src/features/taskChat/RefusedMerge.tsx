import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { errorMessage, useShownData } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { useNotify } from "../../ui/notify";
import { useRetryMerge, useTask } from "../tasks/api";
import { mergeRefusalOf, mergeRefusalWords, retryMergeWords } from "../tasks/mergeRefusal";
import { ConflictFiles, PullRequestLink } from "../tasks/MergeRefusalParts";
import { taskActions } from "../tasks/taskActivity";
import "./reviewCard.css";

/**
 * KIN-528: in the chat screen of a phone there is no task header: a refused merge stands where the review card stood,
 * in the same words as on the task page, with the retry for who may ask for it.
 */
export function RefusedMerge({ taskId }: { taskId: string }) {
  const { t } = useTranslation();
  const id = useId();
  const d = useShownData(useTask(taskId));
  const retry = useRetryMerge(taskId);
  const notify = useNotify();
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState<string>();
  const refusal = d && mergeRefusalOf(d);
  if (!d || !refusal) return null;
  const words = mergeRefusalWords(t, refusal);
  const { primary, more } = taskActions(d, undefined);
  const retryWords = retryMergeWords(t, d);
  // Untrusted: plain text, folded (the task page's details).
  const detail = d.task.reason || refusal.pr.mergeError;
  const may = primary === "retryMerge" || more.includes("retryMerge");
  return (
    <section className="review-card" aria-labelledby={id}>
      <h3 id={id} className="review-card-title">{words.happened}</h3>
      <ConflictFiles refusal={refusal} />
      <p className="review-card-why">{words.todo}</p>
      <PullRequestLink refusal={refusal} />
      {detail && <TechnicalDetails>{detail}</TechnicalDetails>}
      <FormAlert message={error} />
      {may && (
        <div className="row review-card-actions">
          <Button variant="primary" loading={retry.isPending} onClick={() => {
            setError(undefined);
            setAsking(true);
          }}>{retryWords.label}</Button>
        </div>
      )}
      {asking && (
        <ConfirmDialog title={retryWords.title} text={retryWords.hint} confirmLabel={retryWords.label}
          cancelLabel={t("taskPage.keep")} tone="primary" busy={retry.isPending} onCancel={() => setAsking(false)}
          onConfirm={() => retry.mutate(undefined, {
            onSuccess: () => notify(retryWords.done),
            onError: (e) => setError(errorMessage(t, e)),
            onSettled: () => setAsking(false),
          })} />
      )}
    </section>
  );
}
