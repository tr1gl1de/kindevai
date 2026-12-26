import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { GHRunner, GHRunnerActual, ResourcePolicy } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { errorMessage } from "../../ui/errors";
import { formatDuration } from "../../ui/format";
import { numberFormat } from "../../ui/intl";
import { formatGib } from "./limits";
import { Meter, meterTone } from "../../ui/Meter";
import { cores, reasonCode } from "./model";

const STATE_TONE: Record<GHRunnerActual, Tone> = {
  pending: "neutral",
  provisioning: "info",
  starting: "info",
  idle: "success",
  busy: "info",
  draining: "info",
  stopping: "neutral",
  suspended: "warning",
  disabled: "neutral",
  updating: "info",
  offline: "danger",
  failed: "danger",
};

/** The actual state as text with its tone (never colour alone). */
export function StateBadge({ state }: { state: GHRunnerActual }) {
  const { t } = useTranslation();
  return <Badge tone={STATE_TONE[state] ?? "neutral"}>{t(`ghRunners.state_${state}`, { defaultValue: state })}</Badge>;
}

/**
 * One badge per runner (KIN-682), the same on the list and on the runner's page: a failure leads (a lost registration,
 * then failed or offline), then what GitHub withholds from the App, then the state. The rest is said in words.
 */
export function runnerStates(t: TFunction, r: GHRunner) {
  const blocked = blockTexts(t, r);
  const state = t(`ghRunners.state_${r.actual}`, { defaultValue: r.actual });
  const app = blocked ? [{ key: "app", text: blocked.badge, muted: false }] : [];
  const was = { key: "state", text: state, muted: true };
  if (r.registration === "lost") return { badge: <Badge tone="danger">{t("ghRunners.registration_lost")}</Badge>, words: [...app, was] };
  if (STATE_TONE[r.actual] !== "danger" && blocked) return { badge: <Badge tone="warning">{blocked.badge}</Badge>, words: [was] };
  return { badge: <StateBadge state={r.actual} />, words: app };
}

/** What the Control Plane wants of the runner: the Owner's stop wins over the desired state. */
export function desiredLabel(t: TFunction, r: GHRunner): string {
  if (r.desired === "removed") return t("ghRunners.desired_removed");
  if (r.manualOff) return t("ghRunners.desired_manualOff");
  return t(`ghRunners.desired_${r.desired}`);
}

