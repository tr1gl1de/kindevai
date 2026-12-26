import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { CliText } from "../../ui/CliText";
import { DescriptionList } from "../../ui/DescriptionList";
import { Disclosure } from "../../ui/Disclosure";
import { errorMessage } from "../../ui/errors";
import { LimitGauge } from "../../ui/LimitGauge";
import { useNotify } from "../../ui/notify";
import { Slider } from "../../ui/Slider";
import { useSaveQueue } from "../../ui/useSaveQueue";
import { useAgentQueues } from "../queues/api";
import { useRunnerAction } from "./api";
import { PARALLEL_PRESETS, parallelRange } from "./parallel";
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
  const range = parallelRange(runner.parallelStepsCeiling);
  const owner = runner.maxParallelSteps ?? null;
  const flag = runner.capabilities?.maxParallelSteps;
  const effective = runner.effectiveMaxParallelSteps ?? 0;
  // Not set: the slider starts at what applies now (the flag, or the top when nothing limits the machine).
  // A value stored under a higher ceiling is shown at the top of the slider; the scheduler caps it the same way.
  const shownFor = (o: number | null) => Math.min(o ?? (effective > 0 ? effective : range.max), range.max);
  const [value, setValue] = useState(() => shownFor(owner));
  const [error, setError] = useState<string>();
  // A move not let go yet: an answer or a refresh does not move the slider under the Owner's finger.
  const [moving, setMoving] = useState(false);
  // A saved or refreshed Owner's limit moves the slider (React: adjusting state when a prop changes).
  const [seen, setSeen] = useState(owner);
  if (seen !== owner && !moving) {
    setSeen(owner);
    setValue(shownFor(owner));
  }
  // The steps the limit counts (the scheduler's held steps): the runner's running items of kind "step"; a planning run
  // does not count. Unknown when the queue was cut or could not be read.
  const busy = queues.data && !queues.data.truncated
    ? (queues.data.runners.find((q) => q.id === runner.id)?.running.filter((i) => i.kind === "step").length ?? 0)
    : null;
  const steps = (n: number) => (n > 0 ? t("runners.parallelSteps", { count: n }) : t("runners.parallelNoLimit"));

  // One save at a time (useSaveQueue): the newest wish is sent once the save before it has its answer.
  const enqueue = useSaveQueue();
  const wanted = useRef<{ n: number | null } | null>(null);
  const job = async () => {
    const want = wanted.current;
    if (!want) return;
    wanted.current = null;
    setError(undefined);
    try {
      await action.mutateAsync({ kind: "maxParallel", maxParallelSteps: want.n });
      notify(t(want.n === null ? "runners.parallelCleared" : "runners.parallelSaved"));
    } catch (err) {
      setError(isApiError(err, "validation") ? t("runners.parallelRange", { min: range.min, max: range.max }) : errorMessage(t, err));
      // Back to what is saved, unless the Owner already chose again; the Slider then takes it as committed.
      if (!wanted.current) setValue(shownFor(runner.maxParallelSteps ?? null));
    }
  };
  const save = (n: number | null) => {
    wanted.current = { n };
    enqueue(job);
  };

  const flagRow = {
    label: t("runners.parallelFlag"),
    value:
      flag === undefined ? (
        t("runners.parallelFlagUnknown")
      ) : flag > 0 ? (
        <code className="cli-flag">{`--max-parallel-steps ${flag}`}</code>
      ) : (
        t("runners.parallelNoLimit")
      ),
  };
  // The machine's flag holds the limit below what the slider says: that is why, so it is not folded.
  const capped = flag !== undefined && flag > 0 && flag < value;

  return (
    <Card flat title={t("runners.parallelTitle")} className="page-section">
      <LimitGauge label={t("runners.parallelRunning")} value={busy} limit={effective} format={steps} />
      <div className="parallel-form">
        <Slider
          label={t("runners.parallelLabel")}
          unit={(n) => t("ui.units.steps", { count: n })}
          min={range.min}
          max={range.max}
          step={range.step}
          value={value}
          valueText={steps}
          hint={owner === null ? t("runners.parallelNotSet") : undefined}
          presets={PARALLEL_PRESETS.filter((n) => n <= range.max).map((n) => ({ value: n, label: String(n) }))}
          error={error}
          pending={action.isPending}
          disabled={runner.status === "revoked"}
          onChange={(n) => {
            setMoving(true);
            setValue(n);
          }}
          onCommit={(n) => {
            setMoving(false);
            save(n);
          }}
        />
        <div>
          {owner === null ? (
            // The slider starts at the value that applies: moving to it commits nothing, so it is set from here.
            <Button size="sm" onClick={() => save(value)}>
              {t("runners.parallelSet", { value: steps(value) })}
            </Button>
          ) : (
            <Button size="sm" variant="ghost" onClick={() => save(null)}>
              {t("runners.parallelClear")}
            </Button>
          )}
        </div>
      </div>
      {capped && <DescriptionList items={[flagRow]} />}
      <Disclosure title={t("runners.parallelMore")}>
        <p className="muted">
          <CliText>{t("runners.parallelHint")}</CliText>
        </p>
        <DescriptionList items={[...(capped ? [] : [flagRow]), { label: t("runners.parallelEffective"), value: steps(effective) }]} />
      </Disclosure>
    </Card>
  );
}
