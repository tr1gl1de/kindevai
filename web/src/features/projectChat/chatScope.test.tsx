// KIN-656: one chat component for a project and for all the person's projects; the agents' questions and the merge that
// waits are answered from it.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { AgentDecision, Blocker } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { OrchestratorChat } from "./OrchestratorChat";

const old = "2026-12-16T10:00:00Z";
const message = { id: "m2", cursor: 2, role: "assistant", text: "Here.", createdAt: old };

async function show(projectId: string | null) {
  const i18n = await createI18n({ lng: "en" });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={createQueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter><OrchestratorChat projectId={projectId} userId="u1" /></MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

const blocker = (over: Partial<Blocker>): Blocker => ({
  id: "b1", kind: "decision", projectId: "p1", projectName: "Shop", title: "Fix <login>", taskId: "t1", taskState: "BLOCKED", since: old,
  who: {} as Blocker["who"], action: {} as Blocker["action"], where: { href: "/tasks/t1" }, impact: 1, actionable: true, mine: true, ...over,
});
const decision: AgentDecision = {
  id: "d1", stepId: "s1", stepKey: "api", fence: 1, kind: "choice", question: "Which table?", state: "open",
  options: [{ id: "a", label: "New table" }, { id: "b", label: "Alter" }], createdAt: old, expiresAt: "2027-01-01T00:00:00Z",
};
const blockers = (list: Blocker[]) =>
  http.get("/api/blockers", () => json({ generatedAt: old, blockers: list, summary: { total: list.length, mine: 0, byKind: {}, byWho: {} }, truncated: false }));

describe("the chat over all projects", () => {
  it("reads and writes its own conversation, and names the project of an action", async () => {
    let posted: unknown;
    server.use(
      http.get("/api/orchestrator/messages", () => json({ nextBefore: 0, messages: [message] })),
      http.get("/api/orchestrator/actions", () => json({ nextBefore: 0, actions: [{ id: "a1", cursor: 1, type: "pause_task", status: "applied", payloadHash: "h",
        payload: "{}", messageId: "m2", createdAt: old, projectId: "p1", tasks: [{ id: "t1", title: "Login", state: "PAUSED" }] }] })),
      http.get("/api/orchestrator/live", () => json({ running: false, toolsNext: 0 })),
      http.post("/api/orchestrator/messages", async ({ request }) => {
        posted = await request.json();
        return json({ id: "m3", cursor: 3, role: "user", authorId: "u1", text: "what now", createdAt: old });
      }),
      http.get("/api/projects", () => json([{ id: "p1", name: "Shop", myRole: "owner" }])),
    );
    await show(null);
    const chat = screen.getByRole("region", { name: "Main chat" });
    const list = await within(chat).findByRole("list", { name: "Actions of the orchestrator" });
    expect(await within(list).findByRole("link", { name: "Shop" })).toHaveAttribute("href", "/projects/p1/chat");
    const user = userEvent.setup();
    await user.type(within(chat).getByRole("textbox"), "what now{Enter}");
    await waitFor(() => expect(posted).toMatchObject({ text: "what now" }));
  });
});

describe("what waits for the person", () => {
  const stored = [
    http.get("/api/projects/p1/orchestrator/messages", () => json({ nextBefore: 0, messages: [message] })),
    http.get("/api/projects/p1/orchestrator/actions", () => json({ nextBefore: 0, actions: [] })),
    http.get("/api/auth/me", () => json({ id: "u1", login: "owner", role: "owner", mustChangePassword: false })),
  ];

  it("answers an agent's question from the chat, by an option or by leaving it to the agent", async () => {
    const answers: unknown[] = [];
    let state: AgentDecision = decision;
    server.use(
      ...stored,
      blockers([blocker({}), blocker({ id: "b2", taskId: "t9", projectId: "p2", title: "Elsewhere" })]),
      http.get("/api/tasks/t1/decisions", () => json({ canAnswer: true, decisions: [state] })),
      http.post("/api/tasks/t1/decisions/d1/answer", async ({ request }) => {
        answers.push(await request.json());
        state = { ...decision, state: "answered", answerText: "Decide yourself: take what you think is best and go on.", answeredBy: "u1" };
        return json(state);
      }),
    );
    const { container } = await show("p1");
    const log = await screen.findByRole("log", { name: "Messages of the project chat" });
    expect(await within(log).findByText("Which table?")).toBeInTheDocument();
    expect(within(log).getByRole("link", { name: "Fix <login>" })).toHaveAttribute("href", "/tasks/t1");
    expect(within(log).queryByText("Elsewhere")).toBeNull();
    await expectAccessible(container);
    await userEvent.setup().click(within(log).getByRole("button", { name: "Decide yourself" }));
    await waitFor(() => expect(answers).toEqual([{ text: "Decide yourself: take what you think is best and go on." }]));
    expect(await within(log).findByText("You answered")).toBeInTheDocument();
  });

  it("leads to the existing review for a merge that waits", async () => {
    server.use(...stored, blockers([blocker({ kind: "approval_merge", where: { href: "/approvals/ap1" } })]));
    await show("p1");
    expect(await screen.findByRole("link", { name: "Review the merge" })).toHaveAttribute("href", "/approvals/ap1");
  });

  it("never links off the panel, and says when it cannot read what waits", async () => {
    server.use(...stored, blockers([blocker({ kind: "approval_merge", where: { href: "//evil.example/x" } })]));
    const first = await show("p1");
    expect(await screen.findByText("Merge into dev waits for you")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Review the merge" })).toBeNull();
    first.unmount();
    server.use(http.get("/api/blockers", () => json({ error: "boom", message: "boom" }, 500)));
    await show("p1");
    expect(await screen.findByText("Could not check what waits for you.")).toBeInTheDocument();
  });
});
