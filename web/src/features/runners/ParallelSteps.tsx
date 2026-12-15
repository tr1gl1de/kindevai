import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { CliText } from "../../ui/CliText";
import { DescriptionList } from "../../ui/DescriptionList";
import { errorMessage } from "../../ui/errors";
import { LimitGauge } from "../../ui/LimitGauge";
import { useNotify } from "../../ui/notify";
import { Slider } from "../../ui/Slider";
import { useAgentQueues } from "../queues/api";
import { useRunnerAction } from "./api";
import { PARALLEL_PRESETS, PARALLEL_RANGE } from "./parallel";
import "./runners.css";

/**
 * The Owner's parallel-step limit of the runner (KIN-116). The scheduler applies the lower of it and the runner's own
 * --max-parallel-steps; none set uses the flag, so the Owner can only lower what the machine's operator allowed.
 * KIN-408: the steps running now against the effective limit as a gauge, the Owner's limit as a slider with presets,
 * saved once when a move ends; "Use the runner's flag" clears it.
 */
export function ParallelSteps({ runner }: { runner: Runner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(runner.id);
  const queues = useAgentQueues();
  const owner = runner.maxParallelSteps ?? null;
  const flag = runner.capabilities?.maxParallelSteps;
  const effective = runner.effectiveMaxParallelSteps ?? 0;
  // Not set: the slider starts at what applies now (the flag, or the top when nothing limits the machine).
  const shownFor = (o: number | null) => o ?? (effective > 0 ? Math.min(effective, PARALLEL_RANGE.max) : PARALLEL_RANGE.max);
  const [value, setValue] = useState(() => shownFor(owner));
  const [error, setError] = useState<string>();
  // A saved or refreshed limit moves the slider (React: adjusting state when a prop changes).
  const [seen, setSeen] = useState(`${owner}/${effective}`);
  if (seen !== `${owner}/${effective}`) {
    setSeen(`${owner}/${effective}`);
    setValue(shownFor(owner));
  }
  const busy = queues.data?.runners.find((q) => q.id === runner.id)?.busy;
  const steps = (n: number) => (n > 0 ? t("runners.parallelSteps", { count: n }) : t("runners.parallelNoLimit"));

  async function save(n: number | null) {
    setError(undefined);
    try {
      await action.mutateAsync({ kind: "maxParallel", maxParallelSteps: n });
      notify(t(n === null ? "runners.parallelCleared" : "runners.parallelSaved"));
    } catch (err) {
      setError(isApiError(err, "validation") ? t("runners.parallelRange", { min: PARALLEL_RANGE.min, max: PARALLEL_RANGE.max }) : errorMessage(t, err));
    }
  }

  return (
    <Card title={t("runners.parallelTitle")} className="page-section">
      <p className="muted">
        <CliText>{t("runners.parallelHint")}</CliText>
      </p>
      <LimitGauge label={t("runners.parallelRunning")} value={queues.isError ? null : busy} limit={effective} format={steps} />
      <DescriptionList
        items={[
          {
            label: t("runners.parallelFlag"),
            value:
              flag === undefined ? (
                t("runners.parallelFlagUnknown")
              ) : flag > 0 ? (
                <code className="cli-flag">{`--max-parallel-steps ${flag}`}</code>
              ) : (
                t("runners.parallelNoLimit")
              ),
          },
          { label: t("runners.parallelEffective"), value: steps(effective) },
        ]}
      />
      <div className="parallel-form">
        <Slider
          label={t("runners.parallelLabel")}
          unit={t("ui.units.steps")}
          min={PARALLEL_RANGE.min}
          max={PARALLEL_RANGE.max}
          step={PARALLEL_RANGE.step}
          value={value}
          valueText={steps}
          hint={owner === null ? t("runners.parallelNotSet") : undefined}
          presets={PARALLEL_PRESETS.map((n) => ({ value: n, label: String(n) }))}
          error={error}
          pending={action.isPending}
          disabled={runner.status === "revoked"}
          onChange={setValue}
          onCommit={(n) => void save(n)}
        />
        {owner !== null && (
          <div>
            <Button size="sm" variant="ghost" disabled={action.isPending} onClick={() => void save(null)}>
              {t("runners.parallelClear")}
            </Button>
          </div>
        )}
      </div>
    </Card>
  );
}
