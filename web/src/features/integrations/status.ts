import type { ConnectionCheck, GitHubApp } from "../../api/types";
import type { Tone } from "../../ui/Badge";

// The state of an integration in one word (KIN-273, KIN-279): the Overview and the Integrations page say the same. Texts:
// overview.integration_*.

export const INTEGRATION_TONE = {
  connected: "success", configured: "neutral", pending: "info", unchecked: "neutral", incomplete: "warning", failed: "danger", missing: "warning", unused: "neutral",
  unknown: "warning",
} as const satisfies Record<string, Tone>;
export type IntegrationStatus = keyof typeof INTEGRATION_TONE;

/** What the last connection test said: saved settings alone are not a connection. */
export const CHECKED: Record<ConnectionCheck["status"], IntegrationStatus> = { ok: "connected", pending: "pending", none: "unchecked", failed: "failed" };

/** A GitHub App that nobody installed, that an account suspended or that lacks a permission cannot do its work. */
export const incomplete = (a: GitHubApp) => a.installations != null && (a.installations.length === 0 || a.installations.some((i) => i.suspended || i.missing.length > 0));

export const githubStatus = (a: GitHubApp | null | undefined): IntegrationStatus =>
  !a ? "missing" : a.check.status === "ok" && incomplete(a) ? "incomplete" : CHECKED[a.check.status];
