import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { TaskState } from "../../../api/types";
import { Card } from "../../../ui/Card";
import { FormAlert } from "../../../ui/feedback";
import { errorMessage } from "../../../ui/errors";
import { formatDateTime } from "../../../ui/format";
import { useNotify } from "../../../ui/notify";
import { StepUpDialog } from "../../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../../identity/stepUp";
import { useSetAskMe, useTaskAutonomy } from "./api";
import { resultKeys } from "./result";
import "./autonomy.css";

const ended = (s: TaskState) => s === "COMPLETED" || s === "CANCELLED";

/** What the platform did for the task without asking, with who allowed it, and why it waits now (KIN-291). */
export function TaskAutonomyNotice({ taskId, state }: { taskId: string; state: TaskState }) {
  const { t, i18n } = useTranslation();
  const a = useTaskAutonomy(taskId, state).data;
  if (!a) return null;
  const waits = a.pause && (state === "READY" || state === "VERIFYING");
  return (
    <>
      {waits && (
        <Card tone="warn">
          <p>{t("autonomy.taskPaused")}</p>
        </Card>
      )}
      {a.actions.length > 0 && (
        <Card title={t("autonomy.doneTitle")}>
          <ul className="autonomy-done">
            {a.actions.map((x) => (
              <li key={`${x.action} ${x.planRevision} ${x.repository ?? ""} ${x.at}`}>
                {x.url?.startsWith("https://") ? (
                  <a href={x.url} target="_blank" rel="noreferrer noopener">
                    {t(`autonomy.action_${x.action}`, { revision: x.planRevision, repository: x.repository ?? "" })}
                  </a>
                ) : (
                  t(`autonomy.action_${x.action}`, { revision: x.planRevision, repository: x.repository ?? "" })
                )}{" "}
                <span className="muted small">
                  {formatDateTime(x.at, i18n.language)} ·{" "}
                  {t("autonomy.allowedBy", { by: x.enabledBy, at: formatDateTime(x.enabledAt, i18n.language) })}
                </span>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </>
  );
}

/** "Ask me about this task": at once when turned on, after a step-up when turned off. */
export function TaskAutonomyControl({ taskId, state }: { taskId: string; state: TaskState }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const a = useTaskAutonomy(taskId, state).data;
  const ask = useSetAskMe(taskId);
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[] }>();
  const [error, setError] = useState<string>();

  async function set(on: boolean) {
    setError(undefined);
    try {
      await ask.mutateAsync(on);
      notify(t(on ? "autonomy.askMeOn" : "autonomy.askMeOff"));
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else setError(errorMessage(t, err));
    }
  }

  if (!a) return null;
  return (
    <section aria-labelledby="task-autonomy" className="section">
      <h2 id="task-autonomy">{t("autonomy.title")}</h2>
      <p>{t(`autonomy.${resultKeys(a.askMe ? { start: false, merge: false, mergeWithoutCi: false, releasePr: false } : a.inForce)[0]}`)}</p>
      <FormAlert message={error} />
      {!ended(state) &&
        (a.canEdit ? (
          <label className="autonomy-choice">
            <input type="checkbox" checked={!!a.askMe} disabled={ask.isPending} aria-label={t("autonomy.askMe")}
              aria-describedby="task-autonomy-hint" onChange={(e) => void set(e.target.checked)} />
            <span>
              {t("autonomy.askMe")}
              <span className="muted small" id="task-autonomy-hint">
                {t("autonomy.askMeHint")}
              </span>
            </span>
          </label>
        ) : (
          a.askMe && <p className="muted">{t("autonomy.askMeOn")}</p>
        ))}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("autonomy.stepUpTask")}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void set(false);
          }}
        />
      )}
    </section>
  );
}
