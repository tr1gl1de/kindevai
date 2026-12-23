import type { TFunction } from "i18next";
import type { Blocker, BlockerWho, CardBlocker } from "../../api/types";

/** Who acts, as a short sentence part: "The Owner", "The AI agent", a teammate's login. */
export function whoIs(t: TFunction, who: BlockerWho): string {
  if (who.kind === "user") return who.label || t("blockers.who_user");
  return t(`blockers.whoIs_${who.kind}`, { key: who.id ?? "" });
}

/** A card names the blocking card by its key; the blockers' own list describes it. */
type Holding = Pick<CardBlocker | Blocker, "kind" | "who" | "blockedBy">;

/**
 * What holds a board card (KIN-247) and the blocker that leads it: with several, the one a person has to settle goes
 * before one that ends by itself; blocked-by links are named together. No lead when nothing holds it.
 */
export function whatHolds(t: TFunction, blockers: readonly Holding[] | undefined, note?: string): { lead?: Holding; same: Holding[]; what: string } {
  const lead = blockers?.find((b) => b.who.kind !== "system") ?? blockers?.[0];
  if (!lead) return { same: [], what: "" };
  const same = blockers!.filter((b) => b.kind === lead.kind);
  const keys = same.flatMap((b) => (typeof b.blockedBy === "object" ? b.blockedBy.key : b.blockedBy) ?? []);
  const what =
    lead.kind === "dependency" && keys.length > 0 ? t("board.blockedBy", { keys: keys.join(", ") })
    : lead.kind === "manual" && note ? t("board.blockedNote", { note })
    : t(`blockers.kind_${lead.kind}`);
  return { lead, same, what };
}

/** What holds the card and who unblocks it, in full, in one line; "" when nothing holds it. */
export function cardBlockerLine(t: TFunction, blockers: CardBlocker[] | undefined, note?: string): string {
  const { lead, same, what } = whatHolds(t, blockers, note);
  if (!lead || lead.who.kind === "system") return what;
  return t("blockers.cardLine", { what, who: [...new Set(same.map((b) => whoIs(t, b.who)))].join(", ") });
}

/**
 * Who a board card waits for, in a few words (KIN-586); the full rule is on the card's page. `you` is the server's
 * own word (the blocker's actionable), never guessed from the role.
 */
export function waitsFor(t: TFunction, who: BlockerWho, you: boolean): string {
  if (you) return t("blockers.waits_you");
  if (who.kind === "user") return who.label ? t("blockers.waits_user", { name: who.label }) : t("blockers.waits_person");
  if (who.kind === "owner" || who.kind === "role" || who.kind === "task_worker") return t(`blockers.waits_${who.kind}`);
  return t("blockers.waits_person"); // a note on a card of the agent's or of nobody
}
