import { useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Runner, RunnerInstall } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { Name } from "../../ui/CliText";
import { Command } from "../../ui/Command";
import { CopyButton } from "../../ui/CopyButton";
import { DescriptionList } from "../../ui/DescriptionList";
import { Dialog } from "../../ui/Dialog";
import { errorMessage } from "../../ui/errors";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useRunnerChecks } from "../network/runnerChecks";
import { useCreateEnrollmentToken, useEnrollmentTokens, useRunner, useRunnerAction } from "./api";
import { addressReach, ciApplies, defaultInstallOptions, installCommand, installDocsUrl, platforms, serverAddress, type InstallOptions } from "./install";
import { runnersKey } from "./queries";
import { ProjectsForm } from "./RunnerPage";
import "./runners.css";

// KIN-290: the next step after the machine is online; loaded then.
const EgressCheckSection = lazy(() => import("./EgressCheck").then((m) => ({ default: m.EgressCheckSection })));
const CliSetupCard = lazy(() => import("./CliSetup").then((m) => ({ default: m.CliSetupCard })));

const POLL_MS = 3000;

interface Issued {
  id: string;
  token: string;
  expiresAt: string;
  install: RunnerInstall;
}

/** A one-time enrollment token as this page holds it (never in a cache) and what became of it, read every 3 s. */
export function useEnrollment() {
  const { t } = useTranslation();
  const create = useCreateEnrollmentToken();
  const [issued, setIssued] = useState<Issued | null>(null);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState(false);
  const tokens = useEnrollmentTokens(issued && !done ? POLL_MS : false);
  const current = issued ? tokens.data?.find((tok) => tok.id === issued.id) : undefined;
  if (!done && current?.runnerId) setDone(true); // a used token does not change any more

  async function issue() {
    setError(undefined);
    try {
      const r = await create.mutateAsync();
      create.reset(); // drop the response (with the token) from the mutation cache
      setIssued({ id: r.enrollmentToken.id, token: r.token, expiresAt: r.enrollmentToken.expiresAt, install: r.install });
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }
  return {
    issued,
    issue,
    issuing: create.isPending,
    error,
    /** Expired or revoked: no machine can use it any more. */
    dead: current?.state === "expired" || current?.state === "revoked",
    runnerId: current?.runnerId,
  };
}

/** "Add runner" (KIN-266): copy the command, paste the token when the installer asks, approve the machine here. */
export function AddRunnerDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const enrollment = useEnrollment();
  const { issued, issue, dead, runnerId, error } = enrollment;
  const runner = useRunner(runnerId ?? "", POLL_MS);
  const r = runnerId ? runner.data : undefined;
  const state = r && stateOf(r);
  const checks = useRunnerChecks(POLL_MS); // KIN-289: no AI work until the Owner chose about its public IPv4
  const undecided = checks.data?.some((c) => c.runnerId === runnerId && c.mode === "undecided");
  const asked = useRef(false);
  useEffect(() => {
    if (asked.current) return; // one token per opening, also under StrictMode
    asked.current = true;
    void issue();
  });
  const status = useRef<HTMLOutputElement>(null);
  useEffect(() => {
    if (!state) return;
    void qc.invalidateQueries({ queryKey: runnersKey, exact: true }); // the list behind the dialog shows the machine too
    // The control that had the focus may be gone with the previous step.
    if (!document.activeElement || document.activeElement === document.body) status.current?.focus();
  }, [qc, state]);

  const waiting = (issued && !dead && !runnerId) || state === "approved";
  const online = undecided ? "addRunner.state_online_ipv4" : r && needsCli(r) ? "addRunner.state_online_cli" : "addRunner.state_online";
  const text = r ? t(state === "online" ? online : `addRunner.state_${stateOf(r)}`, { name: r.hostname }) : dead ? t("addRunner.tokenDead") : issued ? t("addRunner.waiting") : "";
  return (
    <Dialog
      title={t("runners.add")}
      onClose={onClose}
      footer={
        <>
          {r ? (
            <Link to={`/runners/${encodeURIComponent(r.id)}`} className={buttonClass("ghost")}>
              {t("addRunner.open")}
            </Link>
          ) : (
            <Link to="/servers/add" className={buttonClass("ghost")}>
              {t("addRunner.overSsh")}
            </Link>
          )}
          {state && state !== "pending" ? (
            <Button variant="primary" onClick={onClose}>
              {t("users.done")}
            </Button>
          ) : (
            <Button onClick={onClose}>{t("addRunner.close")}</Button>
          )}
        </>
      }
    >
      {/* One region for the whole flow, so each change of the state is announced. */}
      <output ref={status} tabIndex={-1} className="add-runner-status">
        {waiting && <span className="spinner" aria-hidden="true" />}
        <span>{text}</span>
      </output>
      {runnerId ? (
        r ? (
          <EnrolledRunner runner={r} />
        ) : runner.isError ? (
          <ErrorState message={errorMessage(t, runner.error)} onRetry={() => void runner.refetch()} />
        ) : (
          <Loading />
        )
      ) : issued ? (
        <InstallSteps enrollment={enrollment} issued={issued} />
      ) : error ? (
        <ErrorState message={error} onRetry={() => void issue()} />
      ) : (
        <Loading />
      )}
    </Dialog>
  );
}

