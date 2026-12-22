// KIN-586: a calm card — only what waits for a person stands out, and it carries no more elements than it did.
import { QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { Board, CardBlocker, IssueCard } from "../../../api/types";
import { createQueryClient } from "../../../app/queryClient";
import { createI18n, loadFullCatalogue } from "../../../i18n";
import { BoardView } from "./BoardView";
import { boardFixture, card } from "./fixtures";
import { NO_FILTERS } from "./model";

const noWork = new Map();
const at = "2026-12-01T09:00:00Z";
const hold = (kind: CardBlocker["kind"], who: CardBlocker["who"]["kind"]): CardBlocker => ({ kind, since: at, who: { kind: who }, action: "wait" });

/** A card with everything a card can show. */
const full = (id: string, over: Partial<IssueCard>) =>
  card({
    id, columnId: "todo", priority: "high", labelIds: ["l-ui"], estimateMinutes: 90, blocks: ["DEMO-9"], assignee: "user:u2", assigneeName: "anna.k",
    task: { id: `t-${id}`, state: "BLOCKED", blockReason: "approval" }, blockers: [hold("approval_plan", "owner")], ...over,
  });

async function renderCards(issues: IssueCard[]) {
  const board: Board = boardFixture({ issues });
  const client = createQueryClient();
  const i18n = await createI18n({ lng: "en" });
  await loadFullCatalogue(i18n);
  const r = render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <BoardView projectId="p1" board={board} filters={NO_FILTERS} editable filtered={false} settled work={noWork} onHold={() => {}} />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  return [...r.container.querySelectorAll<HTMLElement>("li.board-card")];
}

const elements = (el: Element) => el.querySelectorAll("*").length;

describe("a board card", () => {
  it("is marked only when it waits for a person, in words as well", async () => {
    const [waits, runs, held] = await renderCards([
      full("c1", {}),
      full("c2", { task: { id: "t2", state: "RUNNING" }, blockers: undefined }),
      full("c3", { task: { id: "t3", state: "BLOCKED", blockReason: "cli_limit" }, blockers: [hold("cli_limit", "system")] }),
    ]);
    expect(waits).toHaveAttribute("data-waits", "true");
    expect(waits).toHaveTextContent("The plan waits for approval · Who acts: The Owner");
    expect(runs).not.toHaveAttribute("data-waits");
    expect(held).not.toHaveAttribute("data-waits");
    expect(held).toHaveTextContent("The AI CLI cannot run: usage limit or sign-in");
  });

  it("says what a person must settle before a card it waits for", async () => {
    const [c] = await renderCards([
      full("c1", { blockers: [{ ...hold("dependency", "user"), blockedBy: "DEMO-4" }, hold("decision", "task_worker")] }),
    ]);
    expect(c).toHaveTextContent("The agent asked a question");
  });

  it("has no more elements than it had before KIN-586", async () => {
    const [c] = await renderCards([full("c1", {})]);
    expect(elements(c!)).toBeLessThanOrEqual(58);
  });
});
