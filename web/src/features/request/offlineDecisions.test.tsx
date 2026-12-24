// KIN-581: what decides something is never kept for later: pressed without a network it says so, and the person repeats it.
import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactElement } from "react";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import { checkConnection } from "../../api/connection";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { json, owner, server } from "../../test/msw";
import { fill } from "../../test/render";
import { ProjectChat } from "../projectChat/ProjectChat";
import { feedTask } from "../../test/taskFeed";
import { MergeReview } from "../taskChat/MergeReview";
import { useTaskChat } from "../taskChat/api";
import { TaskFeed } from "../taskFeed/TaskFeed";
import { InterruptDialog } from "../tasks/InterruptDialog";

const at = "2026-12-22T10:00:00Z";
const review = {
  approvalId: "ap1", fingerprint: "fp1", planRevision: 1, planHash: "h".repeat(64), risk: "L2", canDecide: true, ci: "passed",
  pulls: [{ repository: "acme/api", branch: "feature/x", base: "dev", number: 7, url: "https://github.com/acme/api/pull/7", files: ["a.go"], filesTotal: 1, ci: "passed", merged: false }],
  reviewer: { verdict: "approve", summary: "Fine.", findings: 0 }, reworkRound: 0, reworkLimit: 3,
};
const action = { id: "a1", messageId: "m1", type: "create_task", status: "pending_confirmation", payload: "{}", payloadHash: "h", tasks: [], proposal: { title: "Fix login" }, createdAt: at };

/** The merge's card as the task's page draws it. */
function Merge() {
  const card = useTaskChat("t1").data?.review;
  return card ? <MergeReview taskId="t1" card={card} level={2} /> : null;
}

const decisions: { name: string; ui: () => ReactElement; press: (user: ReturnType<typeof userEvent.setup>) => Promise<void> }[] = [
  { name: "Merge", ui: () => <Merge />, press: async (u) => u.click(await screen.findByRole("button", { name: "Merge into dev" })) },
  { name: "Confirm of an orchestrator's action", ui: () => <ProjectChat projectId="p1" userId="u1" />, press: async (u) => u.click(await screen.findByRole("button", { name: "Create the task" })) },
  { name: "Stop of an answer", ui: () => <TaskFeed taskId="t2" userId="u1" as="screen" />, press: async (u) => u.click(await screen.findByRole("button", { name: "Stop" })) },
  { name: "Interrupt", ui: () => <InterruptDialog taskId="t1" onClose={() => {}} />, press: async (u) => {
    await fill(u, await screen.findByRole("textbox"), "stop here");
    await u.click(screen.getAllByRole("button").at(-1)!);
  } },
];

describe.each(decisions)("$name without a network", ({ ui, press }) => {
  it("says that it needs one and does nothing later", async () => {
    let up = true;
    const posts: string[] = [];
    const chat = { messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 };
    const turn = { id: "r1", number: 1, state: "QUEUED" };
    server.use(
      http.all("*", ({ request }) => {
        if (!up) return HttpResponse.error();
        if (request.method === "POST") posts.push(request.url);
        return undefined;
      }),
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/tasks/t2", () => json(feedTask({ canManage: true, task: { id: "t2" } }))),
      http.get("/api/tasks/t1/chat", () => json({ ...chat, review })),
      http.get("/api/tasks/t2/chat", () => json({ ...chat, active: turn, messages: [{ id: "m1", role: "user", author: "u1", text: "why", createdAt: at, turn }] })),
      http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: true, maxMessageChars: 4000 })),
      http.get("/api/projects/p1/orchestrator/messages", () => json({ messages: [{ id: "m1", role: "assistant", text: "Merge?", createdAt: at, cursor: 1 }], nextBefore: 0 })),
      http.get("/api/projects/p1/orchestrator/actions", () => json({ actions: [action], nextBefore: 0 })),
      http.get("/api/projects/p1/orchestrator/live", () => json({ running: false })),
    );
    const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    render(
      <QueryClientProvider client={client}>
        <I18nextProvider i18n={i18n}>
          <MemoryRouter>{ui()}</MemoryRouter>
        </I18nextProvider>
      </QueryClientProvider>,
    );
    const user = userEvent.setup();
    await screen.findAllByRole("button");
    if (ui().type === Merge || ui().type === TaskFeed) await screen.findByRole("button", { name: /Merge into dev|Stop/ });
    if (ui().type === ProjectChat) await screen.findByRole("button", { name: "Create the task" });
    up = false;
    await act(async () => void (await checkConnection()));
    await press(user);
    expect(await screen.findByText(/This needs the network/)).toBeInTheDocument();
    up = true;
    await act(async () => void (await checkConnection()));
    await new Promise((r) => setTimeout(r, 100));
    expect(posts).toEqual([]);
  });
});
