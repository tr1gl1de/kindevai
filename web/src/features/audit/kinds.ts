import type { TFunction } from "i18next";
import type { AuditActor } from "../../api/types";

/** Key of a kind under audit.kinds: "<namespace>.<action>" becomes "<namespace>_<action>". */
export function kindKey(kind: string): string {
  return kind.replace(".", "_");
}

/**
 * Translated name of a kind; a kind without a label yet (added by a later task) shows its identifier. Asks the loaded
 * catalogue through t: importing locales/en here put the whole English catalogue into the page's chunk (KIN-268).
 */
export function kindLabel(t: TFunction, kind: string): string {
  return t(`audit.kinds.${kindKey(kind)}` as "audit.kinds.user_created", { defaultValue: kind });
}

/** Names of the objects a page of events refers to, keyed "<type>:<id>" (KIN-204). */
export type AuditNames = Record<string, string>;

/** Who acted, as the audit views name them; a runner by its current name when known (KIN-204). */
export function actorLabel(t: TFunction, actor: AuditActor, names: AuditNames = {}): string {
  switch (actor.type) {
    case "system":
      // A failed sign-in has no authenticated actor.
      return actor.id === "anonymous" ? t("audit.actor_anonymous") : t("audit.actor_system");
    case "runner":
      return t("audit.actor_runner", { label: names[`runner:${actor.id}`] || actor.label || actor.id });
    default:
      return actor.label || actor.id;
  }
}

/** Reason codes of a merge gate's explicit reasonCode detail (workflow app, KIN-204). */
const REASON_CODES = new Set(["integrate_dev_not_approved", "head_not_published", "no_ci", "autonomy_paused",
  "status_not_green", "others_not_ready", "has_ci", "required_missing", "branch_behind", "draft", "not_ready", "still_checking",
  "merged_on_github"]);

/** Kinds whose bare reason is itself a code, with the codes they emit; other kinds keep their reason text. */
const KIND_REASONS: Record<string, Set<string>> = {
  "runner.enroll_rejected": new Set(["used", "expired", "revoked", "key_enrolled"]),
  "runner.terminal_closed": new Set(["closed", "idle_timeout", "max_duration", "killed", "link_lost", "failed", "shutdown",
    "overflow", "client_gone", "exited", "disabled", "refused", "busy"]),
};

/**
 * The reason of an event in the reader's language (KIN-204): its reasonCode, or a reason the event's kind is known to
 * write as a code (an enrollment refusal, a terminal's end); anything else is the server's text as it is (the fallback).
 */
export function reasonLabel(t: TFunction, kind: string, details: Record<string, string>): string | undefined {
  const { reasonCode, reason } = details;
  if (reasonCode && REASON_CODES.has(reasonCode)) {
    return t(`audit.reason_${reasonCode}` as "audit.reason_no_ci", { base: details.base ?? "dev" });
  }
  if (reason && KIND_REASONS[kind]?.has(reason)) {
    const ns = kind === "runner.terminal_closed" ? "terminal" : "enroll";
    return t(`audit.reason_${ns}_${reason}` as "audit.reason_enroll_used");
  }
  return reason;
}
