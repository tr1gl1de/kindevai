import { QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { MemoryRouter } from "react-router";
import { describe, expect, it, vi } from "vitest";
import type {
  AgentSettings,
  Approval,
  ApprovalDetail,
  DiscussionLimits,
  DiscussionMessage,
  DiscussionThread,
  Me,
  PlanRevision,
  Project,
  TaskDetail,
} from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { apiError, json, owner, server } from "../../test/msw";
import { openPlanReply } from "../../test/planReply";
import { expectAccessible, expectStatus, fill, renderApp, renderWithI18n } from "../../test/render";
import { DiscussionPanel } from "./DiscussionPanel";
import { lookAtThePage } from "../../test/time";

const member: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };
const H = (c: string) => c.repeat(64);
const limits: DiscussionLimits = { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 };

const task = (over: Partial<TaskDetail> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add login", state: "AWAITING_APPROVAL", planRevision: 2,
    createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:05:00Z" },
  revision: { number: 2, hash: H("b"), risk: "L2", summary: "Login API and page", createdBy: "planner/claude",
    createdAt: "2026-11-24T10:04:00Z", maxParallel: 1, steps: [], contracts: [], migrations: [], tests: [], docs: [] },
  planning: null,
  execution: null,
  canManage: true,
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
  ...over,
});

const msg = (over: Partial<DiscussionMessage>): DiscussionMessage => ({
  id: "m1",
  role: "user",
  author: "u1",
  planRevision: 1,
  text: "Split the API step in two",
  status: "ANSWERED",
  createdAt: "2026-11-24T10:01:00Z",
  updatedAt: "2026-11-24T10:01:00Z",
  ...over,
});

const thread = (over: Partial<DiscussionThread> = {}): DiscussionThread => ({
  messages: [],
  limits,
  canWrite: true,
  inFlight: false,
  used: 0,
  hasSession: true,
  ...over,
});

const approval = (over: Partial<Approval> = {}): Approval => ({
  id: "a2", projectId: "p1", projectName: "Alpha", taskId: "t1", taskTitle: "Add login", planRevision: 2, planHash: H("b"),
  scope: "execute", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending",
  requestedAt: "2026-11-24T10:04:00Z", decidedAt: null, ...over,
});

const answered = thread({
  used: 1,
  messages: [
    msg({}),
    msg({ id: "m2", role: "assistant", author: "planner/claude", agent: "claude", model: "sonnet", replyTo: "m1",
      text: "Done. **Two steps** now:\n\n- `api` first\n- then `ui`\n\n```json\n{\"summary\":\"Login API and page\"}\n```" }),
    msg({ id: "m3", role: "system", author: "system", notice: "revision_created", revision: 2, replyTo: "m1",
      text: "version 2 created" }),
  ],
});

/** Task page with the given thread; the discussion endpoint is recorded. */
function taskPage(th: DiscussionThread | (() => DiscussionThread), d: TaskDetail = task(), approvals: Approval[] = []) {
  server.use(
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/approvals", () => json(approvals)),
    http.get("/api/tasks/t1/discussion", () => json(typeof th === "function" ? th() : th)),
  );
}

