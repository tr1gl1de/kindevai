// KIN-394: the talk with the agent in the workbench's right panel: the plan chat, the agent's thinking, messages to it.
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { DiscussionThread, Step, TaskDetail } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import type { AgentNote, AgentNotes } from "./notesApi";
import { FIRST_READ_WAIT_MS } from "../../ui/useCappedWait";

vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const step: Step = {
  id: "s1", key: "api", title: "Billing API", repository: "acme/api", dependsOn: [], state: "RUNNING", fence: 2,
  agentTime: { ms: 0, status: "running" }, report: "",
  attempts: [{ number: 1, runnerId: "r1", fence: 2, state: "RUNNING", startedAt: "2026-12-15T10:00:00Z", finishedAt: null,
    agent: "claude", workStartedAt: null, workEndedAt: null, workStatus: "running", workMs: 0, role: "implementer" }],
};
const task = (state: TaskDetail["task"]["state"]): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add billing", state, planRevision: 1, createdAt: "2026-12-15T10:00:00Z", updatedAt: "2026-12-15T10:00:00Z" },
  revision: null, planning: null, canManage: true, canMergeWithoutCI: false, pullRequests: [],
  execution: state === "RUNNING" ? { id: "e1", planRevision: 1, planHash: "h", state: "RUNNING", createdAt: "2026-12-15T10:00:00Z",
    finishedAt: null, steps: [step], agentTime: { ms: 0, status: "running" }, summary: "" } : null,
  time: { agentMs: 0, agentStatus: "running", calendarMs: 0, running: true, started: true },
}) as TaskDetail;
const note = (over: Partial<AgentNote>): AgentNote => ({ id: "n1", author: owner.id, text: "Name it bills.", createdAt: "2026-12-15T10:01:00Z",
  read: null, ...over });

function serve(d: TaskDetail, notes: AgentNotes) {
  sessionStorage.setItem("kindevai.shell", "ide");
  const posted: string[] = [];
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/notes", () => json(notes)),
    http.post("/api/tasks/t1/notes", async ({ request }) => {
      const { text } = (await request.json()) as { text: string };
      if (text === "too many") {
        return HttpResponse.json({ error: "rate_limited", message: "x", code: "hourly_message_limit", limit: 30, retryAfterSec: 600 }, { status: 429 });
      }
      posted.push(text);
      notes.notes.push(note({ id: `n${notes.notes.length + 1}`, text }));
      return json(note({ text }), 201);
    }),
  );
  return posted;
}

const talk = async () => {
  await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
  return screen.findByRole("region", { name: "Talk with the agent" });
};

