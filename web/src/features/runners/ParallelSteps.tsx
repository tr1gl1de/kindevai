import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { CliText } from "../../ui/CliText";
import { DescriptionList } from "../../ui/DescriptionList";
import { errorMessage } from "../../ui/errors";
import { TextField } from "../../ui/Field";
import { useNotify } from "../../ui/notify";
import { useRunnerAction } from "./api";
import "./runners.css";

/**
 * The Owner's parallel-step limit of the runner (KIN-116). The scheduler applies the lower of it and the runner's own
 * --max-parallel-steps; empty uses the flag, so the Owner can only lower what the machine's operator allowed.
 */
export function ParallelSteps({ runner }: { runner: Runner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(runner.id);
  const [value, setValue] = useState(runner.maxParallelSteps ? String(runner.maxParallelSteps) : "");
  const [error, setError] = useState<string>();
  const flag = runner.capabilities?.maxParallelSteps;
  const steps = (n: number) => (n > 0 ? t("runners.parallelSteps", { count: n }) : t("runners.parallelNoLimit"));

  async function submit(ev: FormEvent) {
    ev.preventDefault();
    const v = value.trim();
    const n = v === "" ? null : /^\d+$/.test(v) ? Number(v) : NaN;
    if (n !== null && !(n >= 1 && n <= 64)) {
      setError(t("runners.parallelInvalid"));
      return;
    }
    setError(undefined);
    try {
      await action.mutateAsync({ kind: "maxParallel", maxParallelSteps: n });
      notify(t("runners.parallelSaved"));
    } catch (err) {
      setError(isApiError(err, "validation") ? t("runners.parallelInvalid") : errorMessage(t, err));
    }
  }

  return (
    <Card title={t("runners.parallelTitle")} className="page-section">
      <p className="muted">
        <CliText>{t("runners.parallelHint")}</CliText>
      </p>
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
          { label: t("runners.parallelEffective"), value: steps(runner.effectiveMaxParallelSteps ?? 0) },
        ]}
      />
      <form noValidate onSubmit={(e) => void submit(e)} className="parallel-form">
        <TextField
          label={t("runners.parallelLabel")}
          hint={t("runners.parallelFieldHint")}
          error={error}
          measure="short"
          type="number"
          inputMode="numeric"
          min={1}
          max={64}
          value={value}
          onChange={(e) => {
            setValue(e.target.value);
            setError(undefined);
          }}
        />
        <div className="form-actions">
          <Button type="submit" variant="primary" loading={action.isPending} loadingText={t("form.submitting")}>
            {t("runners.parallelSave")}
          </Button>
        </div>
      </form>
    </Card>
  );
}
