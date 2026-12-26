// KIN-677: in the one chat of a task everybody else is "Someone" and every agent "Agent": who and when is still said again
// when another one speaks, or about something else.
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { DiscussionMessage, TaskChatMessage } from "../../api/types";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { renderWithI18n } from "../../test/render";
import { MessageList } from "../../ui/MessageList";
import type { FeedLine } from "./feed";
import { lineMessage, type LineContext } from "./lines";

const createdAt = "2026-12-17T09:00:00Z";
const line = (id: string, l: Partial<FeedLine>) => ({ key: id, ms: 0, ...l }) as FeedLine;
const asks = (id: string, author: string) => line(id, { kind: "question", m: { id, role: "user", author, text: id, createdAt } as TaskChatMessage });
const answers = (id: string) => line(id, { kind: "answer", m: { id, role: "assistant", author: "chat", agent: "claude", text: id, createdAt } as TaskChatMessage });
const plans = (id: string) => line(id, { kind: "plan", m: { id, role: "assistant", author: "planner/claude", agent: "claude", planRevision: 2, status: "ANSWERED", text: id, createdAt, updatedAt: createdAt } as DiscussionMessage });

async function heads(...lines: FeedLine[]) {
  const i18n = await createI18n({ lng: "en" });
  await loadFullCatalogue(i18n);
  const c = { t: i18n.t, taskId: "t1", userId: "u1", revision: 2, onEdit: () => undefined, onRetry: () => undefined } as unknown as LineContext;
  await renderWithI18n(<MessageList label="Chat" messages={lines.map((l) => lineMessage(l, c)!)} />);
  return screen.getAllByRole("article").map((a) => a.querySelector(".message-meta")?.textContent ?? "");
}

describe("turns in the task's chat (KIN-677)", () => {
  it("does not join two colleagues", async () => {
    expect((await heads(asks("a", "u7"), asks("b", "u8"), asks("c", "u8"))).map(Boolean)).toEqual([true, true, false]);
  });

  it("does not give an answer the subject of the planner's message above it", async () => {
    const [plan, answer] = await heads(plans("a"), answers("b"));
    expect(plan).toMatch(/version 2|plan 2/i);
    expect(answer).toMatch(/^Agent · [^·]+$/);
  });
});
