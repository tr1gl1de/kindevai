// KIN-579: the right panel of a task switches between the project's chat and the talk about the task, for those who
// manage the project. jsdom has no layout: scroll positions are set and read by hand.
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TaskDetail } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const detail = (id: string, title: string, projectId = "p1"): TaskDetail => ({
  task: { id, projectId, title, state: "RUNNING", planRevision: 1, createdAt: "2026-12-15T10:00:00Z", updatedAt: "2026-12-15T10:00:00Z" },
  revision: null, planning: null, execution: null, canManage: true, canMergeWithoutCI: false, pullRequests: [],
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
}) as TaskDetail;

const project = (id: string, name: string, myRole: string) => ({ id, slug: id, name, myRole, createdAt: "2026-12-15T10:00:00Z" });

/** Signed in with two tasks of one project; returns how often the project's chat was read. */
function serve(myRole = "owner") {
  sessionStorage.setItem("kindevai.shell", "ide");
  const reads: string[] = [];
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(detail("t1", "Add login"))),
    http.get("/api/tasks/t2", () => json(detail("t2", "Export CSV"))),
    http.get("/api/tasks/t1/notes", () => json({ canWrite: true, maxMessageChars: 1000, notes: [] })),
    http.get("/api/tasks/t2/notes", () => json({ canWrite: true, maxMessageChars: 1000, notes: [] })),
    http.get("/api/approvals", () => json([])),
    http.get("/api/projects", () => json([project("p1", "Web", myRole)])),
    http.get("/api/projects/p1", () => json(project("p1", "Web", myRole))),
    http.get("/api/projects/p1/orchestrator/messages", ({ request }) => {
      reads.push(request.url);
      return json({ messages: [{ id: "m1", role: "assistant", text: "Ready.", createdAt: "2026-12-15T10:00:00Z" }], nextBefore: 0 });
    }),
  );
  return reads;
}

const panel = () => screen.findByRole("complementary", { name: "Task panel" }, { timeout: 15_000 });
const side = async (name: RegExp | string) => within(await panel()).findByRole("radio", { name }, { timeout: 15_000 });
const taskField = async () => within(await panel()).findByRole("textbox", { name: "Message to the agent" }, { timeout: 15_000 });
const projectField = async () => within(await panel()).findByRole("textbox", { name: "Message to the orchestrator" }, { timeout: 15_000 });

