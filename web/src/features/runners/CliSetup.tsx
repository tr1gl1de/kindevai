import { useEffect, useId, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { isApiError } from "../../api/client";
import type { CLIInstall, CLIStatus, Runner } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Command } from "../../ui/Command";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { ExternalLink } from "../../ui/ExternalLink";
import { errorMessage } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { Meter } from "../../ui/Meter";
import { Spinner } from "../../ui/Spinner";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { useInstallCli } from "./api";
import { cliPathDocsUrl } from "./install";
import "./cliSetup.css";

/*
 * KIN-290: is Claude Code / Codex on this machine, is it signed in, and what to do next. Nothing is installed by itself:
 * the command to run by hand is always there, and where the runner allows it, so is a button. The panel sends only the
 * CLI's name; the runner downloads the vendor's package and checks its signature.
 */

const NAMES: Record<string, string> = { claude: "Claude Code", codex: "Codex" };
const INSTALLING_MS = 2_000;
const SETUP_MS = 10_000; // until a CLI is ready: a sign-in on the machine shows here by itself

type State = "ready" | "sign_in" | "login_unknown" | "missing" | "outside" | "unknown";

/** What the runner says about a CLI, as one state. */
export function cliState(c: CLIStatus): State {
  if (c.installed === null) return "unknown";
  if (!c.installed) return c.outsidePath ? "outside" : "missing";
  return c.login === "signed_in" ? "ready" : c.login === "signed_out" ? "sign_in" : "login_unknown";
}

const TONES: Record<State, Tone> = {
  ready: "success", sign_in: "warning", login_unknown: "neutral", missing: "neutral", outside: "warning", unknown: "neutral",
};

type Running = CLIInstall & { phase: Exclude<CLIInstall["phase"], "installed" | "failed"> };
const running = (i?: CLIInstall | null): i is Running => i != null && i.phase !== "installed" && i.phase !== "failed";

/** "2.1.332 (Claude Code)" and "codex-cli 0.177.3" as the number alone. */
const versionOf = (v: string) => /\d+(\.\d+)+[\w.-]*/.exec(v)?.[0] ?? v;

/** A refusal in this feature's words; anything else as everywhere. */
function refusal(t: TFunction, e: unknown) {
  if (isApiError(e)) {
    switch (e.code) {
      case "cli_installed":
      case "cli_install_running":
      case "cli_install_unavailable":
      case "runner_offline":
        return t(`cliSetup.refused_${e.code}`);
    }
  }
  return errorMessage(t, e);
}

export function CliSetupCard({ runner: r, headingLevel = 2 }: { runner: Runner; headingLevel?: 2 | 3 }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const clis = r.clis ?? [];
  const i = r.cliInstall;
  const active = running(i) ? i : undefined;
  const busy = active !== undefined;
  const states = clis.map(cliState);
  const unfinished = !states.includes("ready") || states.includes("sign_in"); // one CLI is enough
  const every = busy ? INSTALLING_MS : unfinished ? SETUP_MS : 0;
  useEffect(() => {
    if (!every) return;
    const timer = window.setInterval(() => void qc.invalidateQueries({ queryKey: ["runners", r.id], exact: true }), every);
    return () => window.clearInterval(timer);
  }, [every, qc, r.id]);

  const install = useInstallCli(r.id);
  const [ask, setAsk] = useState<string>();
  const [stepUp, setStepUp] = useState<{ cli: string; scope: string; methods: StepUpMethod[] }>();
  const [error, setError] = useState<string>();
  const status = useRef<HTMLOutputElement>(null);
  if (clis.length === 0) return null;

  async function run(cli: string) {
    setError(undefined);
    try {
      await install.mutateAsync(cli);
      status.current?.focus(); // the button is gone
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp({ cli, ...su });
      else setError(refusal(t, err));
    } finally {
      setAsk(undefined);
    }
  }

  const name = (cli: string) => NAMES[cli] ?? cli;
  return (
    <Card title={t("cliSetup.title")} headingLevel={headingLevel} id="machine-clis" className="page-section cli-setup">
      <p className="muted">{t("cliSetup.intro")}</p>
      <FormAlert message={error} />
      {/* One region for the whole card: the steps of an install are announced, its percentage is not. */}
      <output ref={status} tabIndex={-1} className="cli-setup-status">
        {active && (
          <>
            <Spinner />
            <span>{t(`cliSetup.phase_${active.phase}`, { name: name(active.cli) })}</span>
          </>
        )}
        {i?.phase === "installed" && clis.some((c) => c.name === i.cli && c.managed) && (
          <span>{t("cliSetup.installed", { name: name(i.cli), version: i.version })}</span>
        )}
      </output>
      {i?.phase === "downloading" && (
        <Meter label={t("cliSetup.download", { name: name(i.cli), version: i.version })} value={i.percent} valueText={`${i.percent}%`} tone="ok" active />
      )}
      <ul className="plain-list cli-setup-list">
        {clis.map((c) => (
          <li key={c.name}>
            <Cli cli={c} name={name(c.name)} level={headingLevel} folded={states.includes("ready")} online={r.availability === "online"} busy={busy || install.isPending}
              failed={i?.phase === "failed" && i.cli === c.name ? i : undefined} onInstall={() => setAsk(c.name)} />
          </li>
        ))}
      </ul>
      {ask && (
        <ConfirmDialog
          title={t("cliSetup.confirmTitle", { name: name(ask), host: r.hostname })}
          text={t("cliSetup.confirmText")}
          confirmLabel={t("cliSetup.confirm")}
          cancelLabel={t("users.cancel")}
          tone="primary"
          busy={install.isPending}
          onConfirm={() => void run(ask)}
          onCancel={() => setAsk(undefined)}
        />
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("cliSetup.stepUpAction", { name: name(stepUp.cli), host: r.hostname })}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void run(stepUp.cli);
          }}
        />
      )}
    </Card>
  );
}

