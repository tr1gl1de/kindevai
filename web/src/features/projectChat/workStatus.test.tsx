// KIN-658: what runs and what waits for the person stands above the chat without a question; the ways between the three
// levels of chat; one calm state without a machine.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import type { Blocker, QueueItem } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

const old = "2026-12-16T10:00:00Z";
const message = { id: "m2", cursor: 2, role: "assistant", text: "Here.", createdAt: old };
const projects = [
  { id: "p1", name: "Shop", myRole: "owner", state: "active" },
  { id: "p2", name: "Blog", myRole: "project_admin", state: "active" },
];
const item = (taskId: string, over: Partial<QueueItem> = {}): QueueItem => ({
  id: `i-${taskId}`, kind: "step", taskId, taskTitle: `Task ${taskId}`, projectId: "p1", canStop: true, canWork: true, status: "running",
  position: 0, eligibleRunners: [], since: old, elapsedMs: 0, eta: null, ...over,
});
const blocker = (taskId: string, over: Partial<Blocker> = {}): Blocker => ({
  id: `b-${taskId}`, kind: "approval_plan", projectId: "p1", projectName: "Shop", title: `Task ${taskId}`, taskId, since: old,
  who: { kind: "you" }, action: "approve_plan", where: { href: `/approvals/a-${taskId}` }, impact: 0, actionable: true, ...over,
}) as Blocker;

function serve({ running = [] as QueueItem[], queue = [] as QueueItem[], blockers = [] as Blocker[], live = {} as object, messages = [message] as unknown[] } = {}) {
  const chat = () => json({ nextBefore: 0, messages });
  const actions = () => json({ nextBefore: 0, actions: [] });
  const run = () => json({ running: false, toolsNext: 0, ...live });
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json(projects)),
    http.get("/api/projects/p1", () => json(projects[0])),
    http.get("/api/orchestrator/messages", chat),
    http.get("/api/orchestrator/actions", actions),
    http.get("/api/orchestrator/live", run),
    http.get("/api/projects/p1/orchestrator/messages", chat),
    http.get("/api/projects/p1/orchestrator/actions", actions),
    http.get("/api/projects/p1/orchestrator/live", run),
    http.get("/api/agent-queues", () => json({ generatedAt: old, paused: false, runners: [], agents: [], running, queue, truncated: false })),
    http.get("/api/blockers", () => json({ generatedAt: old, blockers, summary: { total: blockers.length, mine: 0, byKind: {}, byWho: {} }, truncated: false })),
  );
}

let restore = () => {};
afterEach(() => {
  restore();
  localStorage.clear();
  sessionStorage.clear();
});
const phone = () => {
  restore = stubViewport(390);
};
const region = (name = "Main chat") => screen.findByRole("region", { name }, { timeout: 15_000 });
const toggle = (chat: HTMLElement) => within(chat).findByRole("button", { name: /Running|Waiting for you|Queued/ });

