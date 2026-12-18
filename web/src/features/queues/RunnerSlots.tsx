import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { RunnerQueue } from "../../api/types";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { useMe } from "../identity/api";
import { useRunnerAction } from "../runners/api";
import { parallelRange } from "../runners/parallel";
import { useRunners } from "../runners/queries";
import { QUEUES_KEY } from "./api";
import { slotPips } from "./model";
import { RunnerLoad } from "./QueueItems";

/**
 * KIN-544: a runner's parallel slots at a glance (a pip per slot, filled while a step holds it) and, for the Owner, a
 * stepper that sets the runner's limit (KIN-116) within the platform's ceiling (KIN-537). The limit the scheduler applies
 * is the lower of it and the runner's own --max-parallel-steps, so the pips show the effective number the API reports.
 */
export function RunnerSlots({ r, name }: { r: RunnerQueue; name: string }) {
  const isOwner = useMe(true).data?.role === "owner";
  const runner = useRunners(undefined, isOwner).data?.find((x) => x.id === r.id);
  const pips = slotPips(r.busy, r.maxParallel);
  return (
    <div className="runner-slots">
      {pips.length > 0 && (
        <span className="slot-pips" aria-hidden="true">
          {pips.map((held, i) => <span key={i} className={held ? "slot-pip slot-pip-busy" : "slot-pip"} />)}
        </span>
      )}
      <span className="muted small"><RunnerLoad r={r} /></span>
      {isOwner && runner && runner.status !== "revoked" && <SlotsStepper r={r} name={name} ceiling={parallelRange(runner.parallelStepsCeiling).max} />}
    </div>
  );
}

function SlotsStepper({ r, name, ceiling }: { r: RunnerQueue; name: string; ceiling: number }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const qc = useQueryClient();
  const action = useRunnerAction(r.id);
  const [error, setError] = useState<string>();
  // No limit (0) is the platform's ceiling for this purpose: the first step down sets a real limit.
  const now = r.maxParallel > 0 ? Math.min(r.maxParallel, ceiling) : ceiling;
  const set = (n: number) => {
    setError(undefined);
    action.mutate(
      { kind: "maxParallel", maxParallelSteps: n },
      {
        onSuccess: () => notify(t("queues.slotsSaved", { name, count: n })),
        onError: (e) => setError(errorMessage(t, e)),
        onSettled: () => void qc.invalidateQueries({ queryKey: QUEUES_KEY }),
      },
    );
  };
  return (
    // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- buttons, not form fields: a named group (APG), not a <fieldset>
    <div className="slots-stepper" role="group" aria-label={t("queues.slotsFor", { name })}>
      <Button size="sm" aria-label={t("queues.slotsFewer")} disabled={action.isPending || now <= 1} onClick={() => set(now - 1)}>−</Button>
      <output className="slots-value" aria-label={t("queues.slotsValue", { count: now })}>{now}</output>
      <Button size="sm" aria-label={t("queues.slotsMore")} disabled={action.isPending || now >= ceiling} onClick={() => set(now + 1)}>+</Button>
      {error && <p role="alert" className="field-error small">{error}</p>}
    </div>
  );
}
