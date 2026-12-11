import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { GHRunner, GHRunnerActual, ResourcePolicy } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { errorMessage } from "../../ui/errors";
import { formatBytes, formatDuration } from "../../ui/format";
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

/** What the Control Plane wants of the runner: the Owner's stop wins over the desired state. */
export function desiredLabel(t: TFunction, r: GHRunner): string {
  if (r.desired === "removed") return t("ghRunners.desired_removed");
  if (r.manualOff) return t("ghRunners.desired_manualOff");
  return t(`ghRunners.desired_${r.desired}`);
}

/** Limits and live usage as two distinct lines: the cap of the container, then what it uses now. */
export function ResourcesCell({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const limit = r.resources.memoryBytes;
  const pct = r.usage && limit > 0 ? (r.usage.memoryBytes / limit) * 100 : null;
  return (
    <div className="gh-resources">
      <span>{t("ghRunners.limitsLine", { cpu: cores(r.resources.cpuMillis, lng), memory: formatBytes(limit, lng) })}</span>
      {r.usage ? (
        <>
          <Meter
            size="mini"
            label={t("ghRunners.usageMemoryLabel", { name: r.name })}
            value={pct}
            valueText={t("ghRunners.usageMemory", { used: formatBytes(r.usage.memoryBytes, lng), limit: formatBytes(limit, lng) })}
            tone={meterTone(pct)}
          />
          <span className="muted">
            {t("ghRunners.usageCpu", { percent: Math.round(r.usage.cpuPercent * 10) / 10 })} ·{" "}
            {t("ghRunners.usageMemory", { used: formatBytes(r.usage.memoryBytes, lng), limit: formatBytes(limit, lng) })}
          </span>
        </>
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
        disk: formatBytes(policy.disk.minFreeBytes, lng),
      }
    : { cpu: "—", memory: "—", sustained: "—", disk: "—" };
  const why = t(`ghRunners.why_${code}`, vars);
  let resume: string;
  if (isPressure(code)) {
    resume = !policy
      ? t("ghRunners.resume_pressure_short")
      : policy.autoResume
        ? t("ghRunners.resume_pressure_auto", {
            cpu: policy.recovery.cpuBelowPercent,
            memory: policy.recovery.memoryAvailableAbovePercent,
            sustained: sec(policy.recovery.sustainedSec),
            interval: sec(policy.recovery.startupIntervalSec),
          })
        : t("ghRunners.resume_pressure_manual");
  } else {
    resume = t(`ghRunners.resume_${code}`);
  }
  // Without the policy (the list, or its read failed) a "why" with thresholds would read "above —%": only the
  // label and the resume line are shown.
  const needsPolicy = isPressure(code) || code === "disk_pressure";
  return { why: policy || !needsPolicy ? why : "", resume };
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
      case "public_repository":
      case "public_repository_dind":
      case "workloads_unsupported":
      case "step_up_unavailable":
        return t(`ghRunners.err_${e.code}`);
    }
  }
  return errorMessage(t, e);
}
