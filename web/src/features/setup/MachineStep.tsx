import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { useNotify } from "../../ui/notify";
import { stepsOf } from "../machines/readiness";
import { Approval, InstallSteps, type useEnrollment } from "../runners/AddRunner";
import { useRunner, useRunnerAction } from "../runners/api";
import { CliSetupCard } from "../runners/CliSetup";
import { EgressCheckSection } from "../runners/EgressCheck";
import { ProjectsForm } from "../runners/ProjectsForm";
import { LIVE_MS } from "./api";
import { First, Trouble, Waiting } from "./parts";
import type { Machine, StepId } from "./steps";

const machinePath = (id: string) => `/machines/${encodeURIComponent(id)}`;

/**
 * Step 4: the machine of KIN-266 inside the guide. What it lacks comes from the machines' own rule (readiness.ts); the
 * first thing missing is the one shown.
 */
export function MachineStep({ machine, projectId, done, enrollment }: {
  machine: Machine | undefined;
  projectId: string | undefined;
  done: boolean;
  /** Held by the page: the one-time token is shown only once, so closing the step must not lose it. */
  enrollment: ReturnType<typeof useEnrollment>;
}) {
  const { t } = useTranslation();
  if (!machine) {
    const waits = enrollment.issued && !enrollment.dead;
    return (
      <>
        {enrollment.issued ? (
          <InstallSteps enrollment={enrollment} issued={enrollment.issued} />
        ) : (
          <>
            <FormAlert message={enrollment.error} />
            <div className="form-actions">
              <Button variant="primary" loading={enrollment.issuing} loadingText={t("form.submitting")} onClick={() => void enrollment.issue()}>
                {t("setupGuide.showCommand")}
              </Button>
              <Link to="/machines/add" className="tap-link">
                {t("setupGuide.overSsh")}
              </Link>
            </div>
          </>
        )}
        {enrollment.dead && <output>{t("addRunner.tokenDead")}</output>}
        {waits && <Waiting>{t("setupGuide.waitingForMachine")}</Waiting>}
        {enrollment.issued && (
          <Trouble
            docs="troubleshooting/#machine"
            causes={[t("setupGuide.cause_address"), t("setupGuide.cause_token"), t("setupGuide.cause_paste")]}
          />
        )}
      </>
    );
  }
  const { runner, check } = machine;
  const name = runner.hostname;
  const open = (
    <p>
      <Link to={machinePath(runner.id)}>{t("setupGuide.openMachine", { name })}</Link>
    </p>
  );
  const another = (
    <p>
      <Link to="/machines">{t("setupGuide.anotherMachine")}</Link>
    </p>
  );
  if (done) return open;
  const first = stepsOf(runner, check).find((s) => s.step !== "cli" && s.state !== "done");
  switch (first?.step) {
    case "approve":
      return (
        <>
          <output>{t("setupGuide.machineAppeared", { name })}</output>
          <p>{t("setupGuide.fingerprintWhy")}</p>
          <Approval runner={runner} project={projectId} />
          <Trouble docs="troubleshooting/#machine" causes={[t("setupGuide.cause_fingerprint"), t("setupGuide.cause_fingerprintCommand")]} />
        </>
      );
    case "enable":
      return (
        <>
          <p className="warning">{t("setupGuide.machineDisabled", { name })}</p>
          {open}
          {another}
        </>
      );
    case "online":
      return (
        <>
          <Waiting>{t("addRunner.state_approved", { name })}</Waiting>
          <Trouble docs="troubleshooting/#machine" causes={[t("setupGuide.cause_service"), t("setupGuide.cause_asleep"), t("setupGuide.cause_linger")]} />
          {open}
          {another}
        </>
      );
    case "ipv4":
      // Just approved: the list of checks does not have the machine yet, and a new one starts with the check off.
      if (!check) return <Waiting>{t("setupGuide.checkingMachine")}</Waiting>;
      return (
        <>
          <p>{t(first.state === "todo" ? "setupGuide.ipv4Why" : "machines.ipv4Waiting")}</p>
          <EgressCheckSection runner={runner} headingLevel={3} />
          <Trouble docs="network/#ipv4" causes={[t("setupGuide.cause_ipv4Unknown"), t("setupGuide.cause_ipv4Changes")]} />
        </>
      );
    default: // connected, but for no project or for others
      return <GiveProject key={runner.id} machine={machine} projectId={projectId} />;
  }
}

function GiveProject({ machine: { runner }, projectId }: { machine: Machine; projectId: string | undefined }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(runner.id);
  return (
    <>
      <p>{t("setupGuide.machineOtherProject", { name: runner.hostname })}</p>
      <ProjectsForm
        runner={runner}
        preselect={projectId}
        headingLevel={3}
        busy={action.isPending}
        onSubmit={async (projectIds) => {
          await action.mutateAsync({ kind: "projects", projectIds });
          notify(t("runners.projectsSaved", { name: runner.hostname }));
        }}
      />
    </>
  );
}

/** Step 5: Claude Code or Codex on that machine, installed and signed in (the card of KIN-290). */
export function CliStep({ machine, onOpen }: { machine: Machine | undefined; onOpen: (id: StepId) => void }) {
  const { t } = useTranslation();
  const connected = machine?.runner.status === "approved" && machine.runner.availability === "online";
  const live = useRunner(connected ? machine.runner.id : "", LIVE_MS);
  if (!connected) {
    return (
      <First step="machine" onOpen={onOpen}>
        {t("setupGuide.machineFirst")}
      </First>
    );
  }
  const runner = live.data ?? machine.runner;
  if (live.isError && !live.data) return <FormAlert message={errorMessage(t, live.error)} />;
  // An agent that predates the report says nothing; that does not hold the guide up.
  if (!runner.clis?.length) return <p>{t("setupGuide.cliSilent", { name: runner.hostname })}</p>;
  return (
    <>
      <CliSetupCard runner={runner} headingLevel={3} />
      <Trouble
        docs="cli-login/"
        causes={[t("setupGuide.cause_cliWhere", { name: runner.hostname }), t("setupGuide.cause_cliDelay"), t("setupGuide.cause_cliPath")]}
      />
    </>
  );
}
