import type { TFunction } from "i18next";
import type { AuditActor } from "../../api/types";
import { en } from "../../i18n/locales/en";

/** Key of a kind under audit.kinds: "<namespace>.<action>" becomes "<namespace>_<action>". */
export function kindKey(kind: string): string {
  return kind.replace(".", "_");
}

/** Whether a kind has a translated name; the RU locale has the same keys (its type is Messages). */
export function isKnownKind(kind: string): kind is `${string}.${string}` {
  return Object.hasOwn(en.audit.kinds, kindKey(kind));
}

/** Translated name of a kind; a kind without a label yet (added by a later task) shows its identifier. */
export function kindLabel(t: TFunction, kind: string): string {
  if (!isKnownKind(kind)) return kind;
  return t(`audit.kinds.${kindKey(kind)}` as "audit.kinds.user_created");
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

/** Reason codes the audit log translates (KIN-204): a merge gate's reasonCode, an enrollment refusal, a terminal's end. */
const REASONS = new Set([
  "integrate_dev_not_approved", "head_not_published", "no_ci",
  "used", "expired", "revoked", "key_enrolled",
  "closed", "idle_timeout", "max_duration", "killed", "link_lost", "failed", "shutdown", "overflow", "client_gone",
  "exited", "disabled", "refused", "busy",
]);

/**
 * The reason of an event in the reader's language: its reasonCode, or a reason that is itself a code; anything else
 * is the server's text as it is (the fallback).
 */
export function reasonLabel(t: TFunction, details: Record<string, string>): string | undefined {
  const code = details.reasonCode && REASONS.has(details.reasonCode) ? details.reasonCode
    : details.reason && REASONS.has(details.reason) ? details.reason : undefined;
  if (code) return t(`audit.reason_${code}` as "audit.reason_used", { base: details.base ?? "dev" });
  return details.reason;
}
