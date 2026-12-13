import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import type { Alert } from "../../api/types";
import { agentLabel } from "../../ui/labels";
import { windowLabel } from "../runners/usage";

/** Human description of an alert, from its kind and the fields its monitor recorded. */
export function useAlertText() {
  const { t, i18n } = useTranslation();
  return alertText(t, i18n.language);
}

/** The same for code that loads this module on demand (the Overview, KIN-273). */
export function alertText(t: TFunction, lng: string) {
  return (a: Alert) => {
    // KIN-179: runners and tasks by name (the list names them); an id the server could not name stays as it is.
    const name = (id: string) => a.names?.[id] || id;
    const machine = a.details.machineId;
    const subject =
      a.kind === "storage_level" && machine && a.details.role ? `${name(machine)}/${a.details.role}` : name(a.subject);
    switch (a.kind) {
      case "runner_unreachable":
        return t("alerts.kind_runner_unreachable", { subject });
      case "storage_level":
        return t("alerts.kind_storage_level", { subject, usedPercent: a.details.usedPercent ?? "?" });
      case "egress_check_failed":
        return t("alerts.kind_egress_check_failed", { subject, code: codeLabel(t, "network.r_", a.details.code) });
      case "ci_failed":
        return t("alerts.kind_ci_failed", { subject, conclusion: codeLabel(t, "alerts.conclusion_", a.details.conclusion) });
      case "integration_circuit_open":
        return t("alerts.kind_integration_circuit_open", { subject });
      case "task_blocked":
        return t("alerts.kind_task_blocked", { subject, reason: lowerFirst(codeLabel(t, "tasks.block_", a.details.reason)) });
      case "runner_output_full":
        return t("alerts.kind_runner_output_full");
      case "cli_held":
        return t("alerts.kind_cli_held", {
          agent: a.details.agent ? agentLabel(t, a.details.agent) : "?",
          runnerId: a.details.runnerId ? name(a.details.runnerId) : "?",
          cause: t(`agents.cause_${a.details.cause ?? "rate_limit"}`, {
            defaultValue: a.details.cause ?? "?",
          }),
        });
      case "youtrack_write_failed":
        return t("alerts.kind_youtrack_write_failed", { subject, code: codeLabel(t, "tasks.publicationError_", a.details.code) });
      case "cli_usage_limit_hit":
      case "cli_usage_high":
        return t(`alerts.kind_${a.kind}`, {
          cli: a.details.cli ? agentLabel(t, a.details.cli) : "?",
          runnerId: a.details.runnerId ? name(a.details.runnerId) : "?",
          window: a.details.window ? windowLabel(t, a.details.window) : "?",
          usedPercent: a.details.usedPercent ?? "?",
          resetsAt: a.details.resetsAt ? new Date(a.details.resetsAt).toLocaleString(lng) : "?",
        });
      case "owner_recovered":
        return t("alerts.kind_owner_recovered", { subject });
      case "ghrunner_suspended":
        return t("alerts.kind_ghrunner_suspended", { subject, reason: a.details.reason ?? "?" });
      case "ghrunner_problem":
        return t("alerts.kind_ghrunner_problem", {
          subject,
          reason: a.details.reason ? t(`ghRunners.reason_${a.details.reason}`, { defaultValue: a.details.reason }) : "?",
        });
      case "runner_terminal_opened":
        return t("alerts.kind_runner_terminal_opened", { subject, login: a.details.login ?? "?" });
      case "passkey_clone_suspected":
        return t("alerts.kind_passkey_clone_suspected", { subject, name: a.details.name ?? "?" });
      case "artifact_telegram_failed":
        return t("alerts.kind_artifact_telegram_failed", { subject, files: a.details.files ?? "?" });
      default:
        return t("alerts.kind_other", { kind: a.kind, subject });
    }
  };
}

/**
 * KIN-186: a code the server recorded (a block reason, a CI conclusion, an egress or YouTrack error) as its label; one
 * without a label reads as words ("project not found"), never as a raw code.
 */
export function codeLabel(t: TFunction, prefix: string, code: string | undefined): string {
  if (!code) return "?";
  const words = code.replaceAll("_", " ");
  // A server code is data: only a plain identifier may name a key (no "." or ":" reaching i18next's separators).
  if (!/^[a-z0-9_]+$/i.test(code)) return words;
  return t(`${prefix}${code}` as "alerts.title", { defaultValue: words });
}
const lowerFirst = (s: string) => s.charAt(0).toLocaleLowerCase() + s.slice(1);
