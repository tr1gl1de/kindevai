import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { TaskState } from "../../api/types";
import { Card } from "../../ui/Card";
import { Checkbox } from "../../ui/Choice";
import { ExternalLink } from "../../ui/ExternalLink";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { useSetAskMe, useTaskAutonomy } from "./api";
import { resultKeys } from "./result";
import "./autonomy.css";

const ended = (s: TaskState) => s === "COMPLETED" || s === "CANCELLED";

/**
 * How far the agent goes alone in this task (KIN-291), above the task's tabs (KIN-277): what ran without the Owner's
 * approval and who allowed it, what may still run so, and "Ask me about this task" — at once when turned on, after a
 * step-up when turned off.
 */
export function TaskAutonomy({ taskId, state }: { taskId: string; state: TaskState }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const q = useTaskAutonomy(taskId, state);
  const a = q.data;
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

  // What ran without an approval must not go missing silently.
  if (!a) return q.isError ? <ErrorState title={t("autonomy.taskUnknown")} message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} /> : null;
  const open = !ended(state);
  const waits = a.pause && (state === "READY" || state === "VERIFYING");
  const alone = !a.askMe && !a.memberHeld && (a.inForce.start || a.inForce.merge);
  if (a.actions.length === 0 && !waits && !open) return null;
  return (
    <div className="task-autonomy">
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
                  <ExternalLink href={x.url}>
                    {t(`autonomy.action_${x.action}`, { revision: x.planRevision, repository: x.repository ?? "" })}
                  </ExternalLink>
                ) : (
                  t(`autonomy.action_${x.action}`, { revision: x.planRevision, repository: x.repository ?? "" })
                )}{" "}
                <span className="muted small">
                  {formatDateTime(x.at, i18n.language)} ·{" "}
                  {x.enabledBy === "" || x.enabledBy === "default"
                    ? t("autonomy.allowedByDefault")
                    : t("autonomy.allowedBy", { by: x.enabledBy, at: formatDateTime(x.enabledAt, i18n.language) })}
                </span>
              </li>
            ))}
          </ul>
        </Card>
      )}
      {open && (
        <section aria-labelledby="task-autonomy">
          <h2 id="task-autonomy" className="visually-hidden">{t("autonomy.title")}</h2>
          {alone && <p className="small">{resultKeys(a.inForce).map((k) => t(`autonomy.${k}`)).join(" ")}</p>}
          {a.member && <p>{t(a.memberHeld ? "autonomy.memberHeld" : "autonomy.memberFollows", { member: a.member.by })}</p>}
          <FormAlert message={error} />
          {a.canEdit ? (
            <Checkbox checked={!!a.askMe} busy={ask.isPending} note={t("autonomy.askMeHint")} onChange={(e) => void set(e.target.checked)}>
              {t("autonomy.askMe")}
            </Checkbox>
          ) : (
            a.askMe && <p className="muted">{t("autonomy.askMeOn")}</p>
          )}
        </section>
      )}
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
    </div>
  );
}