/** The command with its options and, apart from it, the one-time token. Shared with the setup guide. */
export function InstallSteps({ enrollment, issued }: { enrollment: ReturnType<typeof useEnrollment>; issued: Issued }) {
  const { t, i18n } = useTranslation();
  const [options, setOptions] = useState(defaultInstallOptions);
  const { install } = issued;
  const { dead } = enrollment;
  const tokenHeading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    // The button that asked for this token is gone; a dialog that just opened keeps the focus on its title.
    if (issued.id && (!document.activeElement || document.activeElement === document.body)) tokenHeading.current?.focus();
  }, [issued.id]);
  return (
    <div className="add-runner">
      <p>{t("addRunner.commandText")}</p>
      <Command
        command={installCommand(install, options)}
        copyLabel={t("runners.copyCommand")}
        failedHint={t("runners.copyFailed")}
        variant={dead ? undefined : "primary"}
      />
      {!install.version && <p className="field-hint">{t("addRunner.latestNote")}</p>}
      <AddressNotice address={serverAddress(install)} />
      <Options install={install} value={options} onChange={setOptions} />
      <h3 ref={tokenHeading} tabIndex={-1}>
        {t("addRunner.tokenTitle")}
      </h3>
      {dead ? (
        <>
          <FormAlert message={enrollment.error} />
          <Button variant="primary" onClick={() => void enrollment.issue()} loading={enrollment.issuing} loadingText={t("form.submitting")}>
            {t("addRunner.newToken")}
          </Button>
        </>
      ) : (
        <>
          <p>{t("addRunner.tokenText", { date: formatDateTime(issued.expiresAt, i18n.language) })}</p>
          <div className="add-runner-token">
            <code className="secret-value link">{issued.token}</code>
            <CopyButton text={issued.token} label={t("runners.copyToken")} failedHint={t("runners.copyFailed")} />
          </div>
        </>
      )}
    </div>
  );
}

function AddressNotice({ address }: { address: string }) {
  const { t, i18n } = useTranslation();
  const reach = addressReach(address);
  if (reach === "ok") return null;
  return (
    <p className="warning" role="note">
      {t(`addRunner.reach_${reach}`)}{" "}
      <a href={installDocsUrl(i18n.language)} target="_blank" rel="noopener noreferrer">
        {t("addRunner.reachLink")}
      </a>
    </p>
  );
}