describe("plan discussion on the task page", () => {
  // KIN-389 (owner): what the agent did about a merge conflict reads as plain words, files folded, no code.
  it.each([
    ["en", /Dev changed the same files as this task/, /tests passed/, "1 file", /too large for the agent/, /Retry merge/],
    ["ru", /В dev поменяли те же файлы/, /Тесты проекта прошли/, "1 файл", /слишком большой/, /Повторить слияние/],
  ] as const)("tells what the agent did about a merge conflict (%s)", async (lng, resolved, tests, files, stopped, options) => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const details = { base: "dev", branch: "feature/t1--s1", repository: "acme/api", files: "api/login.go", pullRequest: "41" };
    taskPage(thread({ messages: [
      msg({ id: "c1", role: "system", author: "system", notice: "conflict_resolved", text: "conflict_resolved: ...",
        details: { ...details, count: "1", tests: "passed", reviewed: "true", summary: "Kept both checks." } }),
      msg({ id: "c2", role: "system", author: "system", notice: "conflict_stopped", text: "conflict_stopped: ...",
        details: { ...details, code: "too_large", why: "<<<<<<< HEAD" } }),
    ] }));
    await renderApp("/tasks/t1", lng);
    const log = await screen.findByRole("log", { name: lng === "en" ? "Task activity" : /./ });
    expect(await within(log).findByText(resolved)).toBeInTheDocument();
    expect(within(log).getByText(tests)).toBeInTheDocument();
    expect(within(log).getAllByText(files)[0]!.closest("details")).not.toBeNull();
    expect(within(log).getByText(stopped)).toBeInTheDocument();
    expect(within(log).getByText(options)).toBeInTheDocument();
    expect(log).not.toHaveTextContent("<<<<<<<");
  });

  // KIN-611: a merge made on GitHub is told in words: who, where, and that it was not the platform.
  it.each([
    ["en", /#41 of acme\/api was merged into dev on GitHub by alice, not by Kindevai/, /at commit eeeeeeeeee. Kindevai checked dddddddddd; commits after it were not checked/, /by somebody into release, not into dev/],
    ["ru", /#41 в acme\/api слит в dev на GitHub, а не через Kindevai. Кто слил: alice/, /на коммите eeeeeeeeee.*Kindevai проверил dddddddddd, коммиты после него не проверял/, /слит на GitHub в release, а не в dev/],
  ] as const)("tells a merge made on GitHub (%s)", async (lng, merged, unchecked, elsewhere) => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const details = { base: "dev", into: "dev", repository: "acme/api", pullRequest: "41", by: "alice" };
    const notice = (id: string, code: "merged_on_github" | "merged_unchecked" | "merged_elsewhere", more = {}) =>
      msg({ id, role: "system", author: "system", notice: code, text: `${code}: raw`, details: { ...details, ...more } });
    taskPage(thread({ messages: [notice("g1", "merged_on_github"), notice("g2", "merged_unchecked", { checked: "d".repeat(40), merged: "e".repeat(40) }),
      notice("g3", "merged_elsewhere", { into: "release", by: "" })] }));
    await renderApp("/tasks/t1", lng);
    const log = await screen.findByRole("log", { name: lng === "en" ? "Task activity" : /./ });
    expect(await within(log).findByText(merged)).toBeInTheDocument();
    expect(within(log).getByText(unchecked)).toBeInTheDocument();
    expect(within(log).getByText(elsewhere)).toBeInTheDocument();
    expect(log).not.toHaveTextContent("raw");
  });

  it("shows the thread with each message's revision, the AI answer and the new revision with its diff and re-approval", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    taskPage(answered, task(), [approval(), approval({ id: "a1", planRevision: 1, planHash: H("a"), state: "superseded" })]);
    const { container } = await renderApp("/tasks/t1");
    const panel = await screen.findByRole("region", { name: "Activity" });
    const log = await within(panel).findByRole("log", { name: "Task activity" });
    await within(log).findByText("Split the API step in two");
    const items = [...log.querySelectorAll<HTMLElement>(':scope > ol > li[data-kind="message"]')];
    expect(within(items[0]!).getByText("Split the API step in two")).toBeInTheDocument();
    expect(within(items[0]!).getByText("You")).toBeInTheDocument();
    expect(within(items[0]!).getByText("About version 1")).toBeInTheDocument();
    expect(within(items[0]!).getByText("Answered")).toBeInTheDocument();
    const answer = items[1]!;
    expect(within(answer).getByText("Agent · Claude Code · sonnet")).toBeInTheDocument();
    expect(within(answer).getByText("Two steps").tagName).toBe("STRONG");
    expect(within(answer).getByText("api").tagName).toBe("CODE");
    expect(within(answer).getAllByRole("listitem")).toHaveLength(2);
    expect(within(answer).getByText("Proposed plan (JSON)")).toBeInTheDocument();

    const card = within(log).getByRole("article", { name: "Version 2" });
    expect(within(card).getByText("The agent created version 2 of the plan from this answer.")).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Changes since version 1" })).toHaveAttribute("href", "/tasks/t1/plan/revisions/2");
    expect(within(card).getByText(/needs approval again/i)).toBeInTheDocument();
    expect(within(panel).queryByText(/messages used/)).not.toBeInTheDocument(); // plenty left (KIN-679)
    await expectAccessible(container);
  });

  it("shows the tool calls of the turn that wrote an answer, folded, their output as text (KIN-497)", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    taskPage(thread({ messages: [msg({ id: "m9", role: "assistant", author: "planner/claude", agent: "claude", text: "Read it.",
      tools: { calls: [{ tool: "Read", summary: "internal/login/api.go", input: '{"file_path":"internal/login/api.go"}',
        output: "<script>alert(1)</script>", status: "done", at: "2026-11-24T10:02:00Z", durationMs: 800 }] } })] }));
    const { container } = await renderApp("/tasks/t1");
    const log = await screen.findByRole("log", { name: "Task activity" });
    const row = await within(log).findByRole("button", { name: /Read.*Done.*internal\/login\/api\.go/ });
    await userEvent.setup().click(row);
    expect(within(log).getByLabelText("Output").textContent).toBe("<script>alert(1)</script>");
    expect(log.querySelector("script")).toBeNull();
    await expectAccessible(container);
  });

  it("renders AI text safely (KIN-406): HTML stays text, unsafe links are never turned into elements (XSS)", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const evil = '<img src=x onerror="alert(1)"><script>alert(2)</script> [click](javascript:alert(3)) <a href="https://evil">x</a>';
    taskPage(thread({ messages: [msg({ id: "m9", role: "assistant", author: "planner/claude", agent: "claude", text: evil })] }));
    await renderApp("/tasks/t1");
    const log = (await screen.findByRole("log", { name: "Task activity" })).querySelector<HTMLElement>('li[data-kind="message"]') ??
      (await screen.findByText(/alert\(2\)/)).closest("li")!;
    expect(log).toHaveTextContent('<img src=x onerror="alert(1)"><script>alert(2)</script>');
    expect(log.querySelector("img, script, iframe, a, [onerror]")).toBeNull();
    expect(within(log).queryByRole("link")).not.toBeInTheDocument();
  });

  it("counts characters, checks the length before sending, sends and follows the answer until it arrives", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    let posted: unknown;
    let polls = 0;
    const pending = msg({ id: "m5", planRevision: 2, text: "Add tests", status: "PENDING" });
    const state = { th: thread({ limits: { ...limits, maxMessageChars: 20 } }) };
    taskPage(() => {
      polls++;
      return state.th;
    });
    server.use(
      http.post("/api/tasks/t1/discussion/messages", async ({ request }) => {
        posted = await request.json();
        state.th = thread({ limits: state.th.limits, inFlight: true, used: 1, messages: [{ ...pending, status: "DELIVERED" }] });
        return json(pending, 202);
      }),
    );
    await openPlanReply();
    const user = userEvent.setup();
    const box = await screen.findByLabelText("Message to the agent");
    expect(screen.queryByText("0 / 20")).toBeNull(); // counted only near the limit (KIN-679)
    expect(screen.getByText("No messages yet. Ask the agent to change or explain the plan.")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(screen.getByRole("alert")).toHaveTextContent(/Write a message or attach a file first/);
    expect(box).toHaveFocus();

    await fill(user, box, "This message is far too long");
    expect(screen.getByText("28 / 20")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(screen.getByRole("alert")).toHaveTextContent(/longer than 20 characters/);
    expect(posted).toBeUndefined();
    expect(box).toHaveValue("This message is far too long");

    await user.clear(box);
    await fill(user, box, "Add tests");
    await user.click(screen.getByRole("button", { name: "Send" }));
    await expectStatus("Message sent. The agent will answer here.");
    expect(posted).toEqual({ text: "Add tests", requestKey: expect.any(String) });
    expect(box).toHaveValue("");
    const log = await screen.findByRole("log", { name: "Messages" });
    expect(await within(log).findByText("The agent is answering")).toBeInTheDocument();
    expect(screen.getByText(/The agent is answering the last message/)).toBeInTheDocument();

    // The answer arrives: the thread is polled while the AI works on a message.
    const before = polls;
    state.th = thread({ used: 1, messages: [{ ...pending, status: "ANSWERED" },
      msg({ id: "m6", role: "assistant", author: "planner/codex", agent: "codex", planRevision: 2, text: "Tests added." })] });
    expect(await within(log).findByText("Tests added.")).toBeInTheDocument();
    expect(polls).toBeGreaterThan(before);
  });

  it("shows a limit that refused the message with its reason and when to continue, keeping the text", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    taskPage(thread({ used: 3 }));
    server.use(
      http.post("/api/tasks/t1/discussion/messages", () =>
        HttpResponse.json(
          { error: "rate_limited", message: "x", code: "hourly_message_limit", limit: 30, retryAfterSec: 1500 },
          { status: 429, headers: { "Retry-After": "1500" } },
        ),
      ),
    );
    await openPlanReply();
    const user = userEvent.setup();
    const box = await screen.findByLabelText("Message to the agent");
    await fill(user, box, "One more idea");
    await user.click(screen.getByRole("button", { name: "Send" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("You reached the hourly message limit (30). Try again in 25 min.");
    expect(alert).toHaveTextContent(/You can send again at/);
    expect(box).toHaveValue("One more idea");
  });

  it("offers to send the last failed message again", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    let retried = "";
    taskPage(thread({ used: 2, messages: [
      msg({ id: "m1", status: "FAILED", reason: "runner went offline" }),
      msg({ id: "m2", text: "Second try", status: "FAILED", reason: "no answer within 10m" }),
    ] }));
    server.use(
      http.post("/api/tasks/t1/discussion/messages/:msg/retry", ({ params }) => {
        retried = String(params.msg);
        return json(msg({ id: "m2", text: "Second try", status: "PENDING" }), 202);
      }),
    );
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Task activity" });
    expect(await within(log).findByText("runner went offline")).toBeInTheDocument();
    expect(within(log).getAllByText("No answer")).toHaveLength(2);
    // KIN-635: plain words first; the server's sentence only as folded technical details.
    expect(within(log).getAllByText("No answer came.")).toHaveLength(2);
    expect(within(log).getByText("runner went offline").closest("details")).not.toHaveAttribute("open");
    const buttons = within(log).getAllByRole("button", { name: "Send again" });
    expect(buttons).toHaveLength(1); // only the last failed message
    await user.click(buttons[0]!);
    await expectStatus("Message sent again.");
    expect(retried).toBe("m2");
  });

  it("KIN-635: the plan chat on its own folds a failed message's reason too", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    taskPage(thread({ messages: [msg({ status: "FAILED", reason: "runner went offline" })] }));
    await renderWithI18n(
      <QueryClientProvider client={createQueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter>
          <DiscussionPanel taskId="t1" currentRevision={1} />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("No answer came.")).toBeInTheDocument();
    const reason = screen.getByText("runner went offline");
    expect(reason.closest("details")).not.toHaveAttribute("open");
  });

  it("is read-only for a project member and explains why", async () => {
    server.use(http.get("/api/auth/me", () => json(member)));
    taskPage(thread({ canWrite: false, messages: [msg({}), msg({ id: "m4", text: "Queued one", status: "PENDING" })] }),
      task({ canManage: false }));
    const { container } = await renderApp("/tasks/t1?tab=plan");
    const panel = await screen.findByRole("region", { name: "Plan discussion" });
    expect(await within(panel).findByText("Split the API step in two")).toBeInTheDocument();
    expect(within(panel).queryByLabelText("Message to the agent")).not.toBeInTheDocument();
    expect(within(panel).getByText(/task's author, the Owner and project admins can write/)).toBeInTheDocument();
    expect(within(panel).getByText("Waiting for a machine")).toBeInTheDocument(); // queued: the runner may be offline
    expect(within(panel).queryByRole("button", { name: "Send again" })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("tells a project admin when the plan cannot change in the task's state", async () => {
    server.use(http.get("/api/auth/me", () => json(member)));
    taskPage(thread({ canWrite: false }), task({ task: { ...task().task, state: "RUNNING" } }));
    await renderApp("/tasks/t1?tab=plan");
    const reason = await screen.findByText(/The plan can be discussed while the task is ready or waiting for approval/);
    expect(screen.queryByLabelText("Message to the agent")).not.toBeInTheDocument();
    // KIN-188: a chat nobody can write in says one thing — why — as a plain line, without the empty text or the counter.
    expect(reason).not.toHaveClass("card");
    expect(screen.queryByText(/No messages yet/)).not.toBeInTheDocument();
    expect(screen.queryByText(/messages used/)).not.toBeInTheDocument();
  });

  it("shows an error with a retry when the thread cannot be loaded", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    taskPage(thread());
    let fail = true;
    server.use(http.get("/api/tasks/t1/discussion", () => (fail ? apiError(500, "internal") : json(thread()))));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const panel = await screen.findByRole("region", { name: "Activity" });
    expect(await within(panel).findByRole("alert")).toBeInTheDocument();
    fail = false;
    await user.click(within(panel).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(within(panel).queryByRole("alert")).toBeNull());
    expect(screen.getByRole("link", { name: "Write in the task chat" })).toBeInTheDocument();
  });

  it("follows what the AI thinks while it answers (KIN-371)", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const asked: string[] = [];
    server.use(http.get("/api/tasks/t1/steps/:step/attempts/:fence/thinking", ({ params }) => {
      asked.push(`${params.step as string}/${params.fence as string}`);
      return json({ state: "waiting", from: 0, next: 0, active: true });
    }));
    taskPage(thread({ inFlight: true, used: 1, messages: [msg({ status: "DELIVERED" })], running: { stepId: "planner_r1", fence: 3, agent: "claude" } }));
    await openPlanReply();
    expect(await screen.findByText("thinking now")).toBeInTheDocument();
    expect(asked[0]).toBe("planner_r1/3");
  });

  it("offers Stop instead of Send while a question waits and cancels it (KIN-459)", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    let cancelled = "";
    const busy = thread({ inFlight: true, used: 1, messages: [msg({ id: "m9", status: "PENDING" })] });
    taskPage(busy);
    server.use(http.post("/api/tasks/t1/discussion/messages/:id/cancel", ({ params }) => {
      cancelled = params.id as string;
      return json({ ...busy.messages[0], status: "CANCELLED" });
    }));
    await openPlanReply();
    const user = userEvent.setup();
    const stop = await screen.findByRole("button", { name: "Stop" });
    expect(screen.queryByRole("button", { name: "Send" })).not.toBeInTheDocument();
    await user.click(stop);
    await vi.waitFor(() => expect(cancelled).toBe("m9"));
  });

  it("keeps the thread and the draft when a background poll fails", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    let fail = false;
    const busy = thread({ inFlight: true, used: 1, messages: [msg({ status: "DELIVERED" })] });
    taskPage(busy);
    server.use(http.get("/api/tasks/t1/discussion", () => (fail ? apiError(500, "internal") : json(busy))));
    await openPlanReply();
    const user = userEvent.setup();
    const box = await screen.findByLabelText("Message to the agent");
    await fill(user, box, "Half-written idea");
    fail = true;
    expect(await screen.findByText(/Could not refresh the discussion/)).toBeInTheDocument();
    expect(screen.getByLabelText("Message to the agent")).toHaveValue("Half-written idea");
    expect(screen.getByRole("log", { name: "Messages" })).toHaveTextContent("Split the API step in two");
  });

  it("is translated to Russian", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    taskPage(answered, task(), [approval()]);
    const { container } = await openPlanReply("ru");
    const panel = await screen.findByRole("region", { name: "Обсуждение плана" });
    expect(await within(panel).findByRole("article", { name: "Версия 2" })).toBeInTheDocument();
    expect(within(panel).getByLabelText("Сообщение агенту")).toBeInTheDocument();
    expect(within(panel).getByRole("button", { name: "Отправить" })).toBeInTheDocument();
    await expectAccessible(container);
  });
});

