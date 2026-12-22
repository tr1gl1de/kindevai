// KIN-393: the task in the workbench's centre — what is needed first, what was done in plain words, no code anywhere.
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentDecision, AgentDecisions, Approval, ApprovalDetail, PlanRevision, Step, TaskDetail } from "../../api/types";
import { DECISIONS_POLL_MS } from "../decisions/api";
import { FIRST_READ_WAIT_MS } from "../../ui/useCappedWait";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const H = "2".repeat(64);
const approval: Approval = {
  id: "a2", projectId: "p1", projectName: "Alpha", taskId: "t1", taskTitle: "Add billing", planRevision: 2, planHash: H,
  scope: "execute", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: "2026-12-15T10:00:00Z", decidedAt: null,
};
const revision: PlanRevision = {
  number: 2, hash: H, risk: "L2", createdBy: "planner", createdAt: "2026-12-15T10:00:00Z",
  plan: { summary: "Billing tables and API", risk: "L2", maxParallel: 1, tests: [], contracts: [], migrations: [], docs: [],
    steps: [{ key: "api", title: "Billing API", repository: "acme/api", scope: ["internal/billing"], dependsOn: [], capabilities: [] }] },
};
const step: Step = {
  id: "s1", key: "api", title: "Billing API", repository: "acme/api", dependsOn: [], state: "SUCCEEDED", fence: 1,
  agentTime: { ms: 1000, status: "complete" }, report: "Bills are stored and can be listed.",
  attempts: [{ number: 1, runnerId: "r1", fence: 1, state: "SUCCEEDED", startedAt: "2026-12-15T10:00:00Z", finishedAt: "2026-12-15T10:05:00Z",
    agent: "claude", workStartedAt: null, workEndedAt: null, workStatus: "complete", workMs: 1000, role: "implementer" }],
  review: { phase: "publish", round: 0, maxRounds: 2,
    handoff: { attempt: 1, summary: "func Bill() { return nil }", docs: [], openQuestions: [], files: ["internal/billing/bill.go"], filesTotal: 1,
      testStatus: "passed", tests: { command: "go test ./...", exitCode: 0, timedOut: false, durationMs: 10, output: "ok  	billing	0.01s" } },
    verdict: { attempt: 2, round: 0, verdict: "approve", summary: "LGTM: `if err != nil { return }`", findings: [{ severity: "minor", file: "a.go", line: 3, message: "x := 1" }] } },
};
const task = (state: TaskDetail["task"]["state"]): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add billing", state, planRevision: 2, createdAt: "2026-12-15T10:00:00Z", updatedAt: "2026-12-15T10:00:00Z" },
  revision: { number: 2, hash: H, risk: "L2", summary: "Billing tables and API", maxParallel: 1, contracts: [], migrations: [], tests: [], docs: [],
    repositories: [], createdBy: "planner", createdAt: "2026-12-15T10:00:00Z",
    steps: [{ key: "api", title: "Billing API", repository: "acme/api", role: "implementer", scope: [], dependsOn: [], capabilities: [], reads: [] }] },
  planning: null, canManage: true, canMergeWithoutCI: false,
  execution: { id: "e1", planRevision: 2, planHash: H, state: "SUCCEEDED", createdAt: "2026-12-15T10:00:00Z", finishedAt: null, steps: [step],
    agentTime: { ms: 1000, status: "complete" }, summary: step.report },
  pullRequests: [{ repository: "acme/api", branch: "feature/t1--s1", headSha: "h", state: "open", number: 7, url: "https://github.com/acme/api/pull/7",
    current: true, ci: "passed", updatedAt: "2026-12-15T10:05:00Z" }],
  time: { agentMs: 1000, agentStatus: "complete", calendarMs: 0, running: false, started: true },
}) as TaskDetail;