describe("the status line over a chat", () => {
  it("counts what runs, waits for the person and is queued, over all their projects, without a message", async () => {
    phone();
    serve({
      running: [item("1", { phase: "implement", stepTitle: "Add the endpoint" }), item("2", { projectId: "p2" }), item("9", { projectId: "elsewhere" })],
      queue: [item("3", { status: "next", position: 1 }), item("4", { status: "waiting", position: 0 })],
      blockers: [blocker("4"), blocker("5", { projectId: "p2" }), blocker("8", { projectId: "elsewhere" })],
    });
    const { container } = await renderApp("/");
    const chat = await region();
    const bar = await toggle(chat);
    expect(bar).toHaveTextContent("Running 2Waiting for you 2Queued 1");
    expect(bar).toHaveAttribute("aria-expanded", "false");
    expect(within(chat).getByText("Running: 2, waiting for you: 2, queued: 1")).toHaveProperty("tagName", "OUTPUT");
    const user = userEvent.setup();
    bar.focus();
    await user.keyboard("{Enter}");
    expect(bar).toHaveAttribute("aria-expanded", "true");
    expect(within(chat).getByText(/Add the endpoint/)).toBeInTheDocument();
    expect(within(chat).getByRole("link", { name: "Task 4" })).toHaveAttribute("href", "/approvals/a-4");
    expect(within(chat).getByRole("link", { name: "Task 1" })).toHaveAttribute("href", "/tasks/1");
    expect(within(chat).queryByRole("link", { name: "Task 9" })).toBeNull();
    await expectAccessible(container);
    await user.tab();
    await user.keyboard("{Escape}");
    expect(bar).toHaveAttribute("aria-expanded", "false");
    expect(bar).toHaveFocus();
  });

  it("counts work that waits for CI, a limit or a retry, and says what it waits for", async () => {
    phone();
    serve({ queue: [item("1", { status: "waiting", position: 0, waitReason: "ci" })] });
    await renderApp("/");
    const chat = await region();
    const bar = await toggle(chat);
    expect(bar).toHaveTextContent(/^Queued 1$/);
    await userEvent.setup().click(bar);
    expect(within(chat).getByText("Waits for CI or the merge")).toBeInTheDocument();
    expect(within(chat).queryByText("Nothing is running or waiting for you")).toBeNull();
  });

  it("shows nothing when nothing runs or waits, and still says so to a screen reader", async () => {
    phone();
    serve();
    await renderApp("/");
    const chat = await region();
    expect(await within(chat).findByText("Nothing is running or waiting for you")).toHaveProperty("tagName", "OUTPUT");
    expect(within(chat).queryByRole("button", { name: /Running/ })).toBeNull();
  });

  it("covers only its project in a project's chat, which names its level", async () => {
    phone();
    serve({ running: [item("1"), item("2", { projectId: "p2" })] });
    await renderApp("/projects/p1/chat");
    const chat = await region("Project chat");
    expect(await toggle(chat)).toHaveTextContent(/^Running 1$/);
    expect(within(chat).getByText("Project: Shop")).toBeInTheDocument();
    expect(within(chat).getByRole("link", { name: "All projects" })).toBeInTheDocument();
  });
});

describe("the ways between the chats", () => {
  it("names the phone's first tab Chat and leads it to the chat from the Overview too", async () => {
    phone();
    serve();
    await renderApp("/");
    await region();
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "Overview" }));
    const tabs = screen.getByRole("navigation", { name: "Main" });
    expect(within(tabs).queryByRole("link", { name: "Overview" })).toBeNull();
    await user.click(within(tabs).getByRole("link", { name: "Chat" }));
    await region();
    expect(screen.getByRole("radio", { name: "Chat" })).toBeChecked();
  });

  it("keeps the draft when one leaves the main chat and comes back", async () => {
    phone();
    serve();
    await renderApp("/");
    const user = userEvent.setup();
    await user.type(within(await region()).getByRole("textbox"), "half a thought");
    const tabs = screen.getByRole("navigation", { name: "Main" });
    await user.click(within(tabs).getByRole("link", { name: "Tasks" }));
    await user.click(within(tabs).getByRole("link", { name: "Chat" }));
    expect(within(await region()).getByRole("textbox")).toHaveValue("half a thought");
  });
});

describe("no machine", () => {
  it.each([
    ["/", "Main chat", "no_runner", /Start a machine or give it access/],
    ["/projects/p1/chat", "Project chat", "no_agent", /Sign in to the AI program/],
  ])("%s says the message is saved, what to do and where", async (path, name, wait, todo) => {
    phone();
    serve({ live: { runId: "r1", state: "waiting", wait }, messages: [{ id: "m1", cursor: 1, role: "user", authorId: "u1", text: "hi", createdAt: old }] });
    await renderApp(path);
    const chat = await region(name);
    expect(await within(chat).findByText(todo)).toHaveTextContent("Your message is saved.");
    await waitFor(() => expect(within(chat).getByRole("link", { name: "Machines" })).toHaveAttribute("href", "/machines"));
  });
});
