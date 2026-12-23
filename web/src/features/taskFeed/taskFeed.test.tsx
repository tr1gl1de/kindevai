// KIN-435: one chat per task — every source in one feed, one field whose message the server names before it is sent.
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { AgentDecision, DiscussionThread, Step, TaskDetail } from "../../api/types";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible, fill } from "../../test/render";
import { feedTask, renderAlone, renderFeed, talkOf } from "../../test/taskFeed";
import { FIRST_READ_WAIT_MS } from "../../ui/useCappedWait";
import { writeText } from "../request/textDrafts";
import type { Talk } from "./api";
import type { AgentNote, AgentNotes } from "./notesApi";
import { TaskFeed } from "./TaskFeed";

const at = (time: string) => `2026-12-15T${time}:00Z`;
const attempt: Step["attempts"][number] = { number: 1, runnerId: "r1", fence: 2, state: "RUNNING", startedAt: at("10:00"), finishedAt: null,
  agent: "claude", workStartedAt: null, workEndedAt: null, workStatus: "running", workMs: 0, role: "implementer" } as Step["attempts"][number];
const step = (over: Partial<Step> = {}): Step => ({ id: "s1", key: "api", title: "Billing API", repository: "acme/api", dependsOn: [], state: "RUNNING", fence: 2,
  agentTime: { ms: 0, status: "running" }, report: "", attempts: [attempt], ...over });
const revision = { number: 1, hash: "h", risk: "L1", summary: "Plan", maxParallel: 1, contracts: [], migrations: [], tests: [], docs: [],
  repositories: [], createdBy: "planner", createdAt: at("09:00"), steps: [] } as unknown as TaskDetail["revision"];
const running = (steps = [step()], over: Partial<TaskDetail> = {}) => feedTask({ ...over, canManage: true, task: { state: "RUNNING" },
  execution: { id: "e1", planRevision: 1, planHash: "h", state: "RUNNING", createdAt: at("10:00"), finishedAt: null, steps, agentTime: { ms: 0, status: "running" }, summary: "" } });
const note = (over: Partial<AgentNote> = {}): AgentNote => ({ id: "n1", author: "u1", text: "Name it bills.", createdAt: at("10:01"), read: null, ...over });
const notesOf = (...notes: AgentNote[]): AgentNotes => ({ canWrite: true, maxMessageChars: 1000, notes });
const thread = (messages: object[] = [], over: Partial<DiscussionThread> = {}): DiscussionThread => ({ messages: messages as DiscussionThread["messages"],
  limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 }, canWrite: true, inFlight: false, used: 0, hasSession: true, ...over });
const said = (id: string, role: string, text: string, time: string) => ({ id, role, author: role === "user" ? "u1" : "planner/claude", planRevision: 1, text, status: "ANSWERED", createdAt: at(time), updatedAt: at(time) });
const decision = (over: Partial<AgentDecision> = {}): AgentDecision => ({ id: "d1", stepId: "s1", stepKey: "api", fence: 2, kind: "choice", state: "open", question: "Which store?",
  options: [{ id: "files", label: "Files" }, { id: "db", label: "Database" }], createdAt: at("10:05"), expiresAt: "2026-12-18T10:05:00Z", ...over }) as AgentDecision;

const instruct = talkOf({ kind: "note", maxMessageChars: 1000, messages: { used: 1, max: 50 } });
const discuss = talkOf({ kind: "plan", messages: { used: 3, max: 20 } });
const field = () => screen.findByRole("textbox", { name: "Message about the task" });
const history = () => screen.findByRole("log", { name: "Everything said and done about the task" });

interface Post { as: string; text: string; requestKey: string; attachments?: string[] }
/** The task's talk on the server: `talk` is what it says now; a message for something else is refused. */
function serve({ talk = talkOf(), notes, plan, decisions }: { talk?: Talk; notes?: AgentNotes; plan?: DiscussionThread; decisions?: AgentDecision[] } = {}) {
  const net = { talk, notes: notes ?? notesOf(), posts: [] as Post[] };
  server.use(
    http.get("/api/tasks/t1/talk", () => json(net.talk)),
    http.get("/api/tasks/t1/notes", () => json(net.notes)),
    http.get("/api/approvals", () => json([])),
    http.post("/api/tasks/t1/talk/messages", async ({ request }) => {
      const m = (await request.json()) as Post;
      net.posts.push(m);
      if (m.as !== net.talk.kind) return HttpResponse.json({ error: "talk_moved", message: "x", now: net.talk.kind, because: "" }, { status: 409 });
      if (m.as === "plan") return json({ kind: "plan", plan: { ...said(m.requestKey, "user", m.text, "10:30"), status: "PENDING" } }, 202);
      const n = note({ id: m.requestKey, text: m.text, requestKey: m.requestKey });
      net.notes.notes.push(n);
      return json({ kind: "note", note: n }, 202);
    }),
  );
  if (plan) server.use(http.get("/api/tasks/t1/discussion", () => json(plan)));
  if (decisions) server.use(http.get("/api/tasks/t1/decisions", () => json({ canAnswer: true, decisions })));
  return net;
}

