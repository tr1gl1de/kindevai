// KIN-579: the right panel of a task switches between the project's chat and the talk about the task, for those who
// manage the project. jsdom has no layout: scroll positions are set and read by hand.
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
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
const taskField = async () => within(await panel()).findByRole("textbox", { name: "Message about the task" }, { timeout: 15_000 });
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
    expect(group).not.toHaveAccessibleDescription(); // "This task" says it
    expect(await taskField()).toBeVisible();
    expect(reads).toEqual([]); // the project's chat is not read before it is asked for
    await user.click(await side("Project"));
    expect(await projectField()).toBeVisible();
    expect(group).toHaveAccessibleDescription("Project chat of “Web”");
    expect(within(right).queryByRole("textbox", { name: "Message about the task" })).toBeNull(); // hidden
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

  it.each([[20, 680], [0, 900]])("a reader %i px from the end finds the list at %i after switching away and back (KIN-633)", async (px, at) => {
    serve();
    const user = userEvent.setup();
    await renderApp("/tasks/t1");
    await user.click(await side("Project"));
    await projectField();
    const place = (await within(await panel()).findByRole("log", { name: "Messages of the project chat" })).parentElement!.closest(".wb-side")!;
    let content = 1000;
    Object.defineProperty(place, "scrollHeight", { get: () => content, configurable: true });
    Object.defineProperty(place, "clientHeight", { value: 300, configurable: true });
    place.scrollTop = 700 - px;
    fireEvent.scroll(place);
    await user.click(await side("This task"));
    place.scrollTop = 0;
    content = 900; // jsdom cuts nothing: the end is the whole height
    await user.click(await side("Project"));
    expect(place.scrollTop).toBe(at);
  });

  it("is not there for others, and the project's chat is not asked for", async () => {
    const reads = serve("member");
    await renderApp("/tasks/t1");
    expect(await taskField()).toBeVisible();
    await waitFor(() => expect(within(screen.getByRole("navigation", { name: "Open tasks" })).getByText("Add login")).toBeInTheDocument());
    const right = await panel();
    expect(within(right).queryByRole("radio")).toBeNull();
    expect(within(right).getByRole("heading", { level: 2, name: "Task chat" })).toBeInTheDocument();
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
    await screen.findByRole("heading", { level: 1, name: "Add login" }, { timeout: 15_000 }); // the page has settled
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

  it("the page speaks for the agent's questions, whichever chat is shown", async () => {
    serve();
    server.use(http.get("/api/tasks/t1/decisions", () => apiError(500, "internal")));
    await renderApp("/tasks/t1");
    await taskField();
    await within(screen.getByRole("main")).findByText("Could not load the agent’s questions.", undefined, { timeout: 15_000 });
    expect(within(await panel()).queryByText("Could not load the agent’s questions.")).toBeNull();
  });
});

