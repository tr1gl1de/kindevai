// KIN-580: each chat keeps what was typed, for its person, place and kind, and lets it go only when it was sent.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import type { ReactElement } from "react";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { DiscussionThread, TaskDetail } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { apiError, json, owner, server } from "../../test/msw";
import { fill } from "../../test/render";
import { DiscussionPanel } from "../planDiscussion/DiscussionPanel";
import { ProjectChat } from "../projectChat/ProjectChat";
import { TaskFeed } from "../taskFeed/TaskFeed";

const at = "2026-12-16T10:00:00Z";
const thread: DiscussionThread = {
  messages: [], limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 },
  canWrite: true, inFlight: false, used: 0, hasSession: true,
};
const running = {
  task: { id: "t1", projectId: "p1", title: "Add billing", state: "RUNNING", planRevision: 1, createdAt: at, updatedAt: at },
  revision: null, planning: null, execution: null, canManage: true, pullRequests: [],
  time: { agentMs: 0, agentStatus: "running", calendarMs: 0, running: true, started: true },
} as unknown as TaskDetail;

async function mount(ui: ReactElement) {
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const i18n = await createI18n({ lng: "en" });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>{ui}</MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

/** A send that the test answers when it likes. */
function held() {
  const gate: { answer: (r: Response) => void; keys: string[] } = { answer: () => {}, keys: [] };
  const handler = async ({ request }: { request: Request }) => {
    gate.keys.push(((await request.json()) as { requestKey?: string }).requestKey ?? "");
    return new Promise<Response>((resolve) => (gate.answer = resolve));
  };
  return { gate, handler };
}

const made = (text: string) => ({ id: "m9", role: "user", author: "u1", text, createdAt: at, status: "PENDING", cursor: 9 });

const chats: { name: string; label: string; send?: string; post: string; ui: () => ReactElement; ok: object }[] = [
  { name: "plan chat", label: "Message to the agent", post: "/api/tasks/t1/discussion/messages", ui: () => <DiscussionPanel taskId="t1" currentRevision={1} />,
    ok: made("x") },
  { name: "project chat", label: "Message to the orchestrator", post: "/api/projects/p1/orchestrator/messages", ui: () => <ProjectChat projectId="p1" userId="u1" />,
    ok: made("x") },
  { name: "task's chat", label: "Message about the task", send: "Instruct", post: "/api/tasks/t1/talk/messages", ui: () => <TaskFeed taskId="t1" userId="u1" as="screen" />,
    ok: { kind: "note", note: made("x") } },
];

describe.each(chats)("the draft of the $name (KIN-580)", (c) => {
  const serve = () => {
    const { gate, handler } = held();
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/tasks/t1", () => json(running)),
      http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 })),
      http.get("/api/tasks/t1/discussion", () => json(thread)),
      http.get("/api/tasks/t1/talk", () => json({ kind: "note", maxMessageChars: 4000, hour: { used: 0, max: 30 } })),
      http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: true, maxMessageChars: 4000 })),
      http.get("/api/projects/p1/orchestrator/messages", () => json({ messages: [], nextBefore: 0 })),
      http.get("/api/projects/p1/orchestrator/actions", () => json({ actions: [], nextBefore: 0 })),
      http.get("/api/projects/p1/orchestrator/live", () => json({ running: false })),
      http.post(c.post, handler),
    );
    return gate;
  };
  const box = () => screen.findByRole("textbox", { name: c.label });
  const open = async () => {
    const view = await mount(c.ui());
    await box();
    return view;
  };

  it("is there when the chat is opened again", async () => {
    serve();
    const user = userEvent.setup();
    const first = await open();
    await fill(user, await box(), "not sent yet");
    first.unmount();
    await open();
    expect(await box()).toHaveValue("not sent yet");
    expect(screen.getByRole("button", { name: "Delete draft" })).toBeInTheDocument();
  });

  it("goes once sent, also when the chat was closed meanwhile", async () => {
    const gate = serve();
    const user = userEvent.setup();
    const first = await open();
    await fill(user, await box(), "send me");
    await user.click(screen.getByRole("button", { name: c.send ?? "Send" }));
    await waitFor(() => expect(gate.keys).toHaveLength(1));
    first.unmount();
    await act(async () => {
      gate.answer(json(c.ok, 201));
      await new Promise((r) => setTimeout(r, 50));
    });
    await open();
    expect(await box()).toHaveValue("");
  });

  it("stays when the send failed, and is sent again under the same key", async () => {
    const gate = serve();
    const user = userEvent.setup();
    const first = await open();
    await fill(user, await box(), "try me");
    await user.click(screen.getByRole("button", { name: c.send ?? "Send" }));
    await waitFor(() => expect(gate.keys).toHaveLength(1));
    await act(async () => gate.answer(apiError(500, "internal")));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    first.unmount();
    await open();
    expect(await box()).toHaveValue("try me");
    await user.click(screen.getByRole("button", { name: c.send ?? "Send" }));
    await waitFor(() => expect(gate.keys).toHaveLength(2));
    expect(gate.keys[1]).toBe(gate.keys[0]);
    expect(gate.keys[0]).not.toBe("");
  });

  it("keeps the words typed while the earlier ones were on their way", async () => {
    const gate = serve();
    const user = userEvent.setup();
    await open();
    await fill(user, await box(), "first");
    await user.click(screen.getByRole("button", { name: c.send ?? "Send" }));
    await waitFor(() => expect(gate.keys).toHaveLength(1));
    await fill(user, await box(), " and more");
    await act(async () => gate.answer(json(c.ok, 201)));
    await new Promise((r) => setTimeout(r, 50));
    expect(await box()).toHaveValue("first and more");
  });
});

describe("a key pasted on a line of its own into the plan chat (KIN-580)", () => {
  it("does not reach the device with what the request key was made for", async () => {
    const { gate, handler } = held();
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/tasks/t1", () => json(running)),
      http.get("/api/tasks/t1/discussion", () => json(thread)),
      http.post("/api/tasks/t1/discussion/messages", handler),
    );
    const user = userEvent.setup();
    await mount(<DiscussionPanel taskId="t1" currentRevision={1} />);
    const token = `ghp_${"a".repeat(36)}`;
    await fill(user, await screen.findByRole("textbox", { name: "Message to the agent" }), `look:\n${token}`);
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(gate.keys).toHaveLength(1));
    await act(async () => gate.answer(apiError(500, "internal")));
    // The key is taken out of the words; what the request key was made for still has it, and they are written again.
    fireEvent.change(screen.getByRole("textbox", { name: "Message to the agent" }), { target: { value: "look" } });
    expect(JSON.stringify(localStorage)).toContain("look");
    expect(JSON.stringify(localStorage)).not.toContain(token);
  });
});