describe("project chat beside a task (KIN-579)", () => {
  let restore = () => {};
  beforeEach(() => {
    restore = stubViewport(1440);
  });
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  it("a manager chooses between the project and this task, the task first, and reads whom they write to", async () => {
    const reads = serve();
    const user = userEvent.setup();
    const { container } = await renderApp("/tasks/t1");
    expect(await side("This task")).toBeChecked();
    const right = await panel();
    const group = within(right).getByRole("group", { name: "Who you are talking with" });
    expect(group).toHaveAccessibleDescription("Talking with the agent of this task");
    expect(await taskField()).toBeVisible();
    expect(reads).toEqual([]); // the project's chat is not read before it is asked for
    await user.click(await side("Project"));
    expect(await projectField()).toBeVisible();
    expect(group).toHaveAccessibleDescription("Talking with the orchestrator of the project “Web”");
    expect(within(right).queryByRole("textbox", { name: "Message to the agent" })).toBeNull(); // hidden
    await expectAccessible(container);
  });

  it("remembers the choice for the person", async () => {
    serve();
    const user = userEvent.setup();
    const first = await renderApp("/tasks/t1");
    await user.click(await side("Project"));
    expect(localStorage.getItem(`kindevai.workbench.rightTalk.${owner.id}`)).toBe('"project"');
    first.unmount();
    await renderApp("/tasks/t2");
    expect(await side("Project")).toBeChecked();
    expect(await projectField()).toBeVisible();
  });

  it("keeps the project's chat and its typed words from one task to the next", async () => {
    serve();
    localStorage.setItem(`kindevai.workbench.tabs.${owner.id}`, JSON.stringify([{ id: "t2", title: "Export CSV" }]));
    const user = userEvent.setup();
    await renderApp("/tasks/t1");
    await user.click(await side("Project"));
    const field = await projectField();
    await user.type(field, "Half a sentence");
    await user.click(within(screen.getByRole("navigation", { name: "Open tasks" })).getByRole("link", { name: "Export CSV" }));
    await screen.findByRole("heading", { level: 1, name: "Export CSV" }, { timeout: 15_000 });
    expect(await projectField()).toBe(field); // the same element: never taken down
    expect(field).toHaveValue("Half a sentence");
  });

  it("keeps both drafts and both scroll places across switching", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/tasks/t1");
    await user.type(await taskField(), "to the agent");
    await user.click(await side("Project"));
    await user.type(await projectField(), "to the orchestrator");
    const log = within(await panel()).getByRole("log", { name: "Messages of the project chat" });
    const place = log.parentElement!.closest(".wb-side")!;
    Object.defineProperty(place, "scrollHeight", { value: 1000, configurable: true });
    Object.defineProperty(place, "clientHeight", { value: 300, configurable: true });
    // A browser may drop the place of what is hidden.
    place.scrollTop = 120;
    fireEvent.scroll(place);
    await user.click(await side("This task"));
    expect(await taskField()).toHaveValue("to the agent");
    place.scrollTop = 0;
    await user.click(await side("Project"));
    expect(await projectField()).toHaveValue("to the orchestrator");
    expect(place.scrollTop).toBe(120);
    expect(within(await panel()).getByRole("log", { name: "Messages of the project chat" })).toBe(log);
  });

  it("is not there for others, and the project's chat is not asked for", async () => {
    const reads = serve("member");
    await renderApp("/tasks/t1");
    expect(await taskField()).toBeVisible();
    await waitFor(() => expect(within(screen.getByRole("navigation", { name: "Open tasks" })).getByText("Add login")).toBeInTheDocument());
    const right = await panel();
    expect(within(right).queryByRole("radio")).toBeNull();
    expect(within(right).getByRole("heading", { level: 2, name: "Talk with the agent" })).toBeInTheDocument();
    expect(reads).toEqual([]);
  });

  it("is not there for others even when this browser remembers the project", async () => {
    localStorage.setItem(`kindevai.workbench.rightTalk.${owner.id}`, '"project"');
    const reads = serve("member");
    await renderApp("/tasks/t1");
    expect(await taskField()).toBeVisible();
    expect(reads).toEqual([]);
  });

  it("works by the keyboard: arrows change the choice and the focus stays on the switch", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: "Add login" }, { timeout: 15_000 }); // the page has settled
    const task = await side("This task");
    await taskField();
    task.focus();
    await user.keyboard("{ArrowLeft}");
    const proj = await side("Project");
    expect(proj).toBeChecked();
    expect(proj).toHaveFocus();
    await projectField();
    expect(proj).toHaveFocus();
    await user.keyboard("{ArrowRight}");
    expect(task).toBeChecked();
    expect(task).toHaveFocus();
  });

  it("changes nothing on a phone", async () => {
    restore();
    restore = stubViewport(390);
    localStorage.setItem(`kindevai.workbench.rightTalk.${owner.id}`, '"project"');
    const reads = serve();
    await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: "Add login" }, { timeout: 15_000 });
    expect(screen.queryByRole("radio", { name: "Project" })).toBeNull();
    expect(reads).toEqual([]);
  });

  it.each(["/tasks/t1#chat", "/tasks/t1/talk"])("a link to the task's talk (%s) shows this task, and keeps the person's choice", async (path) => {
    localStorage.setItem(`kindevai.workbench.rightTalk.${owner.id}`, '"project"');
    serve();
    const user = userEvent.setup();
    await renderApp(path);
    expect(await side("This task")).toBeChecked();
    expect(await taskField()).toBeVisible();
    expect(localStorage.getItem(`kindevai.workbench.rightTalk.${owner.id}`)).toBe('"project"');
    await user.click(await side("Project"));
    expect(await side("Project")).toBeChecked();
  });

  it("an open decision stays in view while the project chat is shown: counted on the switch", async () => {
    localStorage.setItem(`kindevai.workbench.rightTalk.${owner.id}`, '"project"');
    serve();
    server.use(http.get("/api/tasks/t1/decisions", () => json({ canAnswer: true, decisions: [
      { id: "d1", stepId: "s1", stepKey: "api", kind: "choice", question: "Which store?", options: [{ id: "a", label: "SQLite" }],
        state: "open", createdAt: "2026-12-15T10:00:00Z", expiresAt: "2026-12-16T10:00:00Z" },
    ] })));
    const { container } = await renderApp("/tasks/t1");
    expect(await side("This task, 1 decision waits")).not.toBeChecked();
    // And the card itself is at the top of the task's page.
    expect(await within(screen.getByRole("main")).findByText("Which store?")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("while the task's talk is hidden the page speaks for its decisions, not the hidden panel", async () => {
    serve();
    server.use(http.get("/api/tasks/t1/decisions", () => apiError(500, "internal")));
    const user = userEvent.setup();
    await renderApp("/tasks/t1");
    await taskField();
    await within(await panel()).findByText("Could not load the agent’s questions.", undefined, { timeout: 15_000 });
    const main = screen.getByRole("main");
    expect(within(main).queryByText("Could not load the agent’s questions.")).toBeNull();
    await user.click(await side("Project"));
    expect(await within(main).findByText("Could not load the agent’s questions.")).toBeInTheDocument();
  });
});
