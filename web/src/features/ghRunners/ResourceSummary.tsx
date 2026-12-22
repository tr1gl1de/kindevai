import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { DockerMode, NodeBudget, Schedule } from "../../api/types";
import { errorMessage, useShownData } from "../../ui/errors";
import { ErrorState } from "../../ui/feedback";
import { numberFormat } from "../../ui/intl";
import { LimitGauge } from "../../ui/LimitGauge";
import { Skeleton } from "../../ui/Skeleton";
import { useNodeBudget, useNodePolicy } from "../servers/api";
import { useDockerModes, useNodeSchedule } from "./api";
import { planFit, shortfall, type Shortfall } from "./deploy";
import { formatGib, toCores, toGib } from "./limits";
import { pauses, triggers } from "./policy";
import { RunsOn } from "./RunsOn";
import { scheduleIssues, scheduleOpen } from "./schedule";

export const MODE_KEY = { dind: "mode_dind", isolated: "mode_isolated", "host-socket": "mode_host_socket" } as const;
export const RISK = { dind: "dind_privileged", isolated: "isolated_no_docker", "host-socket": "host_socket_root" } as const;

export interface Plan {
  nodeId: string;
  machine?: string;
  online: boolean;
  repository?: string;
  count: number;
  cpuMillis: number;
  memoryBytes: number;
  labels: string[];
  dockerMode: DockerMode;
  /** The runners' own schedule; without one the machine's applies. */
  schedule?: Schedule;
}

/**
 * The review before the start (KIN-588), beside the form and always in step with it: what the runners take of the
 * machine and what is left, and in plain words what will happen on the machine and on GitHub.
 */
export function ResourceSummary({ plan }: { plan: Plan }) {
  const { t } = useTranslation();
  return (
    <aside className="gh-summary-panel" aria-labelledby="gh-summary-title">
      <h2 id="gh-summary-title">{t("ghDeploy.summaryTitle")}</h2>
      {plan.machine ? <Room plan={plan} /> : <p className="muted">{t("ghDeploy.summaryEmpty")}</p>}
      {plan.machine && <Effects plan={plan} />}
    </aside>
  );
}

function useUnits() {
  const { t, i18n } = useTranslation();
  const n = (v: number) => numberFormat(i18n.language, { maximumFractionDigits: 2 }).format(v);
  return {
    n,
    cpu: (millis: number) => `${n(toCores(millis))} ${t("ghPolicy.unitShort_cores")}`,
    gib: (bytes: number) => formatGib(bytes, i18n.language, t("ghPolicy.unitShort_gib")),
  };
}

/** The runners' share of the machine's CI capacity and what is left, or what is too much and what to reduce. */
function Room({ plan }: { plan: Plan }) {
  const { t } = useTranslation();
  const q = useNodeBudget(plan.nodeId);
  const b = useShownData(q);
  if (!b) {
    return q.isError ? <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} /> : <Skeleton lines={3} />;
  }
  return <Fit b={b} plan={plan} />;
}

function Fit({ b, plan }: { b: NodeBudget; plan: Plan }) {
  const { t } = useTranslation();
  const units = useUnits();
  const { count, cpuMillis, memoryBytes } = plan;
  const fit = planFit(b, count, cpuMillis, memoryBytes);
  const short = shortfall(b, count, cpuMillis, memoryBytes);
  if (!fit.limited) return <p>{t("ghDeploy.freeUnlimited")}</p>;
  const left = [fit.cpuLeft === null ? "" : units.cpu(fit.cpuLeft), fit.memoryLeft === null ? "" : units.gib(fit.memoryLeft)].filter(Boolean).join(", ");
  return (
    <>
      {b.capacity.cpuMillis > 0 && (
        <LimitGauge label={t("ghRunners.gauge_cpu")} value={toCores(b.allocated.cpuMillis + count * cpuMillis)} limit={toCores(b.capacity.cpuMillis)}
          format={(v) => `${units.n(v)} ${t("ghPolicy.unitShort_cores")}`} size="compact" />
      )}
      {b.capacity.memoryBytes > 0 && (
        <LimitGauge label={t("ghRunners.gauge_memory")} value={toGib(b.allocated.memoryBytes + count * memoryBytes)} limit={toGib(b.capacity.memoryBytes)}
          format={(v) => `${units.n(v)} ${t("ghPolicy.unitShort_gib")}`} size="compact" />
      )}
      {short.length === 0 ? (
        <p>
          <strong>{t("ghDeploy.fits")}</strong> {t("ghDeploy.leftFor", { size: left })}
        </p>
      ) : (
        <div className="warning gh-short">
          {short.map((s) => (
            <p key={s.resource}>
              <Advice s={s} count={count} />
            </p>
          ))}
          <p>{t("ghDeploy.mayStill")}</p>
        </div>
      )}
    </>
  );
}