function serve(d: TaskDetail, approvals: Approval[] = []) {
  sessionStorage.setItem("kindevai.shell", "ide");
  const detail: ApprovalDetail = { approval, task: { id: "t1", title: "Add billing", state: d.task.state, planRevision: 2 }, revision,
    previous: null, changes: [], related: [approval], canDecide: true };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/approvals", () => json(approvals)),
    http.get("/api/approvals/a2", () => json(detail)),
    http.get("/api/projects", () => json([{ id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-12-15T10:00:00Z" }])),
  );
}

describe("task desk (KIN-393)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  it("puts the decision first, then what was done in plain words, then the folded rest", async () => {
    restore = stubViewport(1440);
    serve(task("AWAITING_APPROVAL"), [approval]);
    const { container } = await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 }); // two lazy chunks on a loaded machine
    const main = screen.getByRole("main");
    const decision = await within(main).findByRole("region", { name: "Run plan revision 2" });
    const done = within(main).getByRole("region", { name: "What was done" });
    expect(decision.compareDocumentPosition(done) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(done).getByText("Bills are stored and can be listed.")).toBeInTheDocument();
    expect(container.querySelectorAll("main .button.primary")).toHaveLength(1);
    for (const name of ["Plan", "Checks", "Details"]) expect(within(main).getByRole("region", { name })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("KIN-608: shows the decision that comes up while the page is open", async () => {
    restore = stubViewport(1440);
    serve(task("ANALYZING"));
    await renderApp("/tasks/t1", "en", null, { retry: false, staleTime: 30_000 }); // as main.tsx
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    await screen.findByRole("region", { name: "What was done" });
    expect(screen.queryByRole("region", { name: "Run plan revision 2" })).toBeNull();
    serve(task("AWAITING_APPROVAL"), [approval]);
    expect(await screen.findByRole("region", { name: "Run plan revision 2" }, { timeout: 10_000 })).toBeInTheDocument();
  });

  // KIN-608: whether the approvals are read again depends on the task, which may be loaded, or come to life, after them.
  describe.each([["ide", "region", "Run plan revision 2"], ["classic", "link", "Review and approve"]] as const)("approvals known before the task moves: %s", (shell, role, name) => {
    const decision = () => screen.findByRole(role, { name }, { timeout: 10_000 });

    it("reads them again once the task is loaded", async () => {
      restore = stubViewport(1440);
      serve(task("ANALYZING"));
      sessionStorage.setItem("kindevai.shell", shell);
      let loaded = () => {};
      const slow = new Promise<void>((resolve) => { loaded = resolve; });
      server.use(http.get("/api/tasks/t1", async () => { await slow; return json(task("ANALYZING")); }));
      const { client } = await renderApp("/tasks/t1", "en", null, { retry: false, staleTime: 30_000 });
      client.setQueryData(["approvals", "task", "t1"], []);
      loaded();
      await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
      serve(task("AWAITING_APPROVAL"), [approval]);
      expect(await decision()).toBeInTheDocument();
    });

    it("reads them again once an ended task is started anew", async () => {
      restore = stubViewport(1440);
      serve(task("FAILED"));
      sessionStorage.setItem("kindevai.shell", shell);
      const { client } = await renderApp("/tasks/t1", "en", null, { retry: false, staleTime: 30_000 });
      await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
      expect(client.getQueryData(["approvals", "task", "t1"])).toEqual([]);
      serve(task("AWAITING_APPROVAL"), [approval]);
      act(() => { client.setQueryData(["tasks", "one", "t1"], task("ANALYZING")); }); // what Retry does with its answer
      expect(await decision()).toBeInTheDocument();
    });
  });

  it("shows no code: no diff, log, test output, handoff or review text; results, counts and the pull request instead", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING"));
    await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 }); // two lazy chunks on a loaded machine
    const main = screen.getByRole("main");
    await within(main).findByRole("region", { name: "What was done" });
    for (const code of ["func Bill()", "if err != nil", "x := 1", "ok  \tbilling", "go test ./..."]) {
      expect(main).not.toHaveTextContent(code);
    }
    expect(main.querySelector("pre")).toBeNull();
    const checks = within(main).getByRole("region", { name: "Checks" });
    expect(within(checks).getByText("1 remark")).toBeInTheDocument();
    const prs = within(main).getByRole("region", { name: "Pull requests" });
    expect(within(prs).getByRole("link", { name: /acme\/api #7/ })).toHaveAttribute("href", "https://github.com/acme/api/pull/7");
    // KIN-558: the desk's own links are 44 px touch targets on a phone (base.css .touch-link).
    expect(within(prs).getByRole("link", { name: /acme\/api #7/ })).toHaveClass("touch-link");
    expect(main.querySelector("dl.details a")).toHaveClass("touch-link");
    // One place each (KIN-399): the pull request in its section, the review in "What was done".
    expect(within(main).getAllByRole("link", { name: /#7/ })).toHaveLength(1);
    expect(within(main).getByRole("list", { name: "Task facts" })).not.toHaveTextContent("Review");
  });

  const review = (testStatus: "passed" | "failed" | "missing", verdict: "approve" | "changes_requested" | null) => ({
    ...step.review!, handoff: { ...step.review!.handoff!, testStatus }, verdict: verdict && { ...step.review!.verdict!, verdict },
  });
  it.each([
    ["passed", [review("passed", "approve")], "ChecksPassed"],
    ["one of two failed its tests", [review("passed", null), review("failed", null)], "Checks1 of 2 failed"],
    ["sent back by the second agent", [review("passed", "changes_requested")], "Checks1 of 1 failed"],
    ["not known", [review("missing", null)], "Checks"],
    ["only partly known", [review("passed", null), review("missing", null)], "Checks"],
  ])("sums the checks up by their result: %s (KIN-585)", async (_name, reviews, text) => {
    restore = stubViewport(1440);
    const d = task("VERIFYING");
    d.execution!.steps = reviews.map((r, i) => ({ ...step, id: `s${i}`, key: `k${i}`, review: r }));
    serve(d);
    await renderApp("/tasks/t1");
    const heading = await screen.findByRole("heading", { level: 2, name: "Checks" }, { timeout: 15_000 });
    expect(heading.closest("summary")!.textContent).toBe(text);
  });

  it("KIN-421: the chat with the agent is a tab of the task in any state, ?tab=chat opens it", async () => {
    restore = stubViewport(1440);
    serve(task("COMPLETED"));
    server.use(http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 })));
    const { container } = await renderApp("/tasks/t1?tab=chat");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    expect(await screen.findByRole("tab", { name: "Ask the agent" })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByRole("textbox", { name: "Your question to the agent" }, { timeout: 15_000 })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Plan" })).toBeNull();
    await expectAccessible(container);
  });

  it("KIN-421: the classic task page has the chat tab too", async () => {
    restore = stubViewport(1440);
    serve({ ...task("VERIFYING"), pullRequests: [] });
    sessionStorage.setItem("kindevai.shell", "classic");
    server.use(http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 })));
    await renderApp("/tasks/t1?tab=chat");
    expect(await screen.findByRole("tab", { name: "Ask the agent" })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByRole("textbox", { name: "Your question to the agent" }, { timeout: 15_000 })).toBeInTheDocument();
  });

  it("keeps the classic task page for a browser that chose the classic frame", async () => {
    restore = stubViewport(1440);
    serve({ ...task("VERIFYING"), pullRequests: [] });
    sessionStorage.setItem("kindevai.shell", "classic");
    await renderApp("/tasks/t1");
    expect(await screen.findByRole("tablist")).toBeInTheDocument();
  });

  it("offers one approval only, the one on the screen, when two wait", async () => {
    restore = stubViewport(1440);
    const merge: Approval = { ...approval, id: "a3", scope: "integrate_dev" };
    serve(task("VERIFYING"), [merge, { ...approval, id: "a4", reason: "scope_exceeded" }]);
    server.use(http.get("/api/approvals/a3", () => apiError(404, "not_found")));
    const { container } = await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 }); // two lazy chunks on a loaded machine
    await screen.findByRole("region", { name: "What was done" });
    expect(container.querySelectorAll("main .button.primary").length).toBeLessThanOrEqual(1);
    expect(screen.queryByRole("link", { name: /Approve/ })).toBeNull();
  });

  it("says when the requests could not be read, and keeps the CLI's words folded away", async () => {
    restore = stubViewport(1440);
    serve({ ...task("FAILED"), task: { ...task("FAILED").task, reason: "panic: runtime error at main.go:12" } });
    server.use(http.get("/api/approvals", () => apiError(500, "internal")));
    await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 }); // two lazy chunks on a loaded machine
    // The list and the talk beside the desk report their own reads, each with its own retry: the desk's is meant here.
    const main = screen.getByRole("main");
    await within(main).findByText("What this task waits for could not be loaded");
    expect(within(main).getByRole("button", { name: "Try again" })).toBeInTheDocument();
    // KIN-583: the original text is there for who looks into it, folded.
    expect((await screen.findByText(/main\.go:12/)).closest("details")).not.toHaveAttribute("open");
  });

  it("keeps words apart in the header and says who started the task in plain words", async () => {
    restore = stubViewport(1440);
    serve({ ...task("VERIFYING"), startedBy: "demo", task: { ...task("VERIFYING").task, youtrackIssue: "ATLAS-105" } } as TaskDetail);
    await renderApp("/tasks/t1", "ru");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    const facts = await screen.findByRole("list", { name: /Факты|сведения/i });
    expect(facts).toHaveTextContent("Проект Alpha");
    expect(facts).toHaveTextContent("Автор demo"); // "Кто запустил" once a planner ran; no gender brackets either way
    expect(facts).toHaveTextContent("YouTrack ATLAS-105");
    expect(facts.textContent).not.toMatch(/\(а\)/);
  });

  // KIN-564: attempts, steps and the interrupt states are reachable in the workbench, not only on the classic page.
  const interrupted = (): TaskDetail => {
    const d = task("RUNNING");
    const e = d.execution!;
    e.steps = [{ ...step, state: "RUNNING", attempts: [
      { ...step.attempts[0]!, number: 1, state: "RUNNING", finishedAt: null, interruptPending: true },
      { ...step.attempts[0]!, number: 2, state: "CANCELLED", interrupted: true },
    ] }];
    return d;
  };

  it("KIN-564: on a computer the steps are a tab with the attempts and the interrupt states", async () => {
    restore = stubViewport(1440);
    serve(interrupted());
    await renderApp("/tasks/t1?tab=steps");
    expect(await screen.findByRole("tab", { name: "Steps" }, { timeout: 15_000 })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByRole("list", { name: /api/ })).toBeInTheDocument();
    expect(screen.getByText(/Stopping at a safe point/)).toBeInTheDocument();
    expect(screen.getByText(/Interrupted by you/)).toBeInTheDocument();
  });

  it("KIN-564: on a phone the steps are a folded section of the screen, open when linked", async () => {
    restore = stubViewport(390);
    serve(interrupted());
    await renderApp("/tasks/t1?tab=steps");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    expect(screen.queryByRole("tab", { name: "Steps" })).toBeNull();
    expect(await screen.findByRole("list", { name: /api/ })).toBeVisible();
    expect(screen.getByText(/Stopping at a safe point/)).toBeInTheDocument();
  });

  it("KIN-564: a stopping attempt turns into an interrupted one when the task refreshes", async () => {
    restore = stubViewport(1440);
    serve(interrupted());
    await renderApp("/tasks/t1?tab=steps");
    expect(await screen.findByText(/Stopping at a safe point/, {}, { timeout: 15_000 })).toBeInTheDocument();
    const later = interrupted();
    later.execution!.steps[0]!.attempts[0] = { ...later.execution!.steps[0]!.attempts[0]!, interruptPending: false, state: "CANCELLED", interrupted: true, finishedAt: "2026-12-15T10:06:00Z" };
    server.use(http.get("/api/tasks/t1", () => json(later)));
    await waitFor(() => expect(screen.queryByText(/Stopping at a safe point/)).toBeNull(), { timeout: 9_000 });
    expect(screen.getAllByText(/Interrupted by you/)).toHaveLength(2);
  }, 30_000);

  it("KIN-564: on a 375 px phone the folded steps open by a tap, without the link", async () => {
    restore = stubViewport(375);
    serve(interrupted());
    await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    expect(screen.queryByRole("list", { name: /api/ })).toBeNull(); // folded: not in the accessible tree
    await userEvent.click(await screen.findByText("Steps", { selector: ".disclosure-title" }));
    expect(await screen.findByRole("list", { name: /api/ })).toBeVisible();
  });

  it("KIN-564: #ci lands on the pull requests with their CI, on a computer and on a phone", async () => {
    for (const width of [1440, 375]) {
      restore = stubViewport(width);
      serve(task("VERIFYING"));
      const { unmount } = await renderApp("/tasks/t1#ci");
      const heading = await screen.findByRole("heading", { level: 2, name: /Pull request/i }, { timeout: 15_000 });
      expect(heading).toBeVisible();
      await waitFor(() => expect(heading).toHaveFocus());
      unmount();
      restore();
    }
  });
});