const rev = (n: number, hash: string): PlanRevision => ({
  number: n, hash, risk: "L2", createdBy: "planner/claude", createdAt: "2026-11-24T10:00:00Z",
  plan: { summary: "Login", risk: "L2", maxParallel: 1,
    steps: [{ key: "api", title: "API", repository: "acme/api", scope: [], dependsOn: [], capabilities: [] }],
    tests: [], contracts: [], migrations: [], docs: [] },
});

describe("plan discussion in the approval center", () => {
  it("shows the chat, names the revision on both decision buttons and offers the current revision when one is stale", async () => {
    const stale = approval({ id: "a1", planRevision: 1, planHash: H("a") });
    let current = false;
    const detail = (): ApprovalDetail => ({
      approval: current ? { ...stale, state: "superseded" } : stale,
      task: { id: "t1", title: "Add login", state: "AWAITING_APPROVAL", planRevision: 2 },
      revision: rev(1, H("a")),
      previous: null,
      changes: [],
      related: [stale, approval()],
      canDecide: true,
    });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a1", () => json(detail())),
      http.post("/api/approvals/a1/approve", () => {
        current = true;
        return apiError(409, "stale_revision");
      }),
      http.get("/api/tasks/t1/discussion", () => json(answered)),
    );
    const { container } = await renderApp("/approvals/a1");
    const user = userEvent.setup();
    const panel = await screen.findByRole("region", { name: "Plan discussion" });
    expect(await within(panel).findByRole("article", { name: "Version 2" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reject version 1" })).toBeInTheDocument();
    await expectAccessible(container);

    lookAtThePage();
    await user.click(screen.getByRole("button", { name: "Approve version 1" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Version 1 is no longer current");
    const open = await within(alert).findByRole("link", { name: "Review version 2" });
    expect(open).toHaveAttribute("href", "/approvals/a2");
  });
});

// KIN-430: the plan discussion is built from the shared chat parts (ui/MessageList, ui/Composer), as the task chat is.
describe("plan discussion as a chat (KIN-430)", () => {
  const stale = approval({ id: "a1", planRevision: 1, planHash: H("a") });
  function approvalPage(th: DiscussionThread | (() => DiscussionThread)) {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a1", () => json<ApprovalDetail>({ approval: stale,
        task: { id: "t1", title: "Add login", state: "AWAITING_APPROVAL", planRevision: 2 }, revision: rev(1, H("a")), previous: null,
        changes: [], related: [stale, approval()], canDecide: true })),
      http.get("/api/tasks/t1/discussion", () => json(typeof th === "function" ? th() : th)),
    );
  }

  it("says who, when and which version once per turn, and again for another colleague or another version (KIN-677)", async () => {
    approvalPage(thread({ messages: [
      msg({ id: "a", author: "u7", text: "one" }), msg({ id: "b", author: "u7", text: "two" }),
      msg({ id: "c", author: "u8", text: "three" }), msg({ id: "d", author: "u8", text: "four", planRevision: 2 }),
    ] }));
    await renderApp("/approvals/a1");
    const log = await screen.findByRole("log", { name: "Messages" });
    const heads = ["one", "two", "three", "four"].map((words) => within(log).getByText(words).closest("article")!.querySelector(".message-meta")?.textContent ?? "");
    expect(heads.map((h) => /About version (\d)/.exec(h)?.[1])).toEqual(["1", undefined, "1", "2"]);
  });

  it("shows the thread as a chat: the person's words, the answer as Markdown, the new revision as a notice, actions on each", async () => {
    approvalPage(answered);
    const { container } = await renderApp("/approvals/a1");
    const panel = await screen.findByRole("region", { name: "Plan discussion" });
    const log = await within(panel).findByRole("log", { name: "Messages" });
    const [question, answer, notice] = within(log).getAllByRole("article", { name: /^(You|Agent · Claude Code · sonnet|Notice)$/ });
    expect(question).toHaveTextContent("Split the API step in two");
    expect(within(question!).getByText("About version 1")).toBeInTheDocument();
    expect(within(question!).getByText("Answered")).toBeInTheDocument();
    expect(within(answer!).getByText("Two steps").tagName).toBe("STRONG");
    expect(within(answer!).getByText("Proposed plan (JSON)")).toBeInTheDocument();
    expect(within(notice!).getByRole("article", { name: "Version 2" })).toBeInTheDocument();
    expect(within(question!).getByRole("button", { name: "Copy message" })).toBeInTheDocument();
    expect(within(answer!).getByRole("button", { name: "Copy message" })).toBeInTheDocument();
    expect(within(panel).queryByText(/messages used/)).not.toBeInTheDocument(); // plenty left (KIN-679)
    await expectAccessible(container);
  });

  it("sends with Enter, keeps Shift+Enter for a new line, and puts the last question back to edit", async () => {
    let posted: unknown;
    const state = { th: answered };
    approvalPage(() => state.th);
    server.use(http.post("/api/tasks/t1/discussion/messages", async ({ request }) => {
      posted = await request.json();
      state.th = thread({ ...answered, used: 2, inFlight: true,
        messages: [...answered.messages, msg({ id: "m7", planRevision: 2, text: "And\nthe docs", status: "PENDING" })] });
      return json(msg({ id: "m7", planRevision: 2, text: "And\nthe docs", status: "PENDING" }), 202);
    }));
    await renderApp("/approvals/a1");
    const user = userEvent.setup();
    const panel = await screen.findByRole("region", { name: "Plan discussion" });
    const box = await within(panel).findByRole("textbox", { name: "Message to the agent" });
    const log = within(panel).getByRole("log", { name: "Messages" });
    await user.click(within(log).getByRole("button", { name: "Edit and resend" }));
    expect(box).toHaveValue("Split the API step in two");
    expect(box).toHaveFocus();
    await user.clear(box);
    await user.type(box, "And{Shift>}{Enter}{/Shift}the docs");
    expect(posted).toBeUndefined();
    await user.keyboard("{Enter}");
    await expectStatus("Message sent. The agent will answer here.");
    expect(posted).toEqual({ text: "And\nthe docs", requestKey: expect.any(String) });
    expect(box).toHaveValue("");
    expect(await within(log).findByText("Waiting for a machine")).toBeInTheDocument();
    // While a question waits, nothing is put back to edit.
    expect(within(log).queryByRole("button", { name: "Edit and resend" })).not.toBeInTheDocument();
  });

  it("folds what the AI thinks into the answer being written, and offers no edit to a reader", async () => {
    server.use(http.get("/api/tasks/t1/steps/:step/attempts/:fence/thinking", () => json({ state: "waiting", from: 0, next: 0, active: true })));
    approvalPage(thread({ inFlight: true, used: 1, messages: [msg({ status: "DELIVERED" })], running: { stepId: "planner_r1", fence: 3, agent: "claude" } }));
    await renderApp("/approvals/a1");
    const panel = await screen.findByRole("region", { name: "Plan discussion" });
    const log = await within(panel).findByRole("log", { name: "Messages" });
    const answering = await within(log).findByRole("article", { name: "Agent" });
    expect(answering).toHaveAttribute("aria-busy", "true");
    expect(within(answering).getByText("thinking now")).toBeInTheDocument();
    expect(within(log).queryByRole("button", { name: "Edit and resend" })).not.toBeInTheDocument();
  });

  it("sends one request key per draft: a retry after a lost answer stores one message; new text, new key", async () => {
    const keys: string[] = [];
    const stored = new Map<string, DiscussionMessage>();
    let lose = true;
    approvalPage(() => thread({ ...answered, used: 1 + stored.size, messages: [...answered.messages, ...stored.values()] }));
    server.use(http.post("/api/tasks/t1/discussion/messages", async ({ request }) => {
      const body = (await request.json()) as { text: string; requestKey: string };
      keys.push(body.requestKey);
      const had = stored.get(body.requestKey);
      const m = had ?? msg({ id: `k${stored.size}`, planRevision: 2, text: body.text, status: "ANSWERED" });
      stored.set(body.requestKey, m);
      if (lose) {
        lose = false;
        return apiError(504, "gateway_timeout"); // stored, but the answer was lost
      }
      return json(m, had ? 200 : 202);
    }));
    await renderApp("/approvals/a1");
    const user = userEvent.setup();
    const panel = await screen.findByRole("region", { name: "Plan discussion" });
    const box = await within(panel).findByRole("textbox", { name: "Message to the agent" });
    await fill(user, box, "Add tests");
    await user.keyboard("{Enter}");
    expect(await within(panel).findByRole("alert")).toBeInTheDocument();
    expect(box).toHaveValue("Add tests");
    await user.keyboard("{Enter}");
    await expectStatus("Message sent. The agent will answer here.");
    expect(keys).toHaveLength(2);
    expect(keys[1]).toBe(keys[0]);
    expect(keys[0]).toMatch(/^[0-9a-f]{32}$/);
    expect(stored.size).toBe(1);
    await fill(user, box, "And the docs");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(keys).toHaveLength(3));
    expect(keys[2]).not.toBe(keys[0]);
  });

  it("keeps Send waiting while a message is on its way, and keeps what is typed meanwhile", async () => {
    let release = () => {};
    const held = new Promise<void>((r) => (release = r));
    approvalPage(answered);
    server.use(http.post("/api/tasks/t1/discussion/messages", async () => {
      await held;
      return json(msg({ id: "m9", planRevision: 2, text: "First", status: "PENDING" }), 202);
    }));
    await renderApp("/approvals/a1");
    const user = userEvent.setup();
    const panel = await screen.findByRole("region", { name: "Plan discussion" });
    const box = await within(panel).findByRole("textbox", { name: "Message to the agent" });
    await fill(user, box, "First");
    await user.keyboard("{Enter}");
    const send = await within(panel).findByRole("button", { name: "Sending…" });
    expect(send).toBeDisabled();
    await user.type(box, " and more");
    release();
    await expectStatus("Message sent. The agent will answer here.");
    expect(box).toHaveValue("First and more"); // only what was sent is cleared, and it is no longer the whole text
  });

  it("is a chat in Russian too", async () => {
    approvalPage(answered);
    const { container } = await renderApp("/approvals/a1", "ru");
    const panel = await screen.findByRole("region", { name: "Обсуждение плана" });
    const log = await within(panel).findByRole("log", { name: "Сообщения" });
    expect(within(log).getByRole("article", { name: "Уведомление" })).toBeInTheDocument();
    expect(within(panel).getByRole("textbox", { name: "Сообщение агенту" })).toBeInTheDocument();
    expect(within(panel).getByText(/Enter отправляет/)).toBeInTheDocument();
    await expectAccessible(container);
  });
});

