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

/** `mine`: the blockers the server says the caller may lift (GET /api/blockers?mine=1). */
async function renderCards(issues: IssueCard[], mine: { key: string; kind: CardBlocker["kind"] }[] = []) {
  const board: Board = boardFixture({ issues });
  const client = createQueryClient();
  client.setQueryData(["blockers", "?mine=1"], {
    blockers: mine.map((m) => ({ id: m.key, kind: m.kind, projectId: "p1", issue: { provider: "local", key: m.key }, actionable: true })),
  });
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
    expect(waits).toHaveTextContent("Waiting for the Owner · The plan waits for approval");
    expect(runs).not.toHaveAttribute("data-waits");
    expect(held).not.toHaveAttribute("data-waits");
    expect(held).toHaveTextContent("The AI program cannot run: usage limit or sign-in");
  });

  it("says what a person must settle before a card it waits for", async () => {
    const [c] = await renderCards([
      full("c1", { blockers: [{ ...hold("dependency", "user"), blockedBy: "DEMO-4" }, hold("decision", "task_worker")] }),
    ]);
    expect(c).toHaveTextContent("The agent asked a question");
  });

  it("says a fact once: the line of the task's own blocker stands for the state badge", async () => {
    const [c, running] = await renderCards([
      full("c1", {}),
      full("c2", { task: { id: "t2", state: "RUNNING" }, blockers: [hold("decision", "task_worker")] }),
    ]);
    expect(c!.querySelector(".badge")).toBeNull();
    expect(c).not.toHaveTextContent("Waiting for approval");
    // The server still says RUNNING; what the person has to do is said once (KIN-590).
    expect(running!.querySelector(".badge")).toBeNull();
    expect(running).toHaveTextContent("Waiting for an admin or the author · The agent asked a question");
  });

  it("says who it waits for in short words: you when the server says so, else the role", async () => {
    const worker = (id: string) => full(id, { task: { id, state: "BLOCKED", blockReason: "decision" }, blockers: [hold("decision", "task_worker")] });
    const [mine, theirs, user] = await renderCards(
      [worker("c1"), worker("c2"), full("c3", { blockers: [{ ...hold("manual", "user"), who: { kind: "user", label: "anna.k" } }] })],
      [{ key: "DEMO-1", kind: "decision" }],
    );
    expect(mine).toHaveTextContent("Waiting for you · The agent asked a question");
    expect(theirs).toHaveTextContent("Waiting for an admin or the author · The agent asked a question");
    expect(user).toHaveTextContent("Waiting for anna.k");
    expect(theirs).not.toHaveTextContent("allowed to start agents");
  });

  it.each([
    ["another card", { ...hold("dependency", "user"), blockedBy: "DEMO-4" }],
    ["a note", hold("manual", "user")],
  ])("keeps the task's block reason beside a line about %s", async (_, lead) => {
    const [c] = await renderCards([full("c1", { task: { id: "t1", state: "BLOCKED", blockReason: "cli_limit" }, blockers: [lead, hold("cli_limit", "system")] })]);
    expect(c).toHaveTextContent("Waiting for an AI program's limit to reset");
    expect(c).toHaveTextContent("In progress"); // it ends by itself
  });

  it("has no more elements than it had before KIN-586, the stage track aside", async () => {
    const [c] = await renderCards([full("c1", {})]);
    expect(elements(c!) - elements(c!.querySelector(".stage-short")!) - 1).toBeLessThanOrEqual(58);
  });
});

describe("the links and the stage of a board card (KIN-691)", () => {
  const facts = (c: HTMLElement) => [...c.querySelector(".board-card-meta")!.children].map((e) => e.className);

  it("counts its links in words instead of naming the cards it blocks", async () => {
    const [c] = await renderCards([full("c1", { priority: "normal", assignee: undefined, blockers: undefined, task: undefined, blocks: ["DEMO-9"], relations: { blocks: 1, parent: true, subtasks: { done: 1, total: 3 } } })]);
    expect(c).toHaveTextContent("Links: has a parent, blocks 1, subtasks done 1 of 3");
    expect(c).not.toHaveTextContent("DEMO-9");
  });

  it("keeps the restricted mark, then the links, priority and assignee, two facts in all", async () => {
    const [plain, restricted, none] = await renderCards([
      full("c1", { blocks: undefined, relations: { blocks: 2 } }),
      full("c2", { labelIds: [" restricted"], relations: { blocks: 2 } }),
      full("c3", { priority: "normal", assignee: undefined }),
    ]);
    expect(facts(plain!)).toEqual(["board-card-key", "relation-count", "board-priority"]);
    expect(facts(restricted!)).toEqual(["board-card-key", "board-card-fact", "relation-count"]);
    expect(facts(none!)).toEqual(["board-card-key"]);
  });

  it("does not count the blockers that the card's own line already names", async () => {
    const [named, both, other] = await renderCards([
      full("c1", { blockers: undefined, task: undefined, blockedBy: ["DEMO-4"], relations: { blockedBy: 1 } }),
      full("c2", { blockers: [{ ...hold("dependency", "user"), blockedBy: "DEMO-4" }], task: undefined, blockedBy: ["DEMO-4"], relations: { blockedBy: 1, blocks: 1 } }),
      full("c3", { blockedBy: ["DEMO-4"], relations: { blockedBy: 1 } }),
    ]);
    expect(named!.querySelector(".relation-count")).toBeNull();
    expect(both).toHaveTextContent("Links: blocks 1");
    expect(both).not.toHaveTextContent("Links: blocked by");
    expect(other).toHaveTextContent("Links: blocked by 1"); // the line is about the plan, not the link
  });

  it("shows the stage of a card with an agent's task, without saying its state twice", async () => {
    const [approval, running, done, unknown, none] = await renderCards([
      full("c1", {}),
      full("c2", { task: { id: "t2", state: "RUNNING" }, blockers: undefined }),
      full("c3", { task: { id: "t3", state: "COMPLETED" }, blockers: undefined }),
      full("c4", { task: { id: "t4", state: "FAILED" }, blockers: undefined }),
      full("c5", { task: undefined, blockers: undefined }),
    ]);
    expect(approval!.querySelector(".board-card-task")).toHaveTextContent("Stage 2 of 5: Approval");
    expect(running!.querySelector(".board-card-task")).toHaveTextContent("Stage 3 of 5: Work");
    expect(running!.querySelector(".stage-sign")).toBeNull();
    expect(approval!.querySelector(".stage-sign")).toBeNull();
    for (const c of [done, unknown, none]) expect(c!.querySelector(".stage-short")).toBeNull();
  });
});
