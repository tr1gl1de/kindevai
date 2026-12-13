import { useEffect, useId, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import type { AgentUpdateResult, Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Command } from "../../ui/Command";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { useUpdateAgent, useUpdateAgents } from "../runners/api";
import { canUpdateAgent, UPGRADE_COMMAND } from "./model";

// KIN-232: updating a server's agent from the panel. The Control Plane sends only its own release; the agent
// downloads it from GitHub, checks its SHA-256, restarts and rolls back if it does not reconnect. Owner only, after a
// confirmation and a step-up; audited.

/** How often the server is re-read while an update is pending, and for how long. */
const POLL_MS = 5_000;
const PENDING_MS = 5 * 60_000;

type StepUp = { scope: string; methods: StepUpMethod[] };

/** The last self-update the agent reported, in one line. */
function LastUpdate({ u }: { u: AgentUpdateResult }) {
  const { t, i18n } = useTranslation();
  const date = formatDateTime(u.at, i18n.language);
  if (u.status === "updated") {
    return <p className="muted small">{t("servers.lastUpdated", { from: u.from || "?", version: u.version, date })}</p>;
  }
  const key = u.status === "rolled_back" ? "servers.lastRolledBack" : "servers.lastFailed";
  return (
    <p className="warning">
      {t(key, { version: u.version, date })}
      {u.error && <> {t("servers.lastUpdateError", { error: u.error })}</>}
    </p>
  );
}

/**
 * The agent card of a machine's page: shown when the agent is outdated or reported an update. `onlyAttention` leaves out
 * an agent that is up to date, unless its update was started from this card (KIN-275: the first tab).
 */
export function AgentUpdateCard({ runner: r, onlyAttention = false }: { runner: Runner; onlyAttention?: boolean }) {
  const { t } = useTranslation();
  const update = useUpdateAgent(r.id);
  const qc = useQueryClient();
  const notify = useNotify();
  const hintId = useId();
  const [confirm, setConfirm] = useState(false);
  const [stepUp, setStepUp] = useState<StepUp>();
  const [error, setError] = useState<string>();
  const [pending, setPending] = useState<{ to: string; requestId: string; until: number }>();
  const last = r.capabilities?.update ?? null;
  const outdated = r.agentStatus === "outdated";
  const done = pending && (r.agentVersion === pending.to || last?.requestId === pending.requestId);
  const running = r.agentUpdatePending ?? undefined; // KIN-257: requested (maybe elsewhere), no outcome yet

  // While an update runs (requested here or reported running by the Control Plane), re-read the server until its
  // agent reports the new version or the outcome arrives.
  const runningId = running?.requestId;
  useEffect(() => {
    const mine = pending !== undefined && !done;
    if (!mine && !runningId) return;
    const timer = window.setInterval(() => {
      if (mine && Date.now() > pending.until) setPending(undefined);
      else void qc.invalidateQueries({ queryKey: ["runners", r.id], exact: true });
    }, POLL_MS);
    return () => window.clearInterval(timer);
  }, [pending, done, runningId, qc, r.id]);

  if (!outdated && !last && !pending && !running) return null;
  if (onlyAttention && !outdated && !pending && !running && last?.status === "updated") return null;

  async function run() {
    setError(undefined);
    try {
      const res = await update.mutateAsync();
      setPending({ to: res.to, requestId: res.requestId, until: Date.now() + PENDING_MS });
      notify(t("servers.updateRequested", { version: res.to }));
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else setError(errorMessage(t, err));
    } finally {
      setConfirm(false);
    }
  }

  const waiting = (pending !== undefined && !done) || running !== undefined;
  const waitingFor = pending && !done ? pending.to : running?.to;
  return (
    <Card title={t("servers.agentCardTitle")} className="page-section agent-update">
      {outdated && (
        <p>{t("servers.agentBehind", { agent: r.agentVersion || r.version || "?", cp: r.controlPlaneVersion ?? "?" })}</p>
      )}
      <FormAlert message={error} />
      {waiting && (
        <p className="muted">
          <output>{t("servers.updatePending", { version: waitingFor ?? "" })}</output>
        </p>
      )}
      {last && <LastUpdate u={last} />}
      {outdated && (canUpdateAgent(r) || running) && (
        <div className="form-actions">
          <Button
            variant="primary"
            disabled={waiting}
            loading={update.isPending}
            loadingText={t("form.submitting")}
            aria-describedby={hintId}
            onClick={() => setConfirm(true)}
          >
            {t("servers.updateAgent")}
          </Button>
          <span id={hintId} className="field-hint">
            {t("servers.updateAgentHint", { version: r.controlPlaneVersion ?? "" })}
          </span>
        </div>
      )}
      {outdated && !canUpdateAgent(r) && !running && (
        <>
          <p className="muted">{t("servers.updateManual")}</p>
          <Command command={UPGRADE_COMMAND} copyLabel={t("servers.copyCommand")} failedHint={t("servers.copyFailed")} />
        </>
      )}
      {confirm && (
        <ConfirmDialog
          title={t("servers.updateConfirmTitle", { name: r.hostname })}
          text={t("servers.updateConfirmText", { version: r.controlPlaneVersion ?? "" })}
          confirmLabel={t("servers.updateConfirm")}
          cancelLabel={t("users.cancel")}
          busy={update.isPending}
          onConfirm={() => void run()}
          onCancel={() => setConfirm(false)}
        />
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("servers.updateStepUpAction", { name: r.hostname })}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void run();
          }}
        />
      )}
    </Card>
  );
}

/** The list's bulk action: update every outdated agent that can update itself, after a confirmation and a step-up. */
export function UpdateOutdatedAgents({ runners }: { runners: Runner[] }) {
  const { t } = useTranslation();
  const update = useUpdateAgents();
  const notify = useNotify();
  const [confirm, setConfirm] = useState(false);
  const [stepUp, setStepUp] = useState<StepUp>();
  const [error, setError] = useState<string>();
  const targets = runners.filter(canUpdateAgent);
  if (targets.length === 0 && !error) return null;

  async function run() {
    setError(undefined);
    try {
      const res = await update.mutateAsync(targets.map((r) => r.id));
      const requested = res.results.filter((x) => x.status === "requested").length;
      const refused = res.results.length - requested;
      notify(
        refused > 0
          ? t("servers.bulkRequestedSome", { count: requested, refused })
          : t("servers.bulkRequested", { count: requested }),
      );
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else setError(errorMessage(t, err));
    } finally {
      setConfirm(false);
    }
  }

  return (
    <>
      {targets.length > 0 && (
        <Button variant="secondary" loading={update.isPending} loadingText={t("form.submitting")} onClick={() => setConfirm(true)}>
          {t("servers.updateOutdated", { count: targets.length })}
        </Button>
      )}
      <FormAlert message={error} />
      {confirm && (
        <ConfirmDialog
          title={t("servers.bulkConfirmTitle", { count: targets.length })}
          text={t("servers.bulkConfirmText", {
            names: targets.map((r) => r.hostname).join(", "),
            version: targets[0]?.controlPlaneVersion ?? "",
          })}
          confirmLabel={t("servers.updateConfirm")}
          cancelLabel={t("users.cancel")}
          busy={update.isPending}
          onConfirm={() => void run()}
          onCancel={() => setConfirm(false)}
        />
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("servers.bulkStepUpAction", { count: targets.length })}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void run();
          }}
        />
      )}
    </>
  );
}
