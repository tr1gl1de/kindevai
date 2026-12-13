import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Runner, RunnerCheck } from "../../api/types";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { Icon } from "../../ui/Icon";
import { useNotify } from "../../ui/notify";
import { useRunnerAction } from "../runners/api";
import { machineDocsUrl } from "../runners/install";
import { ProjectsForm } from "../runners/ProjectsForm";
import type { MachineTab } from "./MachinePage";
import { stepsOf, type Step, type StepState } from "./readiness";

/**
 * What keeps the machine from working, as a list of all it takes: what is done and what is not, each with its action.
 * Nothing when the machine is ready. The controls themselves follow under the list.
 */
export function Setup({ runner: r, check, onOpen }: { runner: Runner; check: RunnerCheck | undefined; onOpen: (tab: MachineTab) => void }) {
  const { t } = useTranslation();
  const id = useId();
  const steps = stepsOf(r, check);
  const left = steps.filter((s) => s.state === "todo").length;
  if (left === 0) {
    return check?.mode === "legacy" ? (
      <p className="warning machine-legacy">
        {t("machines.legacyNotice")}{" "}
        <Button size="sm" onClick={() => onOpen("access")}>
          {t("machines.legacyAction")}
        </Button>
      </p>
    ) : null;
  }
  return (
    <section className="card warn machine-setup" aria-labelledby={id} tabIndex={-1}>
      <h2 id={id}>{t("machines.setupTitle", { count: left })}</h2>
      <ol className="machine-steps">
        {steps.map((s) => (
          <li key={s.step} data-state={s.state}>
            <span className="machine-step-mark" aria-hidden="true">
              {s.state === "done" && <Icon size={16}><path d="m5 12.5 4.5 4.5L19 7.5" /></Icon>}
            </span>
            <div>
              <p>
                <strong>{t(`machines.step_${s.step}`)}</strong> <span className="muted small">{t(`machines.state_${s.state}`)}</span>
              </p>
              {s.state === "todo" && <Todo step={s} runner={r} check={check} onOpen={onOpen} />}
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}

function Todo({ step: { step }, runner: r, check, onOpen }: {
  step: StepState;
  runner: Runner;
  check: RunnerCheck | undefined;
  onOpen: (tab: MachineTab) => void;
}) {
  const { t, i18n } = useTranslation();
  const to = (card: string) => <Button size="sm" onClick={() => show(card)}>{t(`machines.do_${step}` as "machines.do_ipv4")}</Button>;
  return (
    <>
      <p className="small">{t(text(step, r, check))}</p>
      {step === "approve" && to("#machine-approval")}
      {step === "enable" && <Enable runner={r} />}
      {step === "online" && r.status !== "disabled" && (
        <a href={machineDocsUrl(i18n.language)} target="_blank" rel="noopener noreferrer">
          {t("machines.do_online")}
        </a>
      )}
      {step === "projects" && <Button size="sm" onClick={() => onOpen("access")}>{t("machines.do_projects")}</Button>}
      {/* Before the approval the machine does not measure its address: the card comes after it. */}
      {step === "ipv4" && r.status !== "pending" && to("#machine-ipv4")}
      {step === "cli" && r.status !== "pending" && to("#machine-clis")}
    </>
  );
}

function text(step: Step, r: Runner, check: RunnerCheck | undefined) {
  if (step === "online" && r.status === "disabled") return "machines.text_online_disabled" as const;
  if (step === "online" && r.availability === "unreachable") return "machines.text_online_lost" as const;
  if (step === "ipv4" && check?.mode === "check") return "machines.text_ipv4_failed" as const;
  return `machines.text_${step}` as const;
}

/** Takes the reader to a card further down the page. */
function show(selector: string) {
  const card = document.querySelector<HTMLElement>(selector);
  if (!card) return;
  card.tabIndex = -1;
  card.focus({ preventScroll: true });
  card.scrollIntoView?.({ block: "start" });
}

function Enable({ runner: r }: { runner: Runner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(r.id);
  const [error, setError] = useState<string>();
  return (
    <>
      <FormAlert message={error} />
      <Button
        size="sm"
        loading={action.isPending}
        loadingText={t("form.submitting")}
        onClick={() => {
          setError(undefined);
          action.mutateAsync({ kind: "enable" }).then(
            () => notify(t("runners.enabled", { name: r.hostname })),
            (err: unknown) => setError(errorMessage(t, err)),
          );
        }}
      >
        {t("runners.enable")}
      </Button>
    </>
  );
}

/** A machine that waits: compare the fingerprint on it with this one, then approve it for chosen projects. */
export function Approval({ runner: r }: { runner: Runner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(r.id);
  return (
    <div id="machine-approval" className="machine-columns">
      <section className="card secret" aria-labelledby="verify-title">
        <h2 id="verify-title">{t("runners.verifyTitle")}</h2>
        <p>{t("runners.verifyText")}</p>
        <pre className="command">
          <code>ai-runner fingerprint</code>
        </pre>
        <p>
          <code className="secret-value fingerprint">{r.fingerprint}</code>
        </p>
      </section>
      <ProjectsForm
        runner={r}
        busy={action.isPending}
        onSubmit={async (projectIds) => {
          await action.mutateAsync({ kind: "approve", projectIds });
          notify(t("runners.approved", { name: r.hostname }));
        }}
      />
    </div>
  );
}
