import type { TFunction } from "i18next";
import { describe, expect, it } from "vitest";
import type { CardBlocker } from "../../api/types";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { cardBlockerLine } from "./who";

const tFor = async (lng: "en" | "ru") => {
  const i = await createI18n({ lng });
  await loadFullCatalogue(i);
  return i.t as TFunction;
};
const since = "2026-12-12T09:00:00Z";
const busy: CardBlocker = { kind: "runners_at_limit", since, who: { kind: "system" }, action: "wait" };
const plan: CardBlocker = { kind: "approval_plan", since, who: { kind: "owner" }, action: "approve_plan" };
const link = (blockedBy: string, login: string): CardBlocker =>
  ({ kind: "dependency", since, who: { kind: "user", id: login, label: login }, action: "finish_issue", blockedBy });

describe("a board card's blocker line", () => {
  it("says what holds the card and who unblocks it, people before waits that end by themselves", async () => {
    const en = await tFor("en");
    expect(cardBlockerLine(en, [busy, plan])).toBe("The plan waits for approval · Who acts: The Owner");
    expect(cardBlockerLine(en, [busy])).toBe("All suitable runners are busy");
    expect(cardBlockerLine(en, [link("PAY-9", "anna.k"), link("PAY-8", "ivan.p"), link("PAY-7", "ivan.p")]))
      .toBe("Blocked by PAY-9, PAY-8, PAY-7 · Who acts: anna.k, ivan.p");
    expect(cardBlockerLine(en, [{ ...plan, kind: "manual", action: "unblock_issue", who: { kind: "user", label: "ivan.p" } }], "The merchant ID"))
      .toBe("Blocked: The merchant ID · Who acts: ivan.p");
    expect(cardBlockerLine(en, undefined)).toBe("");
    expect(cardBlockerLine(await tFor("ru"), [plan])).toBe("План ждёт согласования · Кто действует: Владелец");
  });
});
