import type { TFunction } from "i18next";
import type { BlockerWho, CardBlocker } from "../../api/types";

/** Who acts, as a short sentence part: "The Owner", "The AI agent", a teammate's login. */
export function whoIs(t: TFunction, who: BlockerWho): string {
  if (who.kind === "user") return who.label || t("blockers.who_user");
  return t(`blockers.whoIs_${who.kind}`, { key: who.id ?? "" });
}

/**
 * A board card's blockers in one line (KIN-247): what holds it and who unblocks it. With several, the one a person
 * has to settle goes before one that ends by itself; blocked-by links are named together. "" when nothing holds it.
 */
export function cardBlockerLine(t: TFunction, blockers: CardBlocker[] | undefined, note?: string): string {
  const lead = blockers?.find((b) => b.who.kind !== "system") ?? blockers?.[0];
  if (!lead) return "";
  const same = blockers!.filter((b) => b.kind === lead.kind);
  const keys = same.flatMap((b) => b.blockedBy ?? []);
  const what =
    lead.kind === "dependency" && keys.length > 0 ? t("board.blockedBy", { keys: keys.join(", ") })
    : lead.kind === "manual" && note ? t("board.blockedNote", { note })
    : t(`blockers.kind_${lead.kind}`);
  if (lead.who.kind === "system") return what;
  return t("blockers.cardLine", { what, who: [...new Set(same.map((b) => whoIs(t, b.who)))].join(", ") });
}