describe("the one chat of a task (KIN-435)", () => {
  it("tells everything in one time order: plan talk, questions, instructions, steps; no code in what the planner says", async () => {
    const done = step({ id: "s0", title: "Bills table", state: "SUCCEEDED", report: "The table is there.\n```sql\nDROP TABLE x;\n```",
      attempts: [{ ...attempt, state: "SUCCEEDED", finishedAt: at("10:03") }] });
    serve({ talk: instruct, notes: notesOf(note({ text: "Use cents.", createdAt: at("10:04") })), plan: thread([
      said("m1", "user", "Why a new table?", "09:10"), said("m2", "assistant", "To keep history.\n```sql\nCREATE TABLE bills;\n```", "09:11")]) });
    server.use(http.get("/api/tasks/t1/chat", () => json({ active: null, wait: null, canAsk: true, maxMessageChars: 4000, messages: [
      { id: "q1", role: "user", author: "u9", text: "What is left?", createdAt: at("10:02") },
      { id: "a1", role: "assistant", author: "agent/claude", text: "The **API**.", replyTo: "q1", createdAt: at("10:05") }] })));
    const { container } = await renderFeed(running([done, step()], { revision }));
    const lines = within(await history()).getAllByRole("article").map((x) => x.textContent ?? "");
    expect(lines).toHaveLength(7);
    ["Why a new table?", "To keep history.", "What is left?", "Bills table", "Use cents.", "The API.", "Billing API"].forEach((words, i) => expect(lines[i]).toContain(words));
    expect(container).not.toHaveTextContent("CREATE TABLE");
    expect(container).not.toHaveTextContent("DROP TABLE");
    expect(screen.getByRole("link", { name: "Open the step" })).toHaveAttribute("href", "/tasks/t1?tab=steps#step-s0");
    expect(screen.getByRole("article", { name: "A colleague" })).toHaveTextContent("What is left?");
    await expectAccessible(container);
  });

  it.each([
    ["question", talkOf(), "Ask", "The agent will answer. The code and the plan stay as they are."],
    ["note", instruct, "Instruct", "The agent reads this at the start of its next attempt."],
    ["plan", discuss, "Discuss the plan", "The AI will answer and may change the plan. A new version needs approval again."],
  ] as const)("says before it is sent what a message does and sends it as that: %s", async (kind, talk, button, words) => {
    const net = serve({ talk, plan: thread() });
    await renderFeed(feedTask({ revision }));
    const box = await field();
    expect(box).toHaveAccessibleDescription(expect.stringContaining(words));
    await fill(userEvent.setup(), box, "Hello");
    await userEvent.click(screen.getByRole("button", { name: button }));
    await waitFor(() => expect(net.posts).toHaveLength(1));
    expect(net.posts[0]).toMatchObject({ as: kind, text: "Hello" });
  });

  it("tells a limit before it is hit, and why a message now does something else", async () => {
    serve({ talk: talkOf({ because: "plan_limit", hour: { used: 27, max: 30 } }) });
    const first = await renderFeed();
    expect(await screen.findByText(/The plan discussion has used all its messages/)).toBeInTheDocument();
    expect(screen.getByText("Your messages this hour: 27 of 30.")).toBeInTheDocument();
    first.unmount();
    serve({ talk: discuss, plan: thread() });
    await renderFeed(feedTask({ revision }));
    expect(await screen.findByText("Plan messages used: 3 of 20.")).toBeInTheDocument();
  });

  it("a message the task has moved away from is not sent as something else: the words stay and it says what it would be", async () => {
    const net = serve({ talk: discuss, plan: thread() });
    await renderFeed(feedTask({ revision }));
    const box = await field();
    await fill(userEvent.setup(), box, "Split step two");
    net.talk = instruct; // approved in another tab meanwhile
    await userEvent.click(screen.getByRole("button", { name: "Discuss the plan" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Not sent: the task has changed. Your message would now go as an instruction to the agent.");
    expect(box).toHaveValue("Split step two");
    await userEvent.click(await screen.findByRole("button", { name: "Instruct" }));
    await waitFor(() => expect(net.posts.map((p) => p.as)).toEqual(["plan", "note"]));
    await waitFor(() => expect(box).toHaveValue(""));
  });

  it("says in words that the kind changed under the writer, and keeps the field", async () => {
    const net = serve({ talk: discuss, plan: thread() });
    const { client } = await renderFeed(feedTask({ revision }));
    const box = await field();
    await fill(userEvent.setup(), box, "Half a thought");
    net.talk = instruct;
    await act(() => client.invalidateQueries({ queryKey: ["tasks", "t1", "talk"] }));
    expect(await screen.findByText("The task has changed while you were writing. Your message will now go as an instruction to the agent.")).toBeInTheDocument();
    expect(await field()).toBe(box);
    expect(box).toHaveValue("Half a thought");
    expect(box).toHaveFocus();
  });

  it("a source that cannot be read is a line with a retry; the others and the field stand (AC 5)", async () => {
    serve({ talk: instruct, notes: notesOf(note()) });
    let down = true;
    server.use(http.get("/api/tasks/t1/chat", () => (down ? apiError(500, "internal") : json({ active: null, wait: null, canAsk: true, maxMessageChars: 4000,
      messages: [{ id: "q1", role: "user", author: "u1", text: "Why so?", createdAt: at("10:00") }] }))));
    const { container } = await renderFeed(running());
    const line = await screen.findByText("Questions and answers could not be loaded.", { selector: "p" });
    expect(screen.getByText("Name it bills.")).toBeInTheDocument();
    expect(await field()).toBeEnabled();
    await expectAccessible(container);
    down = false;
    await userEvent.click(within(line.closest("article")!).getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Why so?")).toBeInTheDocument();
  });

  it("an agent's question is a line that leads to its one form; answered, it says what was chosen", async () => {
    const list = [decision()];
    serve({ talk: instruct, decisions: list });
    const { client } = await renderFeed(running());
    expect(await screen.findByRole("link", { name: "Answer" })).toHaveAttribute("href", "/tasks/t1#ask-d1");
    expect(screen.queryByRole("button", { name: "Files" })).toBeNull();
    list[0] = decision({ state: "answered", answer: "files", answeredBy: "u1", closedAt: at("10:06") });
    await act(() => client.invalidateQueries());
    expect(await screen.findByText("You answered: Files")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Answer" })).toBeNull();
  });

  it("a merge that waits is a line that leads to its card", async () => {
    serve({ talk: talkOf({ because: "merge_waits" }) });
    server.use(http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000, review: { approvalId: "ap1", pulls: [] } })));
    await renderFeed(feedTask({ canManage: true, task: { state: "VERIFYING" } }));
    expect(await screen.findByRole("link", { name: "Go to the decision" })).toHaveAttribute("href", "/tasks/t1#decide");
    expect(screen.queryByRole("button", { name: /Merge into/ })).toBeNull();
  });

  it("shows markup in a person's or an agent's words as text", async () => {
    serve({ talk: instruct, notes: notesOf(note({ text: "<img src=x onerror=alert(1)>" })), decisions: [decision({ question: "<b>Which?</b>" })] });
    const { container } = await renderFeed(running());
    expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeInTheDocument();
    expect(await screen.findByText("<b>Which?</b>")).toBeInTheDocument();
    expect(container.querySelector("img")).toBeNull();
  });

  it("shows what the agent does now, and announces a new line once", async () => {
    const net = serve({ talk: instruct, notes: notesOf(note()) });
    server.use(http.get("/api/tasks/t1/steps/s1/attempts/2/tools", () => json({ calls: [{ tool: "Bash", summary: "go test ./billing/...", status: "running", at: at("10:03") }] })));
    const { client, container } = await renderFeed(running());
    const turn = await screen.findByRole("article", { name: "Agent" });
    expect(await within(turn).findByRole("button", { name: /Bash.*In progress.*go test/ })).toBeInTheDocument();
    net.notes.notes.push(note({ id: "n2", author: "u9", text: "Keep the old column.", createdAt: at("10:09") }));
    await act(() => client.invalidateQueries());
    await screen.findByText("Keep the old column.");
    const spoken = [...container.querySelectorAll('[role="status"], output, [aria-live]')].map((x) => x.textContent).filter((x) => x?.includes("Keep the old column."));
    expect(spoken).toHaveLength(1);
  });

  it("is one placeholder until everything is read, but not for long (KIN-604)", async () => {
    serve({ talk: instruct, notes: notesOf(note()) });
    server.use(http.get("/api/tasks/t1/chat", () => new Promise<never>(() => {})));
    const { container } = await renderFeed(running());
    await waitFor(() => expect(container.querySelector(".task-feed > .skeleton")).not.toBeNull());
    expect(await screen.findByText("Name it bills.", undefined, { timeout: FIRST_READ_WAIT_MS * 4 })).toBeInTheDocument();
    expect(container.querySelector(".task-feed > .skeleton")).toBeNull();
    expect(await field()).toBeEnabled();
  });

  it("reads earlier messages on demand", async () => {
    const asked: string[] = [];
    serve();
    server.use(http.get("/api/tasks/t1/chat", ({ request }) => {
      const limit = new URL(request.url).searchParams.get("limit") ?? "";
      asked.push(limit);
      const old = { id: "q0", role: "user", author: "u1", text: "The oldest", createdAt: at("08:00") };
      const next = { id: "q1", role: "user", author: "u1", text: "A later one", createdAt: at("09:00") };
      return json({ active: null, wait: null, canAsk: true, maxMessageChars: 4000, messages: limit ? [old, next] : [next], earlier: !limit });
    }));
    await renderFeed();
    await screen.findByText("A later one");
    expect(screen.queryByText("The oldest")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Show earlier messages" }));
    expect(await screen.findByText("The oldest")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Show earlier messages" })).toBeNull();
    expect(asked.at(-1)).not.toBe("");
  });

  it("takes over words begun in one of the former fields", async () => {
    serve({ talk: instruct });
    writeText("u1/chat/note/t1", { text: "begun before", requestKey: "k".repeat(32) });
    await renderFeed(running());
    await waitFor(async () => expect(await field()).toHaveValue("begun before"));
  });

  it("files go with a plan message only: they wait while a message is something else", async () => {
    const files = { drafts: [{ id: "f1", name: "notes.md", size: 30, kind: "text", contentType: "text/plain", createdAt: at("10:00") }],
      attachmentLimits: { maxFileBytes: 1000, maxFiles: 3, maxMessageBytes: 3000 } } as Partial<DiscussionThread>;
    const net = serve({ talk: discuss, plan: thread([], files) });
    const { client } = await renderFeed(feedTask({ revision }));
    expect(await screen.findByText("notes.md")).toBeInTheDocument();
    net.talk = instruct;
    await act(() => client.invalidateQueries({ queryKey: ["tasks", "t1", "talk"] }));
    expect(await screen.findByText("1 attached file waits for the plan discussion and will not go with this message.")).toBeInTheDocument();
    await fill(userEvent.setup(), await field(), "Mind the cents");
    await userEvent.click(screen.getByRole("button", { name: "Instruct" }));
    await waitFor(() => expect(net.posts).toHaveLength(1));
    expect(net.posts[0]!.attachments).toBeUndefined();
  });

  it("speaks Russian: the buttons are named by what they do (AC 6)", async () => {
    serve({ talk: instruct });
    await renderFeed(running(), { locale: "ru" });
    expect(await screen.findByRole("button", { name: "Дать указание" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Сообщение по задаче" })).toHaveAccessibleDescription(expect.stringContaining("Агент прочтёт это в начале следующей попытки."));
  });

  it("without the right to write shows the history only", async () => {
    serve({ talk: talkOf({ kind: "" }), notes: notesOf(note()) });
    await renderFeed();
    expect(await screen.findByText("Only members of the project can write here. You can read the chat.")).toBeInTheDocument();
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("a task that may no longer be read shows nothing of its chat", async () => {
    serve({ notes: notesOf(note()) });
    const { client } = await renderFeed();
    await screen.findByText("Name it bills.");
    server.use(http.get("/api/tasks/t1", () => apiError(404, "not_found")), http.get("/api/tasks/t1/notes", () => apiError(404, "not_found")),
      http.get("/api/tasks/t1/talk", () => apiError(404, "not_found")));
    await act(() => client.invalidateQueries());
    await waitFor(() => expect(screen.queryByText("Name it bills.")).toBeNull());
  });

  it("the right panel names itself, a screen is named by its page", async () => {
    serve();
    server.use(http.get("/api/tasks/t1", () => json(feedTask())));
    await renderAlone(<TaskFeed taskId="t1" userId="u1" as="panel" heading />);
    expect(await screen.findByRole("heading", { level: 2, name: "Task chat" })).toBeInTheDocument();
  });
});