describe("stale decision without a pending current revision", () => {
  it("links to the task's current plan", async () => {
    const stale = approval({ id: "a1", planRevision: 1, planHash: H("a") });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a1", () => json<ApprovalDetail>({ approval: stale,
        task: { id: "t1", title: "Add login", state: "READY", planRevision: 2 }, revision: rev(1, H("a")), previous: null,
        changes: [], related: [stale], canDecide: true })),
      http.post("/api/approvals/a1/approve", () => apiError(409, "stale_revision")),
    );
    await renderApp("/approvals/a1");
    const user = userEvent.setup();
    const approve = await screen.findByRole("button", { name: "Approve version 1" });
    lookAtThePage();
    await user.click(approve);
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByRole("link", { name: "Open the task's current plan" })).toHaveAttribute("href", "/tasks/t1");
  });
});

describe("plan discussion limits (Owner, KIN-408 sliders)", () => {
  const settings: AgentSettings = { switches: [], bindings: [], cooldowns: [] };

  it("criterion 1+2+3: a slider per limit with its unit, range and value text; saves once per move with the existing PUT", async () => {
    const saved: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.get("/api/plan-discussion/limits", () => json({ ...limits, answerTimeoutSec: 630 })),
      http.put("/api/plan-discussion/limits", async ({ request }) => {
        const body = await request.json();
        saved.push(body);
        return json(body);
      }),
    );
    const { container } = await renderApp("/agents");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Plan discussion limits" });
    // KIN-408 follow-up (KIN-279 page height): the values in one line, the sliders on demand.
    expect(within(section).getByText("Characters per message: 4,000 chars · Messages per task: 20 messages · Messages per hour per person: 30 messages · Answer timeout: 11 min")).toBeInTheDocument();
    const fold = within(section).getByText("Change the limits").closest("details")!;
    expect(fold).not.toHaveAttribute("open");
    await user.click(within(section).getByText("Change the limits"));
    expect(fold).toHaveAttribute("open");
    const chars = within(section).getByRole("slider", { name: "Characters per message" });
    expect(chars).toHaveAttribute("min", "1");
    expect(chars).toHaveAttribute("max", "8000");
    expect(chars).toHaveAttribute("aria-valuetext", "4,000 chars");
    expect(chars).toHaveAccessibleDescription(/Longer messages are refused before sending\. From 1 to 8,000 chars\./);
    expect(within(section).getByRole("slider", { name: "Answer timeout" })).toHaveAttribute("aria-valuetext", "11 min");
    expect(within(section).getByRole("slider", { name: "Messages per task" })).toHaveAttribute("max", "1000");
    await expectAccessible(container);

    // Typing previews; the save happens once, when the field is left.
    const exact = within(section).getByRole("spinbutton", { name: "Characters per message: exact value" });
    await user.clear(exact);
    await fill(user, exact, "2000");
    expect(saved).toEqual([]);
    expect(within(section).getByText("2,000 chars")).toBeInTheDocument(); // the live preview
    await user.tab();
    await expectStatus("Plan discussion limits saved.");
    // The timeout shows whole minutes; untouched, its exact seconds are kept.
    expect(saved).toEqual([{ maxMessageChars: 2000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 630 }]);

    // Criterion 2: reset to the default saves the default.
    await user.click(within(section).getByRole("button", { name: "Reset to 4,000 chars: Characters per message" }));
    await waitFor(() => expect(saved).toHaveLength(2));
    expect(saved[1]).toEqual({ maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 630 });

    const timeout = within(section).getByRole("spinbutton", { name: "Answer timeout: exact value" });
    await user.clear(timeout);
    await fill(user, timeout, "15");
    await user.tab();
    await waitFor(() => expect(saved).toHaveLength(3));
    expect(saved[2]).toEqual({ maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 900 });
  });

  it("review: saves one at a time; a commit made while one is saving is sent after it, with both values", async () => {
    const saved: DiscussionLimits[] = [];
    let release!: () => void;
    const first = new Promise<void>((r) => (release = r));
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.get("/api/plan-discussion/limits", () => json(limits)),
      http.put("/api/plan-discussion/limits", async ({ request }) => {
        const body = (await request.json()) as DiscussionLimits;
        saved.push(body);
        if (saved.length === 1) await first; // A's answer comes last
        return json(body);
      }),
    );
    await renderApp("/agents");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Plan discussion limits" });
    const chars = within(section).getByRole("spinbutton", { name: "Characters per message: exact value" });
    await user.clear(chars);
    await fill(user, chars, "2000");
    await user.tab(); // A
    await waitFor(() => expect(saved).toHaveLength(1));
    const timeout = within(section).getByRole("slider", { name: "Answer timeout" });
    timeout.focus();
    await user.keyboard("{End}"); // B, while A is in flight
    await new Promise((r) => setTimeout(r, 50));
    expect(saved).toHaveLength(1); // B waits for A
    release();
    await waitFor(() => expect(saved).toHaveLength(2));
    expect(saved[1]).toEqual({ maxMessageChars: 2000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 3600 });
    await waitFor(() => expect(timeout).toHaveAttribute("aria-valuetext", "60 min"));
    expect(within(section).getByRole("slider", { name: "Characters per message" })).toHaveAttribute("aria-valuetext", "2,000 chars");
  });

  it("review: a refused value goes back to the saved one with the reason, the other change is still saved, and it can be tried again", async () => {
    const saved: DiscussionLimits[] = [];
    let release!: () => void;
    const first = new Promise<void>((r) => (release = r));
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.get("/api/plan-discussion/limits", () => json(limits)),
      http.put("/api/plan-discussion/limits", async ({ request }) => {
        const body = (await request.json()) as DiscussionLimits;
        saved.push(body);
        if (saved.length === 1) {
          await first;
          return apiError(422, "validation", "maxMessagesPerHour");
        }
        return json(body);
      }),
    );
    await renderApp("/agents");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Plan discussion limits" });
    const perHour = within(section).getByRole("slider", { name: "Messages per hour per person" });
    perHour.focus();
    await user.keyboard("{End}"); // A: refused
    await waitFor(() => expect(saved).toHaveLength(1));
    const timeout = within(section).getByRole("slider", { name: "Answer timeout" });
    timeout.focus();
    await user.keyboard("{End}"); // B
    release();
    expect(await within(section).findByText("Enter a whole number between 1 and 1000.")).toBeInTheDocument();
    await waitFor(() => expect(saved).toHaveLength(2));
    // B went without A's refused value; A's slider is back at the saved value.
    expect(saved[1]).toEqual({ ...limits, answerTimeoutSec: 3600 });
    await waitFor(() => expect(within(section).getByRole("slider", { name: "Messages per hour per person" })).toHaveAttribute("aria-valuetext", "30 messages"));
    // The same value again is sent again.
    const again = within(section).getByRole("slider", { name: "Messages per hour per person" });
    again.focus();
    await user.keyboard("{End}");
    await waitFor(() => expect(saved).toHaveLength(3));
    expect(saved[2]).toEqual({ ...limits, maxMessagesPerHour: 1000, answerTimeoutSec: 3600 });
  });

  it("KIN-421: the task chat's answer cap and queue timeout are sliders too, saved in the server's units", async () => {
    const saved: DiscussionLimits[] = [];
    const chat = { ...limits, chatAnswerTimeoutSec: 300, chatAnswerTokens: 200_000, chatQueueTimeoutSec: 3600 };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.get("/api/plan-discussion/limits", () => json(chat)),
      http.put("/api/plan-discussion/limits", async ({ request }) => {
        const body = (await request.json()) as DiscussionLimits;
        saved.push(body);
        return json(body);
      }),
    );
    const { container } = await renderApp("/agents");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Plan discussion limits" });
    expect(within(section).getByText("Task chat answer time: 5 min · Task chat answer size: 200 thousand tokens · Task chat queue wait: 60 min")).toBeInTheDocument();
    await user.click(within(section).getByText("Change the limits"));
    const tokens = within(section).getByRole("slider", { name: "Task chat answer size" });
    expect(tokens).toHaveAttribute("min", "1");
    expect(tokens).toHaveAttribute("max", "5000");
    const queue = within(section).getByRole("slider", { name: "Task chat queue wait" });
    expect(queue).toHaveAttribute("min", "5");
    expect(queue).toHaveAttribute("max", "10080");
    await expectAccessible(container);
    const exact = within(section).getByRole("spinbutton", { name: "Task chat answer size: exact value" });
    await user.clear(exact);
    await fill(user, exact, "50");
    await user.tab();
    await waitFor(() => expect(saved).toHaveLength(1));
    expect(saved[0]).toEqual({ ...chat, chatAnswerTokens: 50_000 });
    const time = within(section).getByRole("slider", { name: "Task chat answer time" });
    time.focus();
    await user.keyboard("{End}");
    await waitFor(() => expect(saved).toHaveLength(2));
    expect(saved[1]).toEqual({ ...chat, chatAnswerTokens: 50_000, chatAnswerTimeoutSec: 3600 });
    queue.focus();
    await user.keyboard("{Home}");
    await waitFor(() => expect(saved).toHaveLength(3));
    expect(saved[2]?.chatQueueTimeoutSec).toBe(300);
  });

  it("criterion 2+3: shows a 422 on the slider of the refused field, in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.get("/api/plan-discussion/limits", () => json(limits)),
      http.put("/api/plan-discussion/limits", () => apiError(422, "validation", "maxMessagesPerHour")),
    );
    const { container } = await renderApp("/agents", "ru");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Лимиты обсуждения плана" });
    const perHour = within(section).getByRole("slider", { name: "Сообщений в час на человека" });
    perHour.focus();
    await user.keyboard("{End}");
    const error = await within(section).findByText("Введите целое число от 1 до 1000.");
    expect(perHour).toHaveAccessibleDescription(/^Введите целое число от 1 до 1000\./);
    expect(error).toBeInTheDocument();
    expect(within(section).getByRole("spinbutton", { name: "Сообщений в час на человека: точное значение" })).toHaveAttribute("aria-invalid", "true");
    await expectAccessible(container);
  });
});