describe("review of KIN-579", () => {
  let restore = () => {};
  beforeEach(() => {
    restore = stubViewport(1440);
  });
  afterEach(() => {
    vi.useRealTimers();
    restore();
    localStorage.clear();
  });

  /** A third task, of another project, whose answer is held until `release` is called. */
  function serveSecondProject() {
    serve();
    const posted: string[] = [];
    let release = () => {};
    const gate = new Promise<void>((done) => (release = done));
    server.use(
      http.get("/api/projects", () => json([project("p1", "Web", "owner"), project("p2", "Shop", "owner")])),
      http.get("/api/projects/p2", () => json(project("p2", "Shop", "owner"))),
      http.get("/api/projects/p2/orchestrator/messages", () => json({ messages: [], nextBefore: 0 })),
      http.get("/api/tasks/t3", async () => {
        await gate;
        return json(detail("t3", "Fix cart", "p2"));
      }),
      http.get("/api/tasks/t3/notes", () => json({ canWrite: true, maxMessageChars: 1000, notes: [] })),
      http.post("/api/projects/:id/orchestrator/messages", ({ params }) => {
        posted.push(String(params.id));
        return json({ id: "m9", role: "user", text: "x", createdAt: "2026-12-15T10:00:00Z" }, 201);
      }),
    );
    localStorage.setItem(`kindevai.workbench.rightTalk.${owner.id}`, '"project"');
    localStorage.setItem(`kindevai.workbench.tabs.${owner.id}`, JSON.stringify([{ id: "t1", title: "Add login" }, { id: "t3", title: "Fix cart" }]));
    return { posted, release: () => release() };
  }

  const tab = (name: string) => within(screen.getByRole("navigation", { name: "Open tasks" })).getByRole("link", { name });
  const heading = (name: string) => screen.findByRole("heading", { level: 1, name }, { timeout: 15_000 });

  it("sends nothing while the next task's project is unknown, and keeps each project's draft with it", async () => {
    const { posted, release } = serveSecondProject();
    const user = userEvent.setup();
    await renderApp("/tasks/t1");
    const field = await projectField();
    await user.type(field, "For the web shop");
    fireEvent.click(tab("Fix cart"));
    fireEvent.keyDown(field, { key: "Enter" }); // a key that still reaches the field
    expect(field).not.toBeVisible();
    expect(posted).toEqual([]);
    release();
    await heading("Fix cart");
    const other = await projectField();
    expect(other).toHaveValue("");
    expect(within(await panel()).getByRole("group", { name: "Who you are talking with" })).toHaveAccessibleDescription(/“Shop”/);
    await user.click(tab("Add login"));
    await heading("Add login");
    await waitFor(async () => expect(await projectField()).toHaveValue("For the web shop"));
    expect(posted).toEqual([]);
  });

  it("shows the right chat at once when the next task's project is known from a list", async () => {
    const { posted } = serveSecondProject();
    const { client } = await renderApp("/tasks/t1");
    await projectField();
    client.setQueryData(["tasks", "list", "", ""], { tasks: [detail("t3", "Fix cart", "p2").task] });
    fireEvent.click(tab("Fix cart"));
    const right = await panel();
    await waitFor(() => expect(within(right).getByRole("group", { name: "Who you are talking with" })).toHaveAccessibleDescription(/“Shop”/));
    expect(await projectField()).toBeVisible();
    expect(posted).toEqual([]);
  });

  // The focus is not the chat's to keep: every page change puts it on the new page's heading (ui/feedback PageHeading).
  it("keeps the chat and the words, never hidden, for a task of the same project that is in a list", async () => {
    serve();
    let release = () => {};
    const gate = new Promise<void>((done) => (release = done));
    server.use(http.get("/api/tasks/t2", async () => {
      await gate;
      return json(detail("t2", "Export CSV"));
    }));
    localStorage.setItem(`kindevai.workbench.rightTalk.${owner.id}`, '"project"');
    localStorage.setItem(`kindevai.workbench.tabs.${owner.id}`, JSON.stringify([{ id: "t2", title: "Export CSV" }]));
    const user = userEvent.setup();
    const { client } = await renderApp("/tasks/t1");
    const field = await projectField();
    await user.type(field, "Half");
    client.setQueryData(["tasks", "list", "", ""], { tasks: [detail("t2", "Export CSV").task] });
    fireEvent.click(tab("Export CSV"));
    expect(await projectField()).toBe(field);
    expect(field).toBeVisible();
    release();
    await heading("Export CSV");
    expect(await projectField()).toBe(field);
    expect(field).toBeVisible();
    expect(field).toHaveValue("Half");
  });

  it("keeps a scroll place with its task: another task starts at the top", async () => {
    serve();
    localStorage.setItem(`kindevai.workbench.tabs.${owner.id}`, JSON.stringify([{ id: "t1", title: "Add login" }, { id: "t2", title: "Export CSV" }]));
    const user = userEvent.setup();
    await renderApp("/tasks/t1");
    await side("This task");
    const place = (await taskField()).closest(".wb-side")!;
    Object.defineProperty(place, "scrollHeight", { value: 1000, configurable: true });
    Object.defineProperty(place, "clientHeight", { value: 300, configurable: true });
    place.scrollTop = 120;
    fireEvent.scroll(place);
    await user.click(tab("Export CSV"));
    await heading("Export CSV");
    expect(place.scrollTop).toBe(0);
    await user.click(tab("Add login"));
    await heading("Add login");
    expect(place.scrollTop).toBe(120);
  });

  const running = (): TaskDetail => ({
    ...detail("t1", "Add login"),
    execution: { id: "e1", planRevision: 1, planHash: "h", state: "RUNNING", createdAt: "2026-12-15T10:00:00Z", finishedAt: null,
      agentTime: { ms: 0, status: "running" }, summary: "", steps: [{
        id: "s1", key: "api", title: "API", repository: "acme/api", dependsOn: [], state: "RUNNING", fence: 2, agentTime: { ms: 0, status: "running" }, report: "",
        attempts: [{ number: 1, runnerId: "r1", fence: 2, state: "RUNNING", startedAt: "2026-12-15T10:00:00Z", finishedAt: null,
          agent: "claude", workStartedAt: null, workEndedAt: null, workStatus: "running", workMs: 0, role: "implementer" }],
      }] },
  }) as TaskDetail;

  /** Counts the reads of each conversation of a working task; `toolsAfter` of the project's run is kept too. */
  function serveLive() {
    serve();
    const reads = { messages: 0, live: 0, actions: 0, thinking: 0, tools: 0, notes: 0, cursors: [] as string[] };
    server.use(
      http.get("/api/tasks/t1", () => json(running())),
      http.get("/api/tasks/t1/notes", () => (reads.notes++, json({ canWrite: true, maxMessageChars: 1000, notes: [] }))),
      http.get("/api/tasks/t1/discussion", () => json({ messages: [], canWrite: false, inFlight: false, used: 0, hasSession: false,
        limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 } })),
      http.get("/api/tasks/t1/steps/s1/attempts/2/thinking", () => (reads.thinking++, json({ state: "waiting", active: true }))),
      http.get("/api/tasks/t1/steps/s1/attempts/2/tools", () => (reads.tools++, json({ calls: [] }))),
      http.get("/api/projects/p1/orchestrator/messages", () => (reads.messages++,
        json({ messages: [{ id: "m1", role: "user", text: "Go.", authorId: owner.id, createdAt: new Date().toISOString() }], nextBefore: 0 }))),
      http.get("/api/projects/p1/orchestrator/actions", () => (reads.actions++, json({ actions: [], nextBefore: 0 }))),
      http.get("/api/projects/p1/orchestrator/live", ({ request }) => {
        reads.live++;
        reads.cursors.push(new URL(request.url).searchParams.get("toolsAfter")!);
        return json({ runId: "run1", state: "running", running: true, toolsNext: 7, tools: { calls: [] } });
      }),
    );
    return reads;
  }

  const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

  it("reads nothing live of the hidden conversation, and reads it at once when shown, from where it was", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const reads = serveLive();
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    await renderApp("/tasks/t1");
    await taskField();
    await waitFor(() => expect([reads.thinking > 0, reads.tools > 0, reads.notes > 0]).toEqual([true, true, true]));
    expect([reads.messages, reads.live, reads.actions]).toEqual([0, 0, 0]);

    await user.click(await side("Project"));
    await projectField();
    await waitFor(() => expect(reads.live).toBeGreaterThan(0));
    await pass(100); // what was on its way has arrived
    const task = () => [reads.thinking, reads.tools, reads.notes];
    const before = task();
    await pass(60_000);
    expect(task()).toEqual(before);

    const projectReads = () => [reads.messages, reads.live, reads.actions];
    await user.click(await side("This task"));
    await waitFor(() => expect(task().every((n, i) => n > before[i]!)).toBe(true), { timeout: 500 });
    await pass(100);
    const hidden = projectReads();
    await pass(60_000);
    expect(projectReads()).toEqual(hidden);

    const cursors = reads.cursors.length;
    await user.click(await side("Project"));
    await waitFor(() => expect(projectReads().every((n, i) => n > hidden[i]!)).toBe(true), { timeout: 500 });
    expect(reads.cursors.slice(cursors)[0]).toBe("7"); // on from the cursor
  });
});
