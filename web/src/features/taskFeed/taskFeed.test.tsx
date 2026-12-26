// KIN-435: one chat per task — every source in one feed, one field whose message the server names before it is sent.
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";
import { checkConnection } from "../../api/connection";
import type { AgentDecision, Blocker, DiscussionThread, PullRequest, Step, TaskDetail } from "../../api/types";
import { en } from "../../i18n/locales/en";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, fill } from "../../test/render";
import { feedTask, renderAlone, renderFeed, talkOf } from "../../test/taskFeed";
import { FIRST_READ_WAIT_MS } from "../../ui/useCappedWait";
import { SETTLE_MS } from "../../ui/settle";
import { BLOCKER_KINDS } from "../blockers/model";
import { writeText } from "../request/textDrafts";
import { openKinds, type Talk, type TalkMode } from "./api";
import { mergeFeed } from "./feed";
import type { AgentNote, AgentNotes } from "./notesApi";
import { TaskFeed } from "./TaskFeed";

vi.mock("./feed", async (real) => {
  const feed = await real<typeof import("./feed")>();
  return { ...feed, mergeFeed: vi.fn<typeof feed.mergeFeed>(feed.mergeFeed) };
});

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

/** Longer than a press counts as the second one of a double press (ui/settle.ts). */
const settle = () => act(() => new Promise((done) => setTimeout(done, SETTLE_MS + 50)));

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
      if (!openKinds(net.talk).includes(m.as as TalkMode["kind"])) return HttpResponse.json({ error: "talk_moved", message: "x", now: net.talk.kind, because: "" }, { status: 409 });
      if (m.as === "plan") return json({ kind: "plan", plan: { ...said(m.requestKey, "user", m.text, "10:30"), status: "PENDING" } }, 202);
      if (m.as === "question") {
        const turn = { id: "c1", state: "ANSWERED", number: 1, createdAt: at("10:30"), updatedAt: at("10:30") };
        return json({ kind: "question", question: { message: { id: m.requestKey, role: "user", author: "u1", text: m.text, createdAt: at("10:30"), turn }, wait: null } }, 202);
      }
      const n = note({ id: m.requestKey, text: m.text, requestKey: m.requestKey });
      net.notes.notes.push(n);
      return json(m.as === "interrupt" ? { kind: "interrupt", note: n, interrupted: { status: "stopping", steps: ["api"] } } : { kind: "note", note: n }, 202);
    }),
  );
  if (plan) server.use(http.get("/api/tasks/t1/discussion", () => json(plan)));
  if (decisions) server.use(http.get("/api/tasks/t1/decisions", () => json({ canAnswer: true, decisions })));
  return net;
}

/** What the server offers while an agent works and while a plan waits (workflow/domain/talk.go, TalkModes). */
const whileItWorks = (interrupt: Partial<TalkMode> = { stops: [{ stepId: "s1", fence: 1, title: "Billing API" }] }) => talkOf({ ...instruct, modes: [
  { kind: "question", maxMessageChars: 4000 }, { kind: "note", maxMessageChars: 1000, messages: instruct.messages },
  { kind: "interrupt", maxMessageChars: 1000, messages: instruct.messages, ...interrupt }] });
const whileThePlanWaits = () => talkOf({ ...discuss, modes: [{ kind: "question", maxMessageChars: 4000 }, { kind: "plan", maxMessageChars: 4000, messages: discuss.messages }] });

describe("a plan message nobody answered (KIN-635)", () => {
  it("says so in plain words and folds the server's sentence", async () => {
    serve({ talk: discuss, plan: thread([{ ...said("m1", "user", "Split it", "10:00"), status: "FAILED", reason: "runner went offline" }]) });
    await renderFeed(feedTask({ revision }));
    const log = await history();
    expect(await within(log).findByText("No answer came.")).toBeInTheDocument();
    expect(within(log).getByText("runner went offline").closest("details")).not.toHaveAttribute("open");
  });
});

