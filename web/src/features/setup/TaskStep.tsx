import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, isApiError } from "../../api/client";
import type { SetupGuide } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { useTaskBlockers } from "../blockers/api";
import { isTerminal, useTask, useTaskApprovals } from "../tasks/api";
import { TaskStateBadge } from "../tasks/badges";
import { guideKey } from "./api";
import { First, Trouble } from "./parts";
import type { Step, StepId } from "./steps";

/**
 * Step 6: the sample task. The server starts it held for the Owner (tracker/app/sample.go): the agent begins after the
 * plan is approved, and nothing is merged without a second decision.
 */
export function TaskStep({ steps, guide, onOpen }: { steps: Step[]; guide: SetupGuide; onOpen: (id: StepId) => void }) {
  const { t } = useTranslation();
  const task = useTask(guide.sampleTaskId, guide.sampleTaskId !== "");
  const gone = isApiError(task.error, "not_found");
  if (guide.sampleTaskId && !gone) {
    if (task.isPending) return <Loading />;
    if (!task.data) return <ErrorState message={errorMessage(t, task.error)} onRetry={() => void task.refetch()} />;
    if (!isTerminal(task.data.task.state)) return <Running id={guide.sampleTaskId} />;
  }
  const todo = (id: StepId) => steps.some((s) => s.id === id && !s.done);
  const repository = guide.repository;
  if (!repository || todo("project")) {
    return (
      <First step="project" onOpen={onOpen}>
        {t("setupGuide.projectFirst")}
      </First>
    );
  }
  const before = todo("machine") ? "machine" : todo("cli") ? "cli" : undefined;
  const ended = task.data && isTerminal(task.data.task.state) ? task.data.task : undefined;
  return (
    <>
      {ended && (
        <p className="warning">
          {t(ended.state === "CANCELLED" ? "setupGuide.sampleCancelled" : "setupGuide.sampleFailed")}{" "}
          <Link to={`/tasks/${encodeURIComponent(ended.id)}`}>{t("setupGuide.sampleWhy")}</Link>
        </p>
      )}
      <p>{t("setupGuide.sampleWhat", { repo: repository.fullName })}</p>
      <ol>
        <li>{t("setupGuide.sample_1")}</li>
        <li>{t("setupGuide.sample_2")}</li>
        <li>{t("setupGuide.sample_3", { branch: repository.integrationBranch })}</li>
      </ol>
      <p className="setup-safe">{t("setupGuide.sampleSafe")}</p>
      {before && (
        <First step={before} onOpen={onOpen}>
          {t(`setupGuide.sampleWaits_${before}`)}
        </First>
      )}
      <Start again={!!ended} quiet={!!before} />
    </>
  );
}

function Start({ again, quiet }: { again: boolean; quiet: boolean }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [error, setError] = useState<string>();
  const start = useMutation({
    mutationFn: () => api<{ taskId: string }>("POST", "/api/setup/sample-task", { language: i18n.language.startsWith("ru") ? "ru" : "en" }),
    onSuccess: ({ taskId }) => {
      void qc.invalidateQueries({ queryKey: guideKey });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
      void navigate(`/tasks/${encodeURIComponent(taskId)}`);
    },
    onError: (err) => {
      if (isApiError(err, "sample_tracker")) setError(t("setupGuide.sampleTracker"));
      else if (isApiError(err, "sample_no_repository")) setError(t("setupGuide.projectFirst"));
      else if (isApiError(err, "planner_unavailable")) setError(t("setupGuide.sampleUnavailable"));
      else setError(errorMessage(t, err));
    },
  });
  return (
    <>
      <FormAlert message={error} />
      <div className="form-actions">
        <Button
          variant={quiet ? "secondary" : "primary"}
          loading={start.isPending}
          loadingText={t("form.submitting")}
          onClick={() => {
            setError(undefined);
            start.mutate();
          }}
        >
          {t(again ? "setupGuide.sampleAgain" : "setupGuide.sampleStart")}
        </Button>
        <Link to="/tasks" className="tap-link">
          {t("setupGuide.sampleOwn")}
        </Link>
      </div>
    </>
  );
}

/** Where the sample task is and what it wants from the Owner. */
function Running({ id }: { id: string }) {
  const { t } = useTranslation();
  const { data } = useTask(id);
  const state = data!.task.state;
  const asks = state === "AWAITING_APPROVAL";
  const approvals = useTaskApprovals(id, asks);
  // Who lifts the wait: a machine that is off waits for the Owner, though its reason alone sounds like it ends by itself.
  const blockers = useTaskBlockers(id, state === "BLOCKED");
  const reading = state === "BLOCKED" && blockers.isPending && blockers.errorUpdateCount === 0;
  const plan = asks ? approvals.data?.find((a) => a.state === "pending" && a.scope === "execute") : undefined;
  const says = asks ? "approve" : state === "BLOCKED" ? "blocked" : state === "CREATED" || state === "ANALYZING" ? "planning" : "working";
  return (
    <>
      <output className="row setup-task">
        {!reading && <TaskStateBadge state={state} reason={data!.task.blockReason} holds={blockers.data?.blockers} />} <span>{t(`setupGuide.sampleState_${says}`)}</span>
      </output>
      <div className="form-actions">
        {plan && (
          <Link className={buttonClass("primary")} to={`/approvals/${encodeURIComponent(plan.id)}`}>
            {t("setupGuide.sampleApprove")}
          </Link>
        )}
        <Link className={buttonClass(plan ? "secondary" : "primary")} to={`/tasks/${encodeURIComponent(id)}`}>
          {t("setupGuide.sampleOpen")}
        </Link>
      </div>
      <Trouble docs="troubleshooting/#task" causes={[t("setupGuide.cause_taskWaits"), t("setupGuide.cause_taskSlow"), t("setupGuide.cause_taskCi")]} />
    </>
  );
}