function Options({ install, value, onChange }: { install: RunnerInstall; value: InstallOptions; onChange: (o: InstallOptions) => void }) {
  const { t } = useTranslation();
  const id = useId();
  const mac = value.platform === "macos";
  const ci = ciApplies(install, value);
  const system = value.system || ci;
  return (
    <details className="learn-more add-runner-options">
      <summary>{t("addRunner.options")}</summary>
      <fieldset className="segmented" aria-describedby={value.platform === "linux" ? undefined : `${id}-platform`}>
        <legend>{t("addRunner.platform")}</legend>
        {platforms.map((p) => (
          <label key={p}>
            <input type="radio" name={`${id}-platform`} checked={value.platform === p} onChange={() => onChange({ ...value, platform: p })} />
            {t(`addRunner.platform_${p}`)}
          </label>
        ))}
      </fieldset>
      {value.platform !== "linux" && (
        <p id={`${id}-platform`} className="field-hint">
          {t(`addRunner.hint_${value.platform}`)}
        </p>
      )}
      {!mac && (
        <>
          <fieldset className="segmented" aria-describedby={`${id}-service`}>
            <legend>{t("addRunner.service")}</legend>
            <label>
              <input type="radio" name={`${id}-service`} checked={!system} disabled={ci} onChange={() => onChange({ ...value, system: false })} />
              {t("addRunner.service_user")}
            </label>
            <label>
              <input type="radio" name={`${id}-service`} checked={system} onChange={() => onChange({ ...value, system: true })} />
              {t("addRunner.service_system")}
            </label>
          </fieldset>
          <p id={`${id}-service`} className="field-hint">
            {t(system ? "addRunner.hint_system" : "addRunner.hint_user")}
          </p>
          {install.ciWorkloads && (
            <>
              <label className="check">
                <input
                  type="checkbox"
                  checked={value.ci}
                  aria-describedby={`${id}-ci`}
                  onChange={(e) => onChange({ ...value, ci: e.target.checked })}
                />
                <span>{t("addRunner.ci")}</span>
              </label>
              <p id={`${id}-ci`} className="field-hint">
                {t("addRunner.hint_ci")}
              </p>
            </>
          )}
        </>
      )}
    </details>
  );
}

const osName = (os: string) => ({ linux: "Linux", darwin: "macOS" })[os] ?? os;

/** The machine that used the token, with its fingerprint and approval while it waits for one. */
function EnrolledRunner({ runner: r }: { runner: Runner }) {
  const { t } = useTranslation();
  return (
    <div className="add-runner">
      <DescriptionList
        items={[
          { label: t("runners.hostname"), value: <Name>{r.hostname}</Name> },
          { label: t("addRunner.system"), value: `${osName(r.os)} (${r.arch})` },
          { label: t("runners.version"), value: r.agentVersion || r.version || t("runners.unknown") },
        ]}
      />
      {r.status === "pending" && <Approval runner={r} />}
      {stateOf(r) === "online" && (
        <Suspense fallback={<Loading />}>
          <EgressCheckSection runner={r} headingLevel={3} />
          <CliSetupCard runner={r} headingLevel={3} />
        </Suspense>
      )}
    </div>
  );
}

function stateOf(r: Runner): "pending" | "approved" | "online" | "blocked" {
  if (r.status === "pending") return "pending";
  if (r.status !== "approved") return "blocked";
  return r.availability === "online" ? "online" : "approved";
}

/** The runner said that none of its AI CLIs can work yet (KIN-290); one that predates the report said nothing. */
const needsCli = (r: Runner) =>
  !!r.clis?.length && r.clis.every((c) => c.installed === false || (c.installed && c.login === "signed_out"));

function Approval({ runner }: { runner: Runner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(runner.id);
  return (
    <>
      <p>
        {t("addRunner.compare")} <code className="fingerprint">{runner.fingerprint}</code>
      </p>
      <ProjectsForm
        runner={runner}
        headingLevel={3}
        busy={action.isPending}
        onSubmit={async (projectIds) => {
          await action.mutateAsync({ kind: "approve", projectIds });
          notify(t("runners.approved", { name: runner.hostname }));
        }}
      />
    </>
  );
}