function Cli({ cli: c, name, level, folded, online, busy, failed, onInstall }: {
  cli: CLIStatus;
  name: string;
  level: 2 | 3;
  /** Another CLI is ready, and one is enough: the commands for this one wait behind its name (KIN-275). */
  folded: boolean;
  online: boolean;
  busy: boolean;
  failed?: CLIInstall;
  onInstall: () => void;
}) {
  const { t, i18n } = useTranslation();
  const hintId = useId();
  const Heading = level === 2 ? "h3" : "h4";
  const state = cliState(c);
  const absent = state === "missing" || state === "outside";
  const shell = (command: string) => <Command command={command} copyLabel={t("runners.copyCommand")} failedHint={t("runners.copyFailed")} />;
  const byHand = c.install && (
    <div className="cli-setup-option">
      {shell(c.install.command)}
      {!c.install.exact && <p className="field-hint">{t("cliSetup.notExact")}</p>}
    </div>
  );
  const signIn = c.signIn && (state === "sign_in" || state === "login_unknown") && (
    <>
      <p>{t(`cliSetup.next_${state}`, { name })}</p>
      {c.signIn.options.map((o) => (
        <div key={o.method} className="cli-setup-option">
          <p className="muted">{t(`cliSetup.method_${o.method}`)}</p>
          {o.commands.map((cmd) => (
            <div key={cmd}>{shell(cmd)}</div>
          ))}
        </div>
      ))}
      {!c.signIn.exact && <p className="field-hint">{t("cliSetup.notExact")}</p>}
    </>
  );
  return (
    <>
      <div className="row cli-setup-head">
        <Heading>{name}</Heading>
        {c.installed && c.version && <span className="muted">{versionOf(c.version)}</span>}
        <Badge tone={TONES[state]}>{t(`cliSetup.state_${state}`)}</Badge>
      </div>
      {failed && (
        <p className="warning">
          {t("cliSetup.failed", { name })} {t(`cliSetup.fail_${failed.code}`, { defaultValue: t("cliSetup.fail_internal") })}
        </p>
      )}
      {state === "unknown" && <p>{t("cliSetup.next_unknown")}</p>}
      {state === "outside" && (
        <p>
          {t("cliSetup.next_outside", { name })}{" "}
          <ExternalLink href={cliPathDocsUrl(i18n.language)}>
            {t("cliSetup.pathLink")}
          </ExternalLink>
        </p>
      )}
      {absent && c.installable && (
        <div className="form-actions">
          <Button disabled={busy || !online} aria-describedby={hintId} onClick={onInstall}>
            {t(state === "missing" ? "cliSetup.install" : "cliSetup.installCopy", { name })}
          </Button>
          <span id={hintId} className="field-hint">
            {t(online ? "cliSetup.installHint" : "cliSetup.offlineHint")}
          </span>
        </div>
      )}
      {absent && c.install && (c.installable ? (
        <details className="learn-more">
          <summary>{t("cliSetup.orByHand", { name })}</summary>
          {byHand}
        </details>
      ) : (
        <>
          <p>{t("cliSetup.byHand", { name })}</p>
          {byHand}
        </>
      ))}
      {signIn &&
        (folded ? (
          <details className="learn-more">
            <summary>{t("cliSetup.howToSignIn", { name })}</summary>
            <div className="cli-setup-option">{signIn}</div>
          </details>
        ) : (
          signIn
        ))}
      {c.managed && (
        <div className="form-actions">
          <Button disabled={busy || !online || !c.installable} aria-describedby={hintId} onClick={onInstall}>
            {t("cliSetup.update", { name })}
          </Button>
          <span id={hintId} className="field-hint">
            {t("cliSetup.updateHint")}
          </span>
        </div>
      )}
    </>
  );
}