// KIN-463: every composer shows what to write (placeholder) while the hidden label keeps the accessible name; the counter
// is its own element, apart from the hint.
describe("plan discussion composer cue", () => {
  it.each([
    ["en", "Message to the agent", "Write your message to the agent", "Over the limit"],
    ["ru", "Сообщение агенту", "Напишите сообщение агенту", "Превышен лимит"],
  ] as const)("names the field, shows a placeholder and a separate counter (%s)", async (lng, name, placeholder, over) => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    taskPage(thread({ limits: { ...limits, maxMessageChars: 5 } }));
    await openPlanReply(lng);
    const box = await screen.findByRole("textbox", { name });
    expect(box).toHaveAttribute("placeholder", placeholder);
    const form = box.closest("form")!;
    expect(form.querySelector(".composer-counter")).toBeNull(); // counted only near the limit (KIN-679)
    const status = within(form).getByRole("status");
    expect(status).toBeEmptyDOMElement();
    await userEvent.type(box, "abcdefg");
    const counter = within(form).getByText(/^7 \/ 5/, { selector: ".composer-counter" });
    expect(box.getAttribute("aria-describedby")).toContain(counter.id);
    expect(counter.closest(".composer-hint")).toBeNull();
    expect(counter).toHaveClass("over");
    expect(counter).toHaveTextContent(over);
    expect(status).toHaveTextContent(over);
    await userEvent.clear(box);
    expect(form.querySelector(".composer-counter")).toBeNull();
    expect(status).toBeEmptyDOMElement();
  });
});