// KIN-569: what the planner or the agent asks stands on the task's page, above its tabs.
const asked = (over: Partial<AgentDecision> = {}): AgentDecision => ({
  id: "d1", stepId: "planner_run1", stepKey: "planner", fence: 1, kind: "choice", question: "Which store?",
  options: [{ id: "sqlite", label: "SQLite" }, { id: "files", label: "Files" }], recommended: "sqlite", state: "open",
  createdAt: "2026-12-15T10:05:00Z", expiresAt: "2026-12-18T10:05:00Z", ...over,
});

/** What screen readers were told by the requests' status lines, one entry per line that spoke. */
const told = () => [...document.querySelectorAll("output.visually-hidden")].map((o) => o.textContent ?? "").filter((x) => x.includes("Answered"));

describe("open decisions on the task page (KIN-569)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  const questions = (list: AgentDecisions) => {
    const answers: unknown[] = [];
    server.use(
      http.get("/api/tasks/t1/decisions", () => json(list)),
      http.post("/api/tasks/t1/decisions/d1/answer", async ({ request }) => {
        answers.push(await request.json());
        list.decisions = [asked({ state: "answered", answer: "files", answeredBy: owner.id, closedAt: "2026-12-15T10:06:00Z" })];
        list.canAnswer = false;
        return json(list.decisions[0]);
      }),
    );
    return answers;
  };
  const opened = async () => {
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    return screen.getByRole("main");
  };
  const card = { name: "The agent asks you to choose" };

  it.each(["READY", "AWAITING_APPROVAL", "RUNNING", "BLOCKED"] as const)("%s: the open decision stands above the tabs, with its options", async (state) => {
    restore = stubViewport(1440);
    serve(task(state), state === "AWAITING_APPROVAL" ? [approval] : []);
    questions({ canAnswer: true, decisions: [asked()] });
    await renderApp("/tasks/t1");
    const main = await opened();
    const c = await within(main).findByRole("region", card);
    expect(within(c).getByText("Which store?")).toBeInTheDocument();
    expect(within(c).getByRole("button", { name: "Files" })).toBeInTheDocument();
    const tabs = within(main).getByRole("tablist");
    expect(c.compareDocumentPosition(tabs) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const done = within(main).queryAllByRole("region", { name: "What was done" });
    expect(done.every((x) => (c.compareDocumentPosition(x) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0)).toBe(true);
  });

  it("an answer closes the card on the page and in the talk without a reload, and is announced once", async () => {
    restore = stubViewport(1440);
    serve(task("RUNNING"));
    const answers = questions({ canAnswer: true, decisions: [asked({ stepId: "s1", stepKey: "api" })] });
    server.use(http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: false, maxMessageChars: 1000 })));
    await renderApp("/tasks/t1");
    const main = await opened();
    const talk = await screen.findByRole("region", { name: "Talk with the agent" });
    await within(talk).findByRole("button", { name: "Files" });
    const c = await within(main).findByRole("region", card);
    await expectAccessible(document.body);
    const user = userEvent.setup();
    await user.click(within(c).getByRole("button", { name: "Files" }));
    await waitFor(() => expect(answers).toEqual([{ option: "files" }]));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Files" })).toBeNull());
    expect(within(main).queryByRole("region", card)).toBeNull();
    // The focus stays where the card was, not on the page's body (WCAG 2.4.3).
    expect(main).toContainElement(document.activeElement as HTMLElement);
    await waitFor(() => expect(told()).toHaveLength(1), { timeout: DECISIONS_POLL_MS });
    await new Promise((r) => setTimeout(r, 400));
    expect(told()).toHaveLength(1);
  });

  it("without a right panel the page itself announces the answer", async () => {
    restore = stubViewport(390);
    serve(task("RUNNING"));
    questions({ canAnswer: true, decisions: [asked()] });
    await renderApp("/tasks/t1");
    const main = await opened();
    await userEvent.click(await within(main).findByRole("button", { name: "Files" }));
    await waitFor(() => expect(told()).toHaveLength(1), { timeout: DECISIONS_POLL_MS });
  });

  it("says no step fails without an answer to the planner: the plan discussion goes on", async () => {
    restore = stubViewport(1440);
    serve(task("READY"));
    questions({ canAnswer: true, decisions: [asked()] });
    await renderApp("/tasks/t1");
    const c = await within(await opened()).findByRole("region", card);
    expect(within(c).getByText(/Waits for your answer until .*\. Without one the plan stays as it is\./)).toBeInTheDocument();
    expect(c).not.toHaveTextContent("step fails");
  });

  it("someone who may not answer reads the question and who decides, without buttons", async () => {
    restore = stubViewport(1440);
    serve(task("BLOCKED"));
    questions({ canAnswer: false, decisions: [asked()] });
    await renderApp("/tasks/t1");
    const c = await within(await opened()).findByRole("region", card);
    expect(within(c).getByText("Which store?")).toBeInTheDocument();
    expect(within(c).getByText(/an answer from someone who may work on this task/)).toBeInTheDocument();
    expect(within(c).queryByRole("button")).toBeNull();
  });

  it("a failed load stays on the screen while it is read again, so the page does not jump", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING"));
    let reads = 0;
    server.use(http.get("/api/tasks/t1/decisions", async () => {
      // The first read and its retry fail; the next poll is still on its way when the screen is looked at.
      if (++reads > 2) await new Promise(() => {});
      return apiError(500, "internal");
    }));
    await renderApp("/tasks/t1");
    await opened();
    await screen.findByText("Could not load the agent’s questions.", undefined, { timeout: 15_000 });
    await waitFor(() => expect(reads).toBe(3), { timeout: DECISIONS_POLL_MS * 5 });
    await new Promise((r) => setTimeout(r, 100));
    expect(screen.getByText("Could not load the agent’s questions.")).toBeInTheDocument();
  }, 60_000);

  it("a failed load is one alert with one Retry while the panel is open, and leaves the rest of the page", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING"));
    server.use(
      http.get("/api/tasks/t1/decisions", () => apiError(500, "internal")),
      // The page's other parts answer: the only Retry on the screen is the decisions'.
      http.get("/api/tasks/t1/tracker-actions", () => json({ actions: [] })),
      http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: false, maxMessageChars: 1000 })),
    );
    await renderApp("/tasks/t1");
    const main = await opened();
    await screen.findByText("Could not load the agent’s questions.", undefined, { timeout: 15_000 });
    expect(await within(main).findByRole("region", { name: "What was done" })).toBeInTheDocument();
    expect(screen.getAllByText("Could not load the agent’s questions.")).toHaveLength(1);
    expect(screen.getAllByRole("button", { name: "Try again" })).toHaveLength(1);
    expect(within(main).getByRole("tablist")).toBeInTheDocument();
    // With the panel closed the page says it itself.
    await userEvent.click(screen.getByRole("button", { name: /Right panel/ }));
    expect(await within(main).findByText("Could not load the agent’s questions.")).toBeInTheDocument();
  }, 40_000);

  it("without a right panel a failed load is on the page", async () => {
    restore = stubViewport(390);
    serve(task("VERIFYING"));
    server.use(http.get("/api/tasks/t1/decisions", () => apiError(500, "internal")));
    await renderApp("/tasks/t1");
    expect(await within(await opened()).findByText("Could not load the agent’s questions.", undefined, { timeout: 15_000 })).toBeInTheDocument();
  }, 40_000);
});

