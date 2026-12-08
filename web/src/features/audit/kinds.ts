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

/** Who acted, as the audit views name them. */
export function actorLabel(t: TFunction, actor: AuditActor): string {
  switch (actor.type) {
    case "system":
      // A failed sign-in has no authenticated actor.
      return actor.id === "anonymous" ? t("audit.actor_anonymous") : t("audit.actor_system");
    case "runner":
      return t("audit.actor_runner", { label: actor.label || actor.id });
    default:
      return actor.label || actor.id;
  }
}