/** Limits and live usage as two distinct lines: the cap of the container, then the memory it uses now. */
export function ResourcesCell({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const unit = t("ghPolicy.unitShort_gib");
  const limit = r.resources.memoryBytes;
  const pct = r.usage && limit > 0 ? (r.usage.memoryBytes / limit) * 100 : null;
  const used = r.usage && t("ghRunners.usageMemory", { used: formatGib(r.usage.memoryBytes, lng, unit), limit: formatGib(limit, lng, unit) });
  return (
    <div className="gh-resources">
      <span>{t("ghRunners.limitsLine", { cpu: cores(r.resources.cpuMillis, lng), memory: formatGib(limit, lng, unit) })}</span>
      {used ? (
        <span className="gh-usage muted">
          <Meter size="mini" label={t("ghRunners.usageMemoryLabel", { name: r.name })} value={pct} valueText={used} tone={meterTone(pct)} />
          {used}
        </span>
      ) : (
        <span className="muted">{t("ghRunners.usageUnknown")}</span>
      )}
    </div>
  );
}

/** The short reason label (a known code or "Other reason"); nothing without a reason. */
export function ReasonLabel({ reason }: { reason?: string }) {
  const { t } = useTranslation();
  const code = reasonCode(reason);
  if (!code) return null;
  return <>{t(`ghRunners.reason_${code}`)}</>;
}

const PRESSURE = ["cpu_pressure", "memory_pressure", "io_pressure", "network_pressure"] as const;
type Pressure = (typeof PRESSURE)[number];
const isPressure = (c: string): c is Pressure => (PRESSURE as readonly string[]).includes(c);

/** The way back from a pause. A return threshold of 0 falls back to the pause one (governor/domain CPURecoveryPercent,
 * MemoryRecoveryBytes, which adds a margin for memory); what neither sets is not checked. */
function resumeText(t: TFunction, sec: (s: number) => string, { suspend, recovery }: ResourcePolicy): string {
  const cpu = recovery.cpuBelowPercent || suspend.cpuAbovePercent;
  const conditions = [
    cpu ? t("ghRunners.resume_if_cpu", { cpu }) : "",
    recovery.memoryAvailableAbovePercent
      ? t("ghRunners.resume_if_memory", { memory: recovery.memoryAvailableAbovePercent })
      : suspend.memoryAvailableBelowPercent
        ? t("ghRunners.resume_if_memoryMargin", { memory: suspend.memoryAvailableBelowPercent })
        : "",
  ].filter(Boolean);
  if (conditions.length === 0) return t("ghRunners.resume_pressure_short");
  return t("ghRunners.resume_pressure_auto", {
    conditions: conditions.length === 2 ? t("ghRunners.resume_both", { first: conditions[0]!, second: conditions[1]! }) : conditions[0]!,
    sustained: sec(recovery.sustainedSec),
    interval: sec(recovery.startupIntervalSec),
  });
}

/**
 * Why the runner is not running and what brings it back (KIN-219 AC 1). With the server's policy the text names the
 * thresholds the governor used and the recovery conditions; without it (the list) a short generic line.
 */
export function reasonTexts(
  t: TFunction,
  lng: string,
  reason: string | undefined,
  policy?: ResourcePolicy,
): { why: string; resume: string } | null {
  const code = reasonCode(reason);
  if (!code) return null;
  const sec = (s: number) => formatDuration(s * 1000, lng);
  const vars = policy
    ? {
        cpu: policy.suspend.cpuAbovePercent,
        memory: policy.suspend.memoryAvailableBelowPercent,
        sustained: sec(policy.suspend.sustainedSec),
        disk: formatGib(policy.disk.minFreeBytes, lng, t("ghPolicy.unitShort_gib")),
      }
    : { cpu: "—", memory: "—", sustained: "—", disk: "—" };
  // A threshold of 0 is not set, so no text names it (KIN-588).
  const unset = policy && { cpu_pressure: !policy.suspend.cpuAbovePercent, memory_pressure: !policy.suspend.memoryAvailableBelowPercent, disk_pressure: !policy.disk.minFreeBytes };
  const why = unset?.[code as keyof typeof unset] ? t(`ghRunners.why_${code as keyof typeof unset}_any`) : t(`ghRunners.why_${code}`, vars);
  let resume: string;
  if (isPressure(code)) {
    resume = !policy ? t("ghRunners.resume_pressure_short") : policy.autoResume ? resumeText(t, sec, policy) : t("ghRunners.resume_pressure_manual");
  } else {
    resume = t(`ghRunners.resume_${code}`);
  }
  // Without the policy (the list, or its read failed) a "why" with thresholds would read "above —%": only the
  // label and the resume line are shown.
  const needsPolicy = isPressure(code) || code === "disk_pressure";
  return { why: policy || !needsPolicy ? why : "", resume };
}

/**
 * KIN-619, KIN-621: why GitHub gives the App nothing of the repository's account ("suspended" or the refusal), undefined
 * when it does.
 */
export const appBlock = (r: GHRunner) => (r.installationSuspended ? "suspended" : r.installationRefusal);

/** The account that blocks the App, and the reasons the block causes, which would mislead. */
export const suspendedAccount = (r: GHRunner) => r.repository.split("/")[0]!;
export const shownReason = (r: GHRunner) =>
  appBlock(r) && (r.reason === "repo_unavailable" || r.reason === "registration_lost") ? undefined : r.reason;

/** The words for a blocked runner: its mark, the notice's title, why, and what an owner of the account does. */
export function blockTexts(t: TFunction, r: GHRunner) {
  const block = appBlock(r);
  if (!block) return undefined;
  const account = suspendedAccount(r);
  if (block === "suspended")
    return {
      badge: t("ghRunners.appSuspended"),
      title: t("ghRunners.suspendedTitle"),
      why: t("ghRunners.suspendedWhy", { account }),
      resume: t("ghRunners.suspendedResume", { account }),
    };
  return {
    badge: t("ghRunners.appRefused"),
    title: t("ghRunners.refusedTitle"),
    why: `${t(`ghRunners.refusedWhy_${block}`, { account })} ${t("ghRunners.refusedKept")}`,
    resume: t(`ghRunners.refusedResume_${block}`, { account }),
  };
}

/** How long a stop waits for the running job, in the words of the slider (minutes). */
export function waitText(t: TFunction, lng: string, sec: number): string {
  return sec % 60 ? formatDuration(sec * 1000, lng) : `${numberFormat(lng).format(sec / 60)} ${t("ui.units.minutes")}`;
}

/** The message for a failed operation: the runner's own 409 codes first, then the shared ones. */
export function opErrorMessage(t: TFunction, e: unknown): string {
  if (isApiError(e)) {
    switch (e.code) {
      case "operation_in_progress":
      case "invalid_state":
      case "node_offline":
      case "node_unavailable":
      case "repo_unavailable":
      case "installation_suspended":
      case "installation_ip_allow_list":
      case "installation_permission_missing":
      case "installation_forbidden":
      case "public_repository":
      case "public_repository_dind":
      case "workloads_unsupported":
      case "step_up_unavailable":
        return t(`ghRunners.err_${e.code}`);
    }
  }
  return errorMessage(t, e);
}