describe("what a message is, chosen by the person (KIN-422)", () => {
  const mode = (name: string) => screen.getByRole("radio", { name });
  const reload = (client: { invalidateQueries: (f: object) => Promise<void> }) => act(() => client.invalidateQueries({ queryKey: ["tasks", "t1", "talk"] }));

  it.each([
    ["an agent works", whileItWorks, "Instruct", () => running()],
    ["a plan waits", whileThePlanWaits, "Discuss the plan", () => feedTask({ revision })],
  ] as const)("asks while %s with one press; the choice goes with the message (AC 1, 2)", async (_, talk, usual, task) => {
    const net = serve({ talk: talk(), plan: thread() });
    const { container } = await renderFeed(task());
    const user = userEvent.setup();
    const box = await field();
    expect(mode(usual)).toBeChecked();
    await user.click(mode("Ask"));
    expect(box).toHaveAccessibleDescription(expect.stringContaining("The agent will answer. The code and the plan stay as they are."));
    await expectAccessible(container);
    await fill(user, box, "Is it done?");
    await user.click(screen.getByRole("button", { name: "Ask" }));
    await waitFor(() => expect(net.posts).toMatchObject([{ as: "question", text: "Is it done?" }]));
    await waitFor(() => expect(box).toHaveValue(""));
    expect(mode(usual)).toBeChecked();
  });

  it("who never touches the choice sends what the server says", async () => {
    const net = serve({ talk: whileItWorks() });
    await renderFeed(running());
    await fill(userEvent.setup(), await field(), "Mind the cents");
    await userEvent.click(screen.getByRole("button", { name: "Instruct" }));
    await waitFor(() => expect(net.posts).toMatchObject([{ as: "note" }]));
  });

  it("is chosen with the keyboard, for words that are typed already too, and the words stay over a reload (AC 6)", async () => {
    const net = serve({ talk: whileItWorks() });
    const first = await renderFeed(running());
    const user = userEvent.setup();
    await fill(user, await field(), "Is it done?");
    await user.tab({ shift: true });
    expect(mode("Instruct")).toHaveFocus();
    await user.keyboard("{ArrowLeft}");
    expect(mode("Ask")).toBeChecked();
    expect(await field()).toHaveValue("Is it done?");
    first.unmount();
    await renderFeed(running());
    expect(await field()).toHaveValue("Is it done?");
    expect(mode("Ask")).toBeChecked();
    await userEvent.click(screen.getByRole("button", { name: "Ask" }));
    await waitFor(() => expect(net.posts).toMatchObject([{ as: "question" }]));
  });

  it("another choice after a send whose outcome is not known is another message", async () => {
    serve({ talk: whileItWorks() });
    const lost: Post[] = [];
    server.use(http.post("/api/tasks/t1/talk/messages", async ({ request }) => {
      lost.push((await request.json()) as Post);
      return apiError(500, "internal");
    }));
    await renderFeed(running());
    const user = userEvent.setup();
    await fill(user, await field(), "Use MySQL");
    await user.click(screen.getByRole("button", { name: "Instruct" }));
    await screen.findByRole("alert");
    await user.click(mode("Ask"));
    expect(screen.queryByRole("alert")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Ask" }));
    await waitFor(() => expect(lost.map((p) => p.as)).toEqual(["note", "question"]));
    expect(lost[1]!.requestKey).not.toBe(lost[0]!.requestKey);
  });

  it("an interrupt asks first, names what stops, and goes once however often it is pressed (AC 3)", async () => {
    const net = serve({ talk: whileItWorks({ stops: [{ stepId: "s1", fence: 1, title: "<b>Billing</b> API" }] }) });
    const { container } = await renderFeed(running());
    const user = userEvent.setup();
    const box = await field();
    await user.click(mode("Interrupt"));
    await fill(user, box, "Use the bills table");
    await user.click(screen.getByRole("button", { name: "Interrupt" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Interrupt the agent" });
    expect(within(dialog).getByRole("listitem")).toHaveTextContent("<b>Billing</b> API");
    expect(net.posts).toEqual([]);
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("button", { name: "Do not interrupt" }));
    expect(net.posts).toEqual([]);
    expect(box).toHaveValue("Use the bills table");
    await user.click(screen.getByRole("button", { name: "Interrupt" }));
    await user.dblClick(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Interrupt and pass it on" }));
    await waitFor(() => expect(net.posts).toMatchObject([{ as: "interrupt", text: "Use the bills table" }]));
    await waitFor(() => expect(box).toHaveValue(""));
    expect(mode("Instruct")).toBeChecked();
    expect(net.posts).toHaveLength(1);
  });

  it("an attempt that ends under the question leaves nothing to interrupt: the words stay, nothing goes by itself (AC 4)", async () => {
    const net = serve({ talk: whileItWorks() });
    const { client } = await renderFeed(running());
    const user = userEvent.setup();
    await user.click((await field(), mode("Interrupt")));
    await fill(user, await field(), "Use the bills table");
    await user.click(screen.getByRole("button", { name: "Interrupt" }));
    await screen.findByRole("alertdialog");
    net.talk = whileItWorks({ because: "nothing" });
    await reload(client);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(await field()).toHaveValue("Use the bills table");
    expect(screen.getByText("The task has changed while you were writing. Your message will now go as an instruction to the agent.")).toBeInTheDocument();
    expect(net.posts).toEqual([]);
  });

  it("a mode that is closed says why when it is pressed, and stays unchosen (AC 4)", async () => {
    serve({ talk: whileItWorks({ because: "nothing" }) });
    const { container } = await renderFeed(running());
    await field();
    const why = "There is nothing to interrupt: no agent is changing code right now.";
    expect(mode("Interrupt")).toHaveAttribute("aria-disabled", "true");
    expect(mode("Interrupt")).toHaveAccessibleDescription(why);
    await userEvent.click(mode("Interrupt"));
    expect(mode("Instruct")).toBeChecked();
    expect(await field()).toHaveAccessibleDescription(expect.stringContaining(why));
    await expectAccessible(container);
    await userEvent.click(mode("Ask"));
    expect(await field()).toHaveAccessibleDescription(expect.stringContaining("The agent will answer."));
  });

  it("a choice made before writing is dropped when it is closed: it does not come back later by itself", async () => {
    const net = serve({ talk: whileItWorks() });
    const { client } = await renderFeed(running());
    await field();
    await userEvent.click(mode("Interrupt"));
    net.talk = whileItWorks({ because: "nothing" });
    await reload(client);
    await waitFor(() => expect(mode("Instruct")).toBeChecked());
    net.talk = whileItWorks();
    await reload(client);
    await waitFor(() => expect(mode("Interrupt")).not.toHaveAttribute("aria-disabled"));
    expect(mode("Instruct")).toBeChecked();
  });

  it("words begun as a question stay one when an agent starts to work", async () => {
    const net = serve({ talk: talkOf() });
    const { client } = await renderFeed(running());
    await fill(userEvent.setup(), await field(), "Is it done?");
    net.talk = whileItWorks();
    await reload(client);
    await waitFor(() => expect(mode("Ask")).toBeChecked());
    expect(screen.queryByText(/The task has changed/)).toBeNull();
  });

  it("without the right to steer there is nothing to choose, and it says why (AC 5)", async () => {
    serve({ talk: talkOf({ modes: [{ kind: "question", maxMessageChars: 4000 }, { kind: "note", because: "no_right", maxMessageChars: 4000 },
      { kind: "interrupt", because: "no_right", maxMessageChars: 4000 }] }) });
    await renderFeed(running());
    await field();
    expect(screen.queryByRole("radio")).toBeNull();
    expect(screen.getAllByText("Only those who run the task can instruct the agent or change the plan.")).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Ask" })).toBeEnabled();
  });

  it("an answer that is being written keeps only another question back", async () => {
    const net = serve({ talk: whileItWorks() });
    const q = { id: "q1", role: "user", author: "u1", text: "What is left?", createdAt: at("10:02"), turn: { id: "c1", state: "QUEUED", number: 1, createdAt: at("10:02"), updatedAt: at("10:02") } };
    server.use(http.get("/api/tasks/t1/chat", () => json({ active: q.turn, wait: { code: "busy" }, canAsk: true, maxMessageChars: 4000, messages: [q] })));
    await renderFeed(running());
    const user = userEvent.setup();
    expect(await screen.findByText(/every machine that could answer is busy/)).toBeInTheDocument();
    await fill(user, await field(), "Mind the cents");
    await user.click(screen.getByRole("button", { name: "Instruct" }));
    await waitFor(() => expect(net.posts).toMatchObject([{ as: "note" }]));
    await user.click(mode("Ask"));
    expect(screen.queryByRole("button", { name: "Ask" })).toBeNull();
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();
  });

  it("speaks Russian", async () => {
    serve({ talk: whileItWorks() });
    await renderFeed(running(), { locale: "ru" });
    await screen.findByRole("textbox", { name: "Сообщение по задаче" });
    expect(screen.getAllByRole("radio").map((r) => r.closest("label")!.textContent)).toEqual(["Спросить", "Дать указание", "Прервать"]);
  });
});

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
    ["plan", discuss, "Discuss the plan", "The agent may change the plan. A new plan needs approval."],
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
    expect(await screen.findByText(/its messages are used up/)).toBeInTheDocument();
    expect(screen.getByText("Your messages this hour: 27 of 30.")).toBeInTheDocument();
    first.unmount();
    serve({ talk: talkOf({ kind: "plan", messages: { used: 16, max: 20 } }), plan: thread() });
    const second = await renderFeed(feedTask({ revision }));
    expect(await screen.findByText("Plan messages used: 16 of 20.")).toBeInTheDocument();
    second.unmount();
    serve({ talk: discuss, plan: thread() }); // plenty left: not a word of it
    await renderFeed(feedTask({ revision }));
    await field();
    expect(screen.queryByText(/Plan messages used/)).toBeNull();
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
    const now = await screen.findByRole("button", { name: "Instruct" });
    await userEvent.click(now); // the second half of a double press: not an answer to what was just said
    await settle();
    expect(net.posts).toHaveLength(1);
    await userEvent.click(now);
    await waitFor(() => expect(net.posts.map((p) => p.as)).toEqual(["plan", "note"]));
    expect(net.posts[1]!.requestKey).toBe(net.posts[0]!.requestKey); // the same words: the server stores them once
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

  it.each(["{Enter}", "a click"])("a kind that changes right before %s sends nothing: it says what would happen, and only the next press sends", async (press) => {
    const net = serve({ talk: talkOf() });
    const { client } = await renderFeed(running());
    const box = await field();
    const user = userEvent.setup();
    await fill(user, box, "Is it done?");
    net.talk = instruct;
    await act(() => client.invalidateQueries({ queryKey: ["tasks", "t1", "talk"] }));
    const button = await screen.findByRole("button", { name: "Instruct" });
    const go = () => (press === "a click" ? user.click(button) : user.type(box, "{Enter}"));
    await go();
    expect(await screen.findByRole("alert")).toHaveTextContent("Not sent yet: the task has changed. Your message will now go as an instruction to the agent. If that is right, send it once more.");
    await go(); // a double press
    expect(net.posts).toEqual([]);
    expect(box).toHaveValue("Is it done?");
    await settle();
    await go();
    await waitFor(() => expect(net.posts).toMatchObject([{ as: "note", text: "Is it done?" }]));
  });

  it("keeps the request key of a send whose outcome is not known while the words are the same, whatever kind and files it has by then", async () => {
    const files = { drafts: [{ id: "f1", name: "notes.md", size: 30, kind: "text", contentType: "text/plain", createdAt: at("10:00") }],
      attachmentLimits: { maxFileBytes: 1000, maxFiles: 3, maxMessageBytes: 3000 } } as Partial<DiscussionThread>;
    const plan = thread([], files);
    const net = serve({ talk: discuss, plan });
    const lost: Post[] = [];
    server.use(http.post("/api/tasks/t1/talk/messages", async ({ request }) => {
      lost.push((await request.json()) as Post);
      return apiError(500, "internal");
    }));
    const { client } = await renderFeed(feedTask({ revision }));
    const user = userEvent.setup();
    const box = await field();
    await screen.findByText("notes.md");
    await fill(user, box, "See the notes");
    await user.click(screen.getByRole("button", { name: "Discuss the plan" }));
    await waitFor(() => expect(lost).toHaveLength(1));
    expect(lost[0]!.attachments).toEqual(["f1"]);
    // The server had taken it with its file; then the plan was approved.
    plan.drafts = [];
    net.talk = instruct;
    await act(() => client.invalidateQueries());
    const button = await screen.findByRole("button", { name: "Instruct" });
    await user.click(button);
    await settle();
    await user.click(button);
    await waitFor(() => expect(lost).toHaveLength(2));
    expect(lost[1]).toMatchObject({ as: "note", requestKey: lost[0]!.requestKey });
    await user.type(box, " again"); // other words are another message
    await user.click(button);
    await waitFor(() => expect(lost).toHaveLength(3));
    expect(lost[2]!.requestKey).not.toBe(lost[0]!.requestKey);
  });

  it("a message that waited and may no longer go as what it was written as is offered back into the field, not for sending", async () => {
    const net = serve({ talk: discuss, plan: thread() });
    const { client } = await renderFeed(feedTask({ revision }));
    const user = userEvent.setup();
    const box = await field();
    await fill(user, box, "Split step two");
    let up = false;
    server.use(
      http.get("/api/health", () => (up ? json({ status: "ok", version: "t" }) : HttpResponse.error())),
      http.get("/api/auth/session", () => json({ authenticated: true, user: owner })),
    );
    await act(() => checkConnection());
    await user.click(screen.getByRole("button", { name: "Discuss the plan" }));
    expect((await screen.findAllByText("Waiting for the network")).length).toBeGreaterThan(0);
    net.talk = instruct;
    up = true;
    await act(() => checkConnection());
    await act(() => client.invalidateQueries());
    const line = (await within(await history()).findByText(/It can no longer go as a message about the plan/)).closest("article")!;
    expect(line.textContent!.match(/Not sent/g)).toHaveLength(1);
    expect(within(line).queryByRole("button", { name: "Send" })).toBeNull();
    await user.click(within(line).getByRole("button", { name: "Put it back into the field" }));
    expect(box).toHaveValue("Split step two");
    expect(box).toHaveFocus();
    const sent = net.posts.length;
    await user.click(screen.getByRole("button", { name: "Instruct" })); // it was written about the plan
    expect(await screen.findByRole("alert")).toHaveTextContent("Not sent yet");
    expect(net.posts).toHaveLength(sent);
  });

  const holder = (over: Partial<Blocker>): Blocker => ({ id: "b1", kind: "runner_offline", projectId: "p1", projectName: "Web", title: "Add billing", taskId: "t1", since: at("10:20"),
    who: { kind: "owner" }, action: "start_runner", where: { href: "/tasks/t1" }, impact: 1, actionable: true, mine: true, ...over }) as Blocker;
  const stands = (state: "BLOCKED" | "FAILED", blockers: Blocker[], over: Partial<TaskDetail> = {}) => {
    server.use(http.get("/api/blockers", () => json({ blockers, total: blockers.length })));
    return feedTask({ canManage: true, ...over, task: { state, ...(state === "BLOCKED" && { blockReason: "ci" }) } as TaskDetail["task"] });
  };
  const last = async () => within(await history()).getAllByRole("article").at(-1)!;

  it("says a refused merge last, with what to do and the way to the page, and does not promise that an instruction moves it on", async () => {
    serve({ talk: instruct, notes: notesOf(note()) });
    const pr = { repository: "acme/web", branch: "b", number: 7, base: "dev", state: "open", ci: "passed", merge: "failed", mergeCause: "behind", updatedAt: at("10:20") } as PullRequest;
    await renderFeed(stands("BLOCKED", [holder({ kind: "merge_failed", action: "retry_merge" })], { pullRequests: [pr] }));
    await waitFor(async () => expect(await last()).toHaveTextContent(en.mergeRefusal.what_behind.replace("{{base}}", "dev")));
    expect(await last()).toHaveTextContent(en.mergeRefusal.do_behind.replace("{{base}}", "dev"));
    expect(within(await last()).getByRole("link", { name: "Open on the task page" })).toHaveAttribute("href", "/tasks/t1#hold");
    expect(await field()).toHaveAccessibleDescription(expect.stringContaining("The agent reads this only if it starts another attempt."));
    expect(screen.getByText("The agent reads it if it starts another attempt.")).toBeInTheDocument();
  });

  it.each(BLOCKER_KINDS.filter((k) => k !== "decision"))("a task held by %s has a last line that leads to where it is settled", async (kind) => {
    serve();
    await renderFeed(stands("BLOCKED", [holder({ kind, action: "enable_runner", where: { href: kind === "runner_disabled" ? "/runners/r1" : "/tasks/t1#ci" } })]));
    await waitFor(async () => expect(await last()).toHaveTextContent(en.blockers.action_enable_runner));
    expect(within(await last()).getByRole("link")).toHaveAttribute("href", kind === "runner_disabled" ? "/runners/r1" : "/tasks/t1#hold");
  });

  it("a task that stops is told once, when what holds it was read after that; not while an older read says something else", async () => {
    const pr = { repository: "acme/web", branch: "b", number: 7, base: "dev", state: "open", ci: "passed", merge: "failed", mergeCause: "behind", updatedAt: at("10:20") } as PullRequest;
    serve({ talk: instruct, notes: notesOf(note()) });
    let blockers: Blocker[] = [];
    let answer: () => void = () => {};
    const { client } = await renderFeed(running());
    await field();
    const d = stands("BLOCKED", [], { pullRequests: [pr] });
    server.use(http.get("/api/tasks/t1", () => json(d)), http.get("/api/blockers", async () => {
      await new Promise<void>((done) => (answer = done));
      return json({ blockers, total: blockers.length });
    }));
    client.setQueryData(["blockers", "?taskId=t1"], { blockers: [holder({ kind: "ci_failing", action: "resume_ci" })], total: 1 }); // read before the stop
    await act(() => client.invalidateQueries({ queryKey: ["tasks"] }));
    await settle();
    expect(screen.queryByRole("link", { name: "Open on the task page" })).toBeNull();
    blockers = [holder({ kind: "merge_failed", action: "retry_merge" })];
    await act(async () => answer());
    const words = en.mergeRefusal.what_behind.replace("{{base}}", "dev");
    await waitFor(async () => expect(await last()).toHaveTextContent(words));
    await waitFor(() => expect(screen.getAllByText(words)).toHaveLength(2)); // the line, and the announcement
  });

  it("names who can move the task on to a reader who cannot", async () => {
    serve();
    await renderFeed({ ...stands("FAILED", []), canWork: false, canManage: false });
    await waitFor(async () => expect(await last()).toHaveTextContent(`${en.blockers.who}: ${en.blockers.whoIs_task_worker}`));
    expect(await last()).not.toHaveTextContent(en.failure.advise_failed);
  });

  it("the words remember what they were written as over a reload and another task", async () => {
    const net = serve({ talk: talkOf() });
    const first = await renderFeed(running());
    await fill(userEvent.setup(), await field(), "Is it done?");
    first.unmount();
    net.talk = instruct;
    await renderFeed(running());
    expect(await field()).toHaveValue("Is it done?");
    await userEvent.click(await screen.findByRole("button", { name: "Instruct" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Not sent yet");
    expect(net.posts).toEqual([]);
  });

  it("a failed task without a known cause leads to its page too", async () => {
    serve();
    await renderFeed(stands("FAILED", []));
    await waitFor(async () => expect(await last()).toHaveTextContent(en.failure.advise_failed));
  });

  it("what waits for the person is the last line, under an agent that is still answering", async () => {
    serve({ talk: talkOf(), decisions: [decision()], notes: notesOf(note({ createdAt: at("10:30") })) });
    await renderFeed(running());
    await waitFor(async () => expect(await last()).toHaveTextContent("Which store?"));
  });

  it("a key pressed in the field does not draw the history again", async () => {
    serve();
    server.use(http.get("/api/tasks/t1/chat", () => json({ active: null, wait: null, canAsk: true, maxMessageChars: 4000, messages: [
      { id: "q1", role: "user", author: "u1", text: "What is left?", createdAt: at("10:02") }] })));
    await renderFeed();
    const box = await field();
    await screen.findByText("What is left?");
    vi.mocked(mergeFeed).mockClear();
    await userEvent.type(box, "Hello there");
    expect(box).toHaveValue("Hello there");
    expect(mergeFeed).not.toHaveBeenCalled();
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

  it("waits for the approvals too: the line about the plan that waits does not come in later (KIN-686)", async () => {
    let answer = () => {};
    const held = new Promise<void>((done) => (answer = done));
    serve({ talk: discuss, plan: thread([said("m1", "user", "Split it", "10:00")]) });
    const approval = { id: "a1", taskId: "t1", scope: "execute", state: "pending", planRevision: 1, requestedAt: at("10:10") };
    server.use(http.get("/api/approvals", async () => {
      await held;
      return json([approval]);
    }));
    const task = feedTask({ revision, canManage: true, task: { state: "AWAITING_APPROVAL" } });
    const { container, client } = await renderFeed(task);
    await waitFor(() => expect(client.getQueryState(["discussion", "t1"])?.status ?? client.isFetching()).toBeTruthy());
    await waitFor(() => expect(client.isFetching()).toBe(1)); // only the approvals are out
    expect(container.querySelector(".task-feed > .skeleton")).not.toBeNull();
    expect(screen.queryByText("Split it")).toBeNull();
    answer();
    expect(within(await history()).getAllByRole("article")).toHaveLength(2);
  });

  it("reads earlier messages once, by the message they come before; the poll reads the newest page only", async () => {
    const asked: string[] = [];
    const q = (id: string, text: string, time: string) => ({ id, role: "user", author: "u1", text, createdAt: at(time) });
    let newest = [q("q1", "A later one", "09:00"), q("q2", "The latest", "09:10")];
    serve();
    server.use(http.get("/api/tasks/t1/chat", ({ request }) => {
      const before = new URL(request.url).searchParams.get("before");
      asked.push(before ?? "newest");
      const messages = before ? [q("q0", "The oldest", "08:00")] : newest;
      return json({ active: null, wait: null, canAsk: true, maxMessageChars: 4000, messages, earlier: !before });
    }));
    const { client } = await renderFeed();
    await screen.findByText("A later one");
    expect(screen.queryByText("The oldest")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Show earlier messages" }));
    expect(await screen.findByText("The oldest")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Show earlier messages" })).toBeNull();
    await waitFor(async () => expect(await history()).toHaveFocus());
    // A new message pushes one out of the newest page: it stays, between the older part and the page.
    newest = [newest[1]!, q("q3", "Brand new", "09:20")];
    await act(() => client.invalidateQueries({ queryKey: ["task-chat", "t1"] }));
    await screen.findByText("Brand new");
    expect(within(await history()).getAllByRole("article").map((x) => x.textContent)).toMatchObject(["The oldest", "A later one", "The latest", "Brand new"].map((x) => expect.stringContaining(x)));
    expect(asked.filter((x) => x !== "newest")).toEqual(["q1"]);
    // More came than a page holds: rather the newest page alone than a hole in the middle.
    newest = [q("q9", "Much later", "10:00")];
    await act(() => client.invalidateQueries({ queryKey: ["task-chat", "t1"] }));
    await screen.findByText("Much later");
    expect(screen.queryByText("The oldest")).toBeNull();
    expect(screen.getByRole("button", { name: "Show earlier messages" })).toBeInTheDocument();
  });

  it("KIN-635: with more still to read, the focus goes to the list, not to the button above the view", async () => {
    const q = (id: string, text: string, time: string) => ({ id, role: "user", author: "u1", text, createdAt: at(time) });
    serve();
    server.use(http.get("/api/tasks/t1/chat", ({ request }) => {
      const before = new URL(request.url).searchParams.get("before");
      const messages = before ? [q("q1", "An older one", "08:00")] : [q("q2", "The latest", "09:10")];
      return json({ active: null, wait: null, canAsk: true, maxMessageChars: 4000, messages, earlier: true });
    }));
    await renderFeed();
    await screen.findByText("The latest");
    await userEvent.click(screen.getByRole("button", { name: "Show earlier messages" }));
    expect(await screen.findByText("An older one")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Show earlier messages" })).toBeInTheDocument();
    await waitFor(async () => expect(await history()).toHaveFocus());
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
