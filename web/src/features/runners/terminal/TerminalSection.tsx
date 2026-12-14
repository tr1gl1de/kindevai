import { lazy, Suspense, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Runner } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { CliText } from "../../../ui/CliText";
import { FormAlert, Loading } from "../../../ui/feedback";
import { errorMessage } from "../../../ui/errors";
import { StepUpDialog } from "../../identity/StepUpDialog";
import { fetchTerminalStatus } from "../api";

// xterm.js is loaded only when a terminal is opened (KIN-161 keeps the first visit small).
const TerminalPanel = lazy(() => import("./TerminalPanel").then((m) => ({ default: m.TerminalPanel })));
// The panel's strings arrive with it. They are added before the panel renders: adding a bundle emits i18next's "added",
// which re-renders every translated component — inside the panel's render that is a setState in render (KIN-228).
const loadTerminalMessages = () => import("./messages");

type Step = { step: "idle" } | { step: "checking" } | { step: "stepUp" } | { step: "open"; key: number };

/**
 * The runner page's terminal card (KIN-140): explains a runner without --allow-terminal; otherwise asks the
 * Control Plane whether a session can open (so a refusal does not use up a step-up), then the step-up for
 * terminal:<runner>, then the terminal itself. The runner page is Owner-only, and so is every terminal endpoint.
 */
export function TerminalSection({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const [step, setStep] = useState<Step>({ step: "idle" });
  const [error, setError] = useState<string>();
  const allowed = runner.capabilities?.terminal === true;

  async function start() {
    setError(undefined);
    setStep({ step: "checking" });
    try {
      const st = await fetchTerminalStatus(runner.id);
      if (!st.available) {
        setError(t(`terminal.errors.${st.error ?? "runner_offline"}`));
        setStep({ step: "idle" });
        return;
      }
      setStep({ step: "stepUp" });
    } catch (err) {
      setError(errorMessage(t, err));
      setStep({ step: "idle" });
    }
  }

  return (
    <Card title={t("terminal.title")} className="page-section terminal-card">
      {!allowed ? (
        <p>
          <CliText>{t("terminal.unavailable")}</CliText>
        </p>
      ) : step.step === "open" ? (
        <Suspense fallback={<Loading />}>
          <TerminalPanel
            key={step.key}
            runnerId={runner.id}
            runnerName={runner.hostname}
            onReconnect={() => void start()}
            onClose={() => setStep({ step: "idle" })}
          />
        </Suspense>
      ) : (
        <>
          <p className="warning terminal-warning">
            <strong>{t("terminal.warning")}</strong>
          </p>
          <FormAlert message={error} />
          <Button variant="primary" onClick={() => void start()} loading={step.step === "checking"} loadingText={t("terminal.checking")}>
            {t("terminal.open")}
          </Button>
        </>
      )}
      {step.step === "stepUp" && (
        <StepUpDialog
          scope={`terminal:${runner.id}`}
          action={t("terminal.stepUpAction", { name: runner.hostname })}
          onCancel={() => setStep({ step: "idle" })}
          onGranted={() =>
            void loadTerminalMessages().then(
              (m) => {
                m.addTerminalMessages(i18n);
                setStep({ step: "open", key: Date.now() });
              },
              (err: unknown) => {
                setError(errorMessage(t, err));
                setStep({ step: "idle" });
              },
            )
          }
        />
      )}
    </Card>
  );
}