function Advice({ s, count }: { s: Shortfall; count: number }) {
  const { t } = useTranslation();
  const units = useUnits();
  const size = s.resource === "cpu" ? units.cpu : units.gib;
  const fewer = s.maxCount >= 1 && s.maxCount < count;
  const each = s.maxEach === null ? "" : s.resource === "cpu" ? units.n(toCores(s.maxEach)) : units.gib(s.maxEach);
  const lower = fewer && each
    ? t(`ghDeploy.lower_both_${s.resource}`, { count: s.maxCount, each })
    : fewer
      ? t("ghDeploy.lower_count", { count: s.maxCount })
      : each
        ? t(`ghDeploy.lower_each_${s.resource}`, { each })
        : t("ghDeploy.lower_none");
  return (
    <>
      <strong>{t(`ghDeploy.short_${s.resource}`, { over: size(s.over) })}</strong> {lower}
    </>
  );
}

/** What the start does, in words: on the machine, then on GitHub. */
function Effects({ plan }: { plan: Plan }) {
  const { t } = useTranslation();
  const units = useUnits();
  const policy = useNodePolicy(plan.nodeId);
  const p = policy.data?.policy;
  const [now] = useState(() => new Date());
  const mode = useDockerModes(plan.nodeId).data?.modes.find((m) => m.mode === plan.dockerMode);
  const machineSchedule = useNodeSchedule(plan.nodeId).data?.schedule;
  const schedule = plan.schedule ?? machineSchedule;
  // A schedule still being typed says nothing yet; no schedule is always open.
  const closed = !!schedule && !scheduleIssues(schedule).some((i) => i.level === "error") && !scheduleOpen(schedule, now);
  const { count, machine, repository, labels } = plan;
  return (
    <>
      <h3>{t("ghDeploy.onMachine")}</h3>
      <p>{t("ghDeploy.containers", { context: plan.dockerMode === "dind" ? "dind" : undefined, count, machine: machine ?? "", cpu: units.n(toCores(plan.cpuMillis)), memory: units.gib(plan.memoryBytes) })}</p>
      <p className={plan.dockerMode === "host-socket" ? "warning" : undefined}>{t(`ghRunners.risk_${RISK[plan.dockerMode]}`)}</p>
      {mode && !mode.available && <p className="warning">{t("ghDeploy.modeRefused", { mode: t(`ghDeploy.${MODE_KEY[plan.dockerMode]}`) })}</p>}
      {closed && <p className="warning">{t(schedule.windows.length ? "ghDeploy.scheduleClosed" : "ghDeploy.scheduleNever")}</p>}
      {!plan.online && <p className="warning">{t("ghDeploy.offlineStart")}</p>}
      <p className="muted">
        {t(!p ? "ghDeploy.autoUnknown" : !pauses(p) ? "ghDeploy.autoOff" : !triggers(p) ? "ghDeploy.autoNoTrigger" : p.autoResume ? "ghDeploy.autoOn" : "ghDeploy.autoOnManualResume")}{" "}
        <Link to={`/machines/${encodeURIComponent(plan.nodeId)}/policy`}>{t("ghDeploy.autoEdit")}</Link>
      </p>
      <h3>{t("ghDeploy.onGitHub")}</h3>
      {repository ? (
        <>
          <p>{t("ghDeploy.registers", { count, repository, labels: labels.join(", ") })}</p>
          <RunsOn labels={labels} />
        </>
      ) : (
        <p className="muted">{t("ghDeploy.chooseRepository")}</p>
      )}
    </>
  );
}