describe("talk with the agent (KIN-394)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  it("while the agent works: what it thinks now, the messages with when it reads them, and the field to write one", async () => {
    restore = stubViewport(1440);
    const posted = serve(task("RUNNING"), { canWrite: true, maxMessageChars: 1000, notes: [
      note({ id: "n1", text: "<b>Name it bills.</b>", read: { stepId: "s1", stepTitle: "Billing API", attempt: 1, at: "2026-12-15T10:02:00Z" } }),
      note({ id: "n2", author: "u9", text: "Keep the old column." }),
    ] });
    const { container } = await renderApp("/tasks/t1");
    const panel = await talk();
    expect(within(panel).getByText("The agent works on “Billing API”")).toBeInTheDocument();
    const list = await within(panel).findByRole("log", { name: "What was said" });
    expect(within(list).getByText("<b>Name it bills.</b>")).toBeInTheDocument(); // text, never markup
    // KIN-430: the shared chat — the person's words in a bubble, who wrote them named, the agent's turn with its thinking.
    expect(within(list).getByRole("article", { name: "A colleague" })).toHaveTextContent("Keep the old column.");
    expect(within(list).getAllByRole("article", { name: "You" })[0]).toHaveTextContent("Name it bills.");
    expect(within(list).getByRole("article", { name: "Agent" })).toHaveTextContent("The agent works on “Billing API”");
    expect(within(list).getByText("Read by the agent: Billing API, attempt 1.")).toBeInTheDocument();
    expect(within(list).getByText("The agent reads it at the start of its next attempt.")).toBeInTheDocument();
    await userEvent.type(within(panel).getByRole("textbox", { name: "Message to the agent" }), "Use cents.{Enter}");
    await waitFor(() => expect(posted).toEqual(["Use cents."]));
    expect(await within(panel).findByText("Use cents.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows what the agent runs now: the running attempt's tool calls under its turn (KIN-497)", async () => {
    restore = stubViewport(1440);
    serve(task("RUNNING"), { canWrite: true, maxMessageChars: 1000, notes: [] });
    server.use(http.get("/api/tasks/t1/steps/s1/attempts/2/tools", () => json({ calls: [
      { tool: "Bash", summary: "go test ./billing/...", status: "running", at: "2026-12-15T10:03:00Z" },
    ] })));
    const { container } = await renderApp("/tasks/t1");
    const panel = await talk();
    const turn = await within(panel).findByRole("article", { name: "Agent" });
    expect(await within(turn).findByRole("button", { name: /Bash.*In progress.*go test/ })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says what is wrong with a message, beside the field and from the server", async () => {
    restore = stubViewport(1440);
    serve(task("RUNNING"), { canWrite: true, maxMessageChars: 1000, notes: [] });
    await renderApp("/tasks/t1");
    const panel = await talk();
    const field = await within(panel).findByRole("textbox", { name: "Message to the agent" });
    await userEvent.click(within(panel).getByRole("button", { name: "Send" }));
    expect(within(panel).getByRole("alert")).toHaveTextContent("Write the message.");
    expect(field).toHaveFocus();
    await userEvent.type(field, "too many");
    await userEvent.click(within(panel).getByRole("button", { name: "Send" }));
    expect(await within(panel).findByRole("alert")).toHaveTextContent("hourly message limit (30)");
  });

  it("newer data about the task leaves the field its focus, its words and the error (KIN-595)", async () => {
    restore = stubViewport(1440);
    const notes: AgentNotes = { canWrite: true, maxMessageChars: 5, notes: [] };
    serve(task("RUNNING"), notes);
    const { client } = await renderApp("/tasks/t1");
    const panel = await talk();
    const field = await within(panel).findByRole("textbox", { name: "Message to the agent" });
    await userEvent.type(field, "too long{Enter}");
    server.use(http.get("/api/tasks/t1", () => json({ ...task("VERIFYING"), task: { ...task("VERIFYING").task, title: "Add invoices" } })));
    notes.notes.push(note({ text: "Keep the old column." }));
    await act(() => client.invalidateQueries());
    await screen.findByRole("heading", { level: 1, name: "Add invoices" });
    await within(panel).findByText("Keep the old column.");
    expect(within(panel).getByRole("textbox", { name: "Message to the agent" })).toBe(field); // not drawn anew
    expect(field).toHaveFocus();
    expect(field).toHaveValue("too long");
    expect(within(panel).getByRole("alert")).toHaveTextContent("5");
  });

  it("is one placeholder until what was said is read, then everything at once (KIN-604)", async () => {
    restore = stubViewport(1440);
    serve(task("RUNNING"), { canWrite: true, maxMessageChars: 1000, notes: [note({})] });
    let answer: () => void = () => {};
    const held = new Promise<void>((r) => (answer = r));
    server.use(http.get("/api/tasks/t1/notes", async () => {
      await held;
      return json({ canWrite: true, maxMessageChars: 1000, notes: [note({})] });
    }));
    await renderApp("/tasks/t1");
    const panel = await talk();
    // workbench.css hides what stands under the talk while this is its direct child.
    await waitFor(() => expect(panel.querySelector(":scope > .skeleton")).not.toBeNull());
    expect(within(panel).queryByRole("article")).toBeNull();
    answer();
    expect(await within(panel).findByText("Name it bills.")).toBeInTheDocument();
    expect(within(panel).getByText("The agent works on “Billing API”")).toBeInTheDocument();
    expect(panel.querySelector(":scope > .skeleton")).toBeNull();
  });

  describe("a history that is slow or fails at first (KIN-604)", () => {
    const revision = { number: 1, hash: "h", risk: "L1", summary: "Plan", maxParallel: 1, contracts: [], migrations: [], tests: [], docs: [],
      repositories: [], createdBy: "planner", createdAt: "2026-12-15T09:00:00Z", steps: [] };
    const working = () => ({ ...task("RUNNING"), revision }) as TaskDetail;
    const thread: DiscussionThread = { messages: [
      { id: "m1", role: "assistant", author: "planner/claude", planRevision: 1, text: "Use two columns.", status: "ANSWERED",
        createdAt: "2026-12-15T09:11:00Z", updatedAt: "2026-12-15T09:11:00Z" },
    ] as DiscussionThread["messages"], limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30,
      answerTimeoutSec: 600 }, canWrite: true, inFlight: false, used: 0, hasSession: false };
    const question = { canAnswer: true, decisions: [{ id: "d1", stepId: "s1", stepKey: "api", fence: 2, kind: "choice", state: "open",
      question: "Which store?", options: [{ id: "files", label: "Files" }, { id: "db", label: "Database" }],
      createdAt: "2026-12-15T10:05:00Z", expiresAt: "2026-12-18T10:05:00Z" }] };
    const never = () => new Promise<never>(() => {});
    const LATE = { timeout: FIRST_READ_WAIT_MS * 4 };

    it("a first read that fails is not an empty talk: the placeholder stands until the retry answers", async () => {
      restore = stubViewport(1440);
      serve(task("RUNNING"), { canWrite: true, maxMessageChars: 1000, notes: [] });
      let reads = 0;
      let answer: () => void = () => {};
      const held = new Promise<void>((r) => (answer = r));
      server.use(http.get("/api/tasks/t1/notes", async () => {
        if (++reads === 1) return HttpResponse.json({ error: "internal", message: "boom" }, { status: 500 });
        await held;
        return json({ canWrite: true, maxMessageChars: 1000, notes: [note({})] });
      }));
      await renderApp("/tasks/t1", "en", null, { retry: 1, retryDelay: 10 });
      const panel = await talk();
      await waitFor(() => expect(reads).toBe(2), LATE);
      expect(panel.querySelector(".skeleton")).not.toBeNull();
      expect(panel.querySelector(".chat-welcome")).toBeNull();
      answer();
      expect(await within(panel).findByRole("textbox", { name: "Message to the agent" })).toBeInTheDocument();
      expect(within(panel).getByText("Name it bills.")).toBeInTheDocument();
    });

    it("cards, the running turn and the field do not wait long for a history that hangs", async () => {
      restore = stubViewport(1440);
      serve(working(), { canWrite: true, maxMessageChars: 1000, notes: [] });
      server.use(http.get("/api/tasks/t1/discussion", never), http.get("/api/tasks/t1/decisions", () => json(question)));
      await renderApp("/tasks/t1");
      const panel = await talk();
      expect(await within(panel).findByRole("textbox", { name: "Message to the agent" }, LATE)).toBeInTheDocument();
      expect(within(panel).getByRole("region", { name: "The agent asks you to choose" })).toBeInTheDocument();
      expect(within(panel).getByText("The agent works on “Billing API”")).toBeInTheDocument();
      expect(panel.querySelector(".wb-talk-chat .skeleton")).not.toBeNull(); // the history is still on its way
      expect(panel.querySelector(":scope > .skeleton")).toBeNull(); // so what stands under the talk shows
      expect(panel.querySelector(".chat-welcome")).toBeNull();
    });

    it("the plan chat's cards do not wait long for it either", async () => {
      restore = stubViewport(1440);
      serve({ ...task("AWAITING_APPROVAL"), revision } as TaskDetail, { canWrite: false, maxMessageChars: 1000, notes: [] });
      server.use(http.get("/api/tasks/t1/discussion", never), http.get("/api/tasks/t1/decisions", () => json(question)));
      await renderApp("/tasks/t1");
      const panel = await talk();
      expect(await within(panel).findByRole("region", { name: "The agent asks you to choose" }, LATE)).toBeInTheDocument();
      expect(panel.querySelector(":scope > .skeleton")).toBeNull();
    });

    it("what the plan chat showed stays when the approved task starts to run", async () => {
      restore = stubViewport(1440);
      const d = { ...task("AWAITING_APPROVAL"), revision } as TaskDetail;
      serve(d, { canWrite: false, maxMessageChars: 1000, notes: [] });
      server.use(http.get("/api/tasks/t1/discussion", () => json(thread)));
      const { client } = await renderApp("/tasks/t1");
      const panel = await talk();
      await within(panel).findByText("Use two columns.");
      server.use(http.get("/api/tasks/t1", () => json(working())), http.get("/api/tasks/t1/notes", never));
      act(() => void client.invalidateQueries({ queryKey: ["tasks", "one", "t1"] }));
      expect(await within(panel).findByText("The agent works on “Billing API”")).toBeInTheDocument();
      expect(within(panel).getByText("Use two columns.")).toBeInTheDocument();
      expect(panel.querySelector(":scope > .skeleton")).toBeNull();
    });
  });

  it("before the work: the plan chat; after it: the messages only to read", async () => {
    restore = stubViewport(1440);
    const thread: DiscussionThread = { messages: [
      { id: "m1", role: "assistant", author: "planner/claude", planRevision: 1, text: "Like this:\n```go\nfunc Bill() {}\n```\nand `go test`.",
        status: "ANSWERED", createdAt: "2026-12-15T09:11:00Z", updatedAt: "2026-12-15T09:11:00Z" },
    ] as DiscussionThread["messages"], limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30,
      answerTimeoutSec: 600 }, canWrite: true, inFlight: false, used: 0, hasSession: false };
    serve({ ...task("READY"), revision: { number: 1, hash: "h", risk: "L1", summary: "S", maxParallel: 1, contracts: [], migrations: [],
      tests: [], docs: [], repositories: [], createdBy: "planner", createdAt: "2026-12-15T10:00:00Z", steps: [] } }, { canWrite: false, maxMessageChars: 1000, notes: [] });
    server.use(http.get("/api/tasks/t1/discussion", () => json(thread)));
    await renderApp("/tasks/t1");
    const panel = await talk();
    const chat = await within(panel).findByRole("region", { name: "Plan discussion" });
    expect(await within(chat).findByText(/Like this:/)).toBeInTheDocument();
    expect(chat.querySelector("pre, code")).toBeNull(); // the shell shows no code (owner, 15.12.2026)
    expect(chat).not.toHaveTextContent("func Bill");
    expect(chat).not.toHaveTextContent("go test");
    expect(within(panel).queryByRole("textbox", { name: "Message to the agent" })).toBeNull();
  });

  it("shows the history: the plan chat without code, the messages and each step's report, oldest first", async () => {
    restore = stubViewport(1440);
    const done: Step = { ...step, id: "s0", key: "db", title: "Bills table", state: "SUCCEEDED", report: "The bills table is there.\n```sql\nDROP TABLE x;\n```",
      attempts: [{ ...step.attempts[0]!, state: "SUCCEEDED", finishedAt: "2026-12-15T10:03:00Z" }] };
    const d = task("RUNNING");
    d.execution!.steps = [done, step];
    d.revision = { number: 1, hash: "h", risk: "L1", summary: "S", maxParallel: 1, contracts: [], migrations: [], tests: [], docs: [],
      repositories: [], createdBy: "planner", createdAt: "2026-12-15T09:00:00Z", steps: [] };
    serve(d, { canWrite: true, maxMessageChars: 1000, notes: [note({ id: "n1", text: "Use cents.", createdAt: "2026-12-15T10:04:00Z" })] });
    const thread = { messages: [
      { id: "m1", role: "user", author: owner.id, planRevision: 1, text: "Why a new table?", status: "ANSWERED", createdAt: "2026-12-15T09:10:00Z", updatedAt: "2026-12-15T09:10:00Z" },
      { id: "m2", role: "assistant", author: "planner/claude", planRevision: 1, text: "To keep history.\n```sql\nCREATE TABLE bills;\n```", status: "ANSWERED",
        createdAt: "2026-12-15T09:11:00Z", updatedAt: "2026-12-15T09:11:00Z" },
    ], limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 }, canWrite: false, inFlight: false, used: 1, hasSession: false };
    server.use(http.get("/api/tasks/t1/discussion", () => json(thread)));
    await renderApp("/tasks/t1");
    const panel = await talk();
    const list = await within(panel).findByRole("log", { name: "What was said" });
    const said = () => within(list).getAllByRole("article").filter((a) => !a.hasAttribute("aria-busy"));
    await waitFor(() => expect(said()).toHaveLength(4));
    const texts = said().map((li) => li.textContent ?? "");
    expect(texts[0]).toMatch(/Why a new table\?/);
    expect(texts[1]).toMatch(/To keep history\./);
    expect(texts[1]).not.toMatch(/CREATE TABLE/);
    expect(texts[2]).toMatch(/The agent finished “Bills table”.*The bills table is there\./);
    expect(texts[3]).toMatch(/Use cents\./);
    expect(texts[2]).not.toMatch(/DROP TABLE/);
  });

  it("sends one request key per note: a retry after a lost answer stores it once", async () => {
    restore = stubViewport(1440);
    const notes: AgentNotes = { canWrite: true, maxMessageChars: 1000, notes: [] };
    serve(task("RUNNING"), notes);
    const keys: string[] = [];
    let lose = true;
    server.use(http.post("/api/tasks/t1/notes", async ({ request }) => {
      const body = (await request.json()) as { text: string; requestKey: string };
      keys.push(body.requestKey);
      if (!notes.notes.some((n) => n.id === body.requestKey)) notes.notes.push(note({ id: body.requestKey, text: body.text }));
      if (lose) {
        lose = false;
        return HttpResponse.json({ error: "gateway_timeout", message: "" }, { status: 504 });
      }
      return json(note({ id: body.requestKey, text: body.text }), 200);
    }));
    await renderApp("/tasks/t1");
    const panel = await talk();
    const field = await within(panel).findByRole("textbox", { name: "Message to the agent" });
    await userEvent.type(field, "Use cents.{Enter}");
    expect(await within(panel).findByRole("alert")).toBeInTheDocument();
    await userEvent.type(field, "{Enter}");
    await waitFor(() => expect(field).toHaveValue(""));
    expect(keys).toHaveLength(2);
    expect(keys[0]).toMatch(/^[0-9a-f]{32}$/);
    expect(keys[1]).toBe(keys[0]);
    expect(notes.notes).toHaveLength(1);
  });

  it("says what one can write when nothing was said yet", async () => {
    restore = stubViewport(1440);
    serve(task("RUNNING"), { canWrite: true, maxMessageChars: 1000, notes: [] });
    await renderApp("/tasks/t1");
    const panel = await talk();
    expect(await within(panel).findByText(/Nothing said yet\. Write to the agent what it should keep in mind/)).toBeInTheDocument();
  });

  it("greets an empty talk with a title over the hint, while the agent works", async () => {
    restore = stubViewport(1440);
    serve(task("RUNNING"), { canWrite: true, maxMessageChars: 1000, notes: [] });
    await renderApp("/tasks/t1");
    const panel = await talk();
    expect(await within(panel).findByText("Talk to the agent while it works")).toBeInTheDocument();
  });

  it("the new composer in the right panel: a round Send named by its word, Enter and the button both send", async () => {
    restore = stubViewport(1440);
    const posted = serve(task("RUNNING"), { canWrite: true, maxMessageChars: 1000, notes: [] });
    const { container } = await renderApp("/tasks/t1");
    const panel = await talk();
    const field = await within(panel).findByRole("textbox", { name: "Message to the agent" });
    const send = within(panel).getByRole("button", { name: "Send" });
    expect(send).toHaveClass("composer-send");
    await userEvent.type(field, "By Enter.{Enter}");
    await waitFor(() => expect(posted).toEqual(["By Enter."]));
    await waitFor(() => expect(field).toHaveValue(""));
    await userEvent.type(field, "By the button.");
    await userEvent.click(within(panel).getByRole("button", { name: "Send" }));
    await waitFor(() => expect(posted).toEqual(["By Enter.", "By the button."]));
    await expectAccessible(container);
  });

  it.each(["READY", "AWAITING_APPROVAL"] as const)("%s: the planner's open decision is a card in the talk, and the answer goes to the server (KIN-569)", async (state) => {
    restore = stubViewport(1440);
    serve({ ...task(state), revision: { number: 1, hash: "h", risk: "L1", summary: "Plan", maxParallel: 1, contracts: [], migrations: [], tests: [], docs: [],
      repositories: [], createdBy: "planner", createdAt: "2026-12-15T10:00:00Z", steps: [] } } as TaskDetail, { canWrite: false, maxMessageChars: 1000, notes: [] });
    let list = { canAnswer: true, decisions: [{ id: "pd1", stepId: "planner_run1", stepKey: "planner", fence: 1, kind: "choice", question: "Which store?",
      options: [{ id: "files", label: "Files" }, { id: "db", label: "Database" }], state: "open", createdAt: "2026-12-15T10:05:00Z",
      expiresAt: "2026-12-18T10:05:00Z" }] };
    const answers: unknown[] = [];
    server.use(
      http.get("/api/tasks/t1/decisions", () => json(list)),
      http.post("/api/tasks/t1/decisions/pd1/answer", async ({ request }) => {
        answers.push(await request.json());
        const done = { ...list.decisions[0]!, state: "answered", answer: "files", answeredBy: owner.id, closedAt: "2026-12-15T10:06:00Z" };
        list = { canAnswer: false, decisions: [done] };
        return json(done);
      }),
    );
    await renderApp("/tasks/t1");
    const panel = await talk();
    const card = await within(panel).findByRole("region", { name: "The agent asks you to choose" }, { timeout: 15_000 });
    expect(within(panel).getByRole("region", { name: "Plan discussion" })).toBeInTheDocument();
    await userEvent.click(within(card).getByRole("button", { name: "Files" }));
    await waitFor(() => expect(answers).toEqual([{ option: "files" }]));
    await waitFor(() => expect(within(panel).queryByRole("region", { name: "The agent asks you to choose" })).toBeNull());
  });

  // The app's own query options (main.tsx): one retry, so a failure is met twice before it is shown.
  it("a plan discussion that cannot be read stays an error with Retry, beside the decision cards, without reading on and on (KIN-569)", async () => {
    restore = stubViewport(1440);
    serve({ ...task("READY"), revision: { number: 1, hash: "h", risk: "L1", summary: "Plan", maxParallel: 1, contracts: [], migrations: [], tests: [], docs: [],
      repositories: [], createdBy: "planner", createdAt: "2026-12-15T10:00:00Z", steps: [] } } as TaskDetail, { canWrite: false, maxMessageChars: 1000, notes: [] });
    let reads = 0;
    let down = true;
    server.use(
      http.get("/api/tasks/t1/decisions", () => json({ canAnswer: true, decisions: [{ id: "pd1", stepId: "planner_run1", stepKey: "planner", fence: 1,
        kind: "choice", question: "Which store?", options: [{ id: "files", label: "Files" }, { id: "db", label: "Database" }], state: "open",
        createdAt: "2026-12-15T10:05:00Z", expiresAt: "2026-12-18T10:05:00Z" }] })),
      http.get("/api/tasks/t1/discussion", () => {
        reads++;
        return down ? HttpResponse.json({ error: "internal", message: "boom" }, { status: 500 })
          : json({ messages: [], limits: { messagesPerHour: 30, maxMessageChars: 4000 }, canWrite: true, inFlight: false, used: 0, hasSession: false });
      }),
    );
    await renderApp("/tasks/t1", "en", null, { retry: 1, staleTime: 30_000, refetchOnWindowFocus: true });
    const panel = await talk();
    const card = await within(panel).findByRole("region", { name: "The agent asks you to choose" }, { timeout: 15_000 });
    const retry = await within(panel).findByRole("button", { name: "Try again" }, { timeout: 15_000 });
    await new Promise((r) => setTimeout(r, 2500)); // longer than the retry's wait: a loop would read again and again
    const read = reads;
    expect(read).toBeLessThanOrEqual(4);
    await new Promise((r) => setTimeout(r, 1500));
    expect(reads).toBe(read);
    expect(retry).toBeInTheDocument();
    expect(card).toBeInTheDocument();
    down = false;
    await userEvent.click(retry);
    expect(await within(panel).findByRole("textbox", { name: /message/i }, { timeout: 15_000 })).toBeInTheDocument();
    expect(card).toBeInTheDocument();
  }, 60_000);
});