// KIN-569 review: what a card keeps when the request closes under the reader, and what the two places share.
describe("decision cards kept and shared (KIN-569)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });
  const card = { name: /The agent asks you to choose|The agent asked you to choose/ };
  const main = async () => {
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    return screen.getByRole("main");
  };
  const words = (c: HTMLElement) => within(c).getByRole("textbox", { name: "Or answer in your own words" });
  const list = (over: Partial<AgentDecision> = {}): AgentDecisions => ({ canAnswer: true, decisions: [asked(over)] });

  it("a card that expires while it is on the screen stays, with the text typed in it", async () => {
    restore = stubViewport(390);
    serve(task("READY"));
    const now = list();
    server.use(http.get("/api/tasks/t1/decisions", () => json(now)));
    await renderApp("/tasks/t1");
    const c = await within(await main()).findByRole("region", card);
    await userEvent.type(words(c), "Keep both");
    now.decisions = [asked({ state: "expired", closedAt: "2026-12-18T10:05:00Z" })];
    await waitFor(() => expect(within(c).getByText("Expired")).toBeInTheDocument(), { timeout: DECISIONS_POLL_MS * 3 });
    expect(c).toBeInTheDocument();
    expect(within(c).getByText("Your text, not sent")).toBeInTheDocument();
    expect(within(c).getByText("Keep both")).toBeInTheDocument();
  }, 40_000);

  it("a cancelled question of the planner says the plan discussion moved on, not that a step waited", async () => {
    restore = stubViewport(390);
    serve(task("READY"));
    const now = list();
    server.use(http.get("/api/tasks/t1/decisions", () => json(now)));
    await renderApp("/tasks/t1");
    const c = await within(await main()).findByRole("region", card);
    now.decisions = [asked({ state: "cancelled", reason: "replaced", closedAt: "2026-12-15T10:06:00Z" })];
    await waitFor(() => expect(within(c).getByText(/Cancelled: the plan discussion no longer waits for this answer\./)).toBeInTheDocument(),
      { timeout: DECISIONS_POLL_MS * 3 });
    expect(c).not.toHaveTextContent("step no longer waits");
  }, 40_000);

  it("closed elsewhere while answering: the card stays and says why", async () => {
    restore = stubViewport(390);
    serve(task("READY"));
    const now = list();
    server.use(
      http.get("/api/tasks/t1/decisions", () => json(now)),
      http.post("/api/tasks/t1/decisions/d1/answer", () => {
        now.decisions = [asked({ state: "answered", answer: "files", answeredBy: "u9", closedAt: "2026-12-15T10:06:00Z" })];
        return json({ error: "decision_closed", message: "closed" }, 409);
      }),
    );
    await renderApp("/tasks/t1");
    const c = await within(await main()).findByRole("region", card);
    await userEvent.type(words(c), "Neither");
    await userEvent.click(within(c).getByRole("button", { name: "Files" }));
    // The answer is followed by reads of the list, the task and the discussion: more than a second on a loaded machine.
    expect(await within(c).findByRole("alert", undefined, { timeout: 15_000 })).toHaveTextContent(/already closed/);
    await waitFor(() => expect(within(c).getByText(/A colleague answered/)).toBeInTheDocument());
    expect(c).toBeInTheDocument(); // the same card all along: it never left while the answer was on its way
    expect(within(c).getByText("Neither")).toBeInTheDocument();
  });

  it("the page and the panel share the draft, the answer on its way and its error", async () => {
    restore = stubViewport(1440);
    serve(task("RUNNING"));
    server.use(
      http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: false, maxMessageChars: 1000 })),
      http.get("/api/tasks/t1/decisions", () => json(list())),
    );
    let posts = 0;
    let fail = () => {};
    const held = new Promise<void>((r) => (fail = r));
    server.use(http.post("/api/tasks/t1/decisions/d1/answer", async () => {
      posts++;
      await held;
      return apiError(500, "internal");
    }));
    await renderApp("/tasks/t1");
    const page = await within(await main()).findByRole("region", card);
    const panel = await within(await screen.findByRole("region", { name: "Talk with the agent" })).findByRole("region", card);
    await userEvent.type(words(page), "Both");
    expect(words(panel)).toHaveValue("Both");
    const user = userEvent.setup();
    await user.click(within(page).getByRole("button", { name: "Files" }));
    const other = within(panel).getByRole("button", { name: "Files" });
    await waitFor(() => expect(other).toHaveAttribute("aria-disabled", "true"));
    await user.click(other);
    expect(posts).toBe(1);
    fail();
    await waitFor(() => expect(other).not.toHaveAttribute("aria-disabled"));
    expect(page.querySelector(".form-alert")?.textContent).toBe(panel.querySelector(".form-alert")?.textContent);
    expect(page.querySelector(".form-alert")).not.toBeNull();
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    expect(words(page)).toHaveValue("Both");
  });

  it("a task that does not work does not wait for the decisions", async () => {
    restore = stubViewport(390);
    serve(task("COMPLETED"));
    server.use(http.get("/api/tasks/t1/decisions", () => new Promise<never>(() => {})));
    await renderApp("/tasks/t1");
    expect(await within(await main()).findByRole("region", { name: "What was done" }, { timeout: 1000 })).toBeInTheDocument();
  });

  it("a slow read holds a working task's page only shortly, and late cards do not move what is in use", async () => {
    restore = stubViewport(390);
    serve(task("RUNNING"));
    let arrive = () => {};
    const slow = new Promise<void>((r) => (arrive = r));
    server.use(http.get("/api/tasks/t1/decisions", async () => {
      await slow;
      return json(list());
    }));
    await renderApp("/tasks/t1");
    const m = await main();
    await within(m).findByRole("region", { name: "What was done" }, { timeout: FIRST_READ_WAIT_MS * 3 });
    expect(within(m).queryByRole("region", card)).toBeNull();
    // The page's heading takes the focus in an effect, which under load can run after the page is already found
    // (KIN-602): the reader's own focus must come after it, or the heading takes it back before the cards arrive.
    await waitFor(() => expect(within(m).getByRole("heading", { level: 1 })).toHaveFocus());
    const used = within(m).getByRole("link", { name: /acme\/api #7/ });
    used.focus();
    // jsdom has no layout: the link stands 300 px lower once a card is above it.
    used.getBoundingClientRect = () => ({ top: m.querySelector(".decision-card") ? 400 : 100 }) as DOMRect;
    let scrolled = 0;
    Object.defineProperty(document.documentElement, "scrollTop", { configurable: true, get: () => scrolled, set: (v: number) => { scrolled = v; } });
    expect(used).toHaveFocus();
    arrive();
    await within(m).findByRole("region", card);
    expect(scrolled).toBe(300);
    Reflect.deleteProperty(document.documentElement, "scrollTop");
  }, 30_000);

  it.each(["desk", "classic"])("with the decision blocker the question stands once on the %s page, its options first", async (shell) => {
    restore = stubViewport(390);
    serve(task("BLOCKED"));
    sessionStorage.setItem("kindevai.shell", shell === "desk" ? "ide" : "classic");
    server.use(
      http.get("/api/tasks/t1/decisions", () => json(list())),
      http.get("/api/blockers", () => json({ blockers: [{ id: "decision/t1", kind: "decision", projectId: "p1", projectName: "Alpha",
        title: "Add billing", taskId: "t1", taskState: "BLOCKED", who: { kind: "owner" }, action: "answer_decision",
        where: { href: "/tasks/t1" }, since: "2026-12-15T10:05:00Z", actionable: true, mine: true, detail: "Which store?" }] })),
    );
    await renderApp("/tasks/t1");
    const m = await main();
    const c = await within(m).findByRole("region", card);
    const status = await within(m).findByText("The agent asked a question");
    expect(within(m).getAllByText("Which store?")).toHaveLength(1);
    expect(Boolean(c.compareDocumentPosition(status) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(shell === "desk");
  });
});
