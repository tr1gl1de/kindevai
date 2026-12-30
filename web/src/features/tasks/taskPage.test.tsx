import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
  Approval, BlockerList, DiscussionMessage, DiscussionThread, Health, Me, Project, PullRequest, Step, TaskDetail,
} from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { openPlanReply } from "../../test/planReply";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";
import { formatTime } from "../../ui/format";
import { devBuild } from "../demo/build";
import { buildTimeline, decidable, taskActions } from "./taskActivity";

vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => false) })); // a production bundle

const member: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };

const step = (over: Partial<Step> = {}): Step => ({
  id: "s1", key: "backend", title: "API", repository: "acme/app", dependsOn: [], state: "RUNNING", fence: 1,
  attempts: [{ number: 1, runnerId: "runner-abcdef-123", fence: 1, state: "RUNNING", startedAt: "2026-11-25T09:10:00Z",
    finishedAt: null, agent: "claude", workStartedAt: "2026-11-25T09:10:05Z", workEndedAt: null, workStatus: "running",
    workMs: 60_000, role: "implementer" }],
  agentTime: { ms: 60_000, status: "running" },
  ...over,
});

const base = (over: Partial<TaskDetail> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add login", youtrackIssue: "KIN-7", state: "CREATED", planRevision: 0,
    createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:00:00Z" },
  revision: null,
  planning: null,
  execution: null,
  canManage: true,
  canMergeWithoutCI: true,
  pullRequests: [],
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
  ...over,
});

const revision = { number: 1, hash: "a".repeat(64), risk: "L2" as const, summary: "Login API and page",
  createdBy: "planner/claude", createdAt: "2026-11-24T10:04:00Z", maxParallel: 1, steps: [], contracts: [], migrations: [],
  tests: [], docs: [] };

const awaiting = (over: Partial<TaskDetail> = {}) =>
  base({ task: { ...base().task, state: "AWAITING_APPROVAL", planRevision: 1 }, revision, ...over });

const approval: Approval = { id: "ap1", projectId: "p1", taskId: "t1", taskTitle: "Add login", planRevision: 1,
  planHash: "a".repeat(64), scope: "execute", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending",
  requestedAt: "2026-11-24T10:05:00Z", decidedAt: null };

const msg = (over: Partial<DiscussionMessage>): DiscussionMessage => ({
  id: "m1", role: "user", author: "u1", planRevision: 1, text: "Use OAuth", status: "ANSWERED",
  createdAt: "2026-11-25T08:00:00Z", updatedAt: "2026-11-25T08:00:00Z", ...over,
});

const thread = (messages: DiscussionMessage[], canWrite = true): DiscussionThread => ({
  messages, canWrite, inFlight: false, used: messages.length, hasSession: true,
  limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 },
});

const pr = (over: Partial<PullRequest> = {}): PullRequest => ({
  repository: "acme/app", branch: "kindevai/t1", headSha: "c".repeat(40), state: "open", number: 7,
  url: "https://github.com/acme/app/pull/7", base: "dev", ci: "failed", merge: "failed", mergeError: "conflict",
  updatedAt: "2026-11-25T11:00:00Z", ...over,
});

function page(d: TaskDetail, opts: { me?: Me; approvals?: Approval[]; messages?: DiscussionMessage[]; demo?: boolean } = {}) {
  server.use(
    http.get("/api/health", () => json<Health>({ status: "ok", version: "test", ...(opts.demo ? { demo: true } : {}) })),
    http.get("/api/auth/me", () => json(opts.me ?? owner)),
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/approvals", () => json(opts.approvals ?? [])),
    http.get("/api/tasks/t1/discussion", () => json(thread(opts.messages ?? [], d.canManage))),
    http.get("/api/tasks/t1/artifacts", () => json({ groups: [], canDelete: false })),
  );
}

/** The task header (the banner of the page's main heading). */
const header = async () => (await screen.findByRole("heading", { level: 1, name: "Add login" })).closest("header") as HTMLElement;

const none: BlockerList = { generatedAt: "2026-11-25T11:00:00Z", blockers: [], summary: { total: 0, mine: 0, byKind: {}, byWho: {} }, truncated: false };
const held = (): BlockerList => ({ ...none, blockers: [{ id: "b1", kind: "ci_failing", projectId: "p1", projectName: "Alpha", title: "Add login",
  taskId: "t1", taskState: "BLOCKED", since: "2026-11-25T10:00:00Z", who: { kind: "role", id: "project_admin" }, action: "resume_ci",
  where: { href: "/tasks/t1#ci" }, detail: "failed checks: test (failure)", impact: 1, actionable: true, mine: true }] });

beforeEach(() => vi.mocked(devBuild).mockReturnValue(false));

describe("task header (KIN-159)", () => {
  describe("a task over several repositories (KIN-327)", () => {
    const api = pr({ repository: "acme/api", number: 7, current: true, ci: "passed", merge: "waiting", mergeError: "waits for the other pull requests of the task: acme/web#8 (CI has not finished)", mergeWaitsForOthers: true });
    const web = pr({ repository: "acme/web", number: 8, current: true, branch: "kindevai/t1-web", url: "https://github.com/acme/web/pull/8", ci: "pending", merge: undefined, mergeError: undefined });
    const task = (pullRequests: PullRequest[]) => base({ task: { ...base().task, state: "BLOCKED", blockReason: "ci", planRevision: 1 }, pullRequests });

    it("says that nothing is merged before all are green, in Russian too", async () => {
      page(task([api, web]));
      const { container } = await renderApp("/tasks/t1#ci", "ru");
      expect(await screen.findByText(/первый — только когда CI прошёл на всех/)).toBeInTheDocument();
      expect(screen.getByText(/Слияние ждёт остальные пул-реквесты задачи/)).toBeInTheDocument();
      expect(container).not.toHaveTextContent("CI has not finished"); // the server's English reason
    });

    it("says what is merged, what is not and what to do after a later merge failed", async () => {
      page(task([{ ...api, merge: "merged", mergeSha: "d".repeat(40), mergeError: undefined, mergeWaitsForOthers: undefined }, { ...web, ci: "passed", merge: "failed", mergeError: "conflict" }]));
      const { container } = await renderApp("/tasks/t1#ci");
      const partly = await screen.findByRole("region", { name: "Only a part is merged: 1 of 2" });
      expect(within(partly).getByText("acme/api#7")).toBeInTheDocument();
      expect(within(partly).getByText("acme/web#8")).toBeInTheDocument();
      expect(partly).toHaveTextContent(/Retry merge.*Merge the pull request on GitHub yourself.*revert the merged pull requests/);
      await expectAccessible(container);
    });

    it("names Resume, not Retry merge, when CI turned red after the first merge", async () => {
      page(task([{ ...api, merge: "merged", mergeWaitsForOthers: undefined }, { ...web, ci: "failed" }]));
      await renderApp("/tasks/t1#ci");
      const partly = await screen.findByRole("region", { name: "Only a part is merged: 1 of 2" });
      expect(partly).toHaveTextContent(/fix CI and choose Resume/);
      expect(partly).not.toHaveTextContent(/Retry merge/);
    });

    it("says nothing of the kind for one repository or an earlier run", async () => {
      page(task([{ ...api, merge: "merged" }, { ...api, number: 9, branch: "b2", merge: "failed", mergeWaitsForOthers: undefined }, { ...web, current: false }]));
      await renderApp("/tasks/t1#ci");
      expect(await screen.findByRole("heading", { name: "Pull requests" })).toBeInTheDocument();
      expect(screen.queryByText(/merged together/)).not.toBeInTheDocument();
      expect(screen.queryByRole("region", { name: /Only a part/ })).not.toBeInTheDocument();
    });
  });

  it("shows the repositories the plan changes with their reasons (KIN-325)", async () => {
    const common = { capabilities: [], dependsOn: [], scope: ["src"], role: "implementer" as const };
    page(base({ task: { ...base().task, state: "AWAITING_APPROVAL", planRevision: 1 }, revision: {
      ...revision,
      steps: [{ ...common, key: "api", title: "Endpoint", repository: "acme/api" }, { ...common, key: "web", title: "Form", repository: "acme/web" }],
      repositories: [{ repository: "acme/api", why: "Checks the password" }, { repository: "acme/web", why: "The login form" }],
    } }));
    await renderApp("/tasks/t1?tab=plan");
    const list = (await screen.findByText("Repositories it changes: 2")).nextElementSibling;
    expect(list).toHaveTextContent("acme/apiChecks the password");
    expect(list).toHaveTextContent("acme/webThe login form");
  });

  it("shows project, YouTrack ID and agent time, and one primary next action: Plan with AI", async () => {
    page(base());
    const { container } = await renderApp("/tasks/t1");
    const h = await header();
    expect(within(h).getByText("Preparing")).toBeInTheDocument(); // state badge
    expect(await within(h).findByText("Alpha")).toBeInTheDocument();
    expect(within(h).getByText("KIN-7")).toBeInTheDocument();
    const primary = within(h).getByRole("button", { name: "Make a plan" });
    expect(primary).toHaveClass("primary");
    expect(h.querySelectorAll(".button.primary")).toHaveLength(1);
    // The developer-only mock planner never shows in a production build outside demo mode.
    expect(screen.queryByRole("button", { name: "Demo" })).toBeNull();
    expect(screen.queryByLabelText("How the run goes")).toBeNull();
    await expectAccessible(container);
  });

  it("offers the mock planner only as a secondary Demo action in demo mode", async () => {
    let scenario: unknown;
    page(base(), { demo: true });
    server.use(http.post("/api/tasks/t1/mock-run", async ({ request }) => {
      scenario = await request.json();
      return json(base({ task: { ...base().task, state: "READY" } }), 202);
    }));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const h = await header();
    const demo = await within(h).findByRole("button", { name: "Demo" });
    expect(demo).not.toHaveClass("primary");
    expect(within(h).getByRole("button", { name: "Make a plan" })).toHaveClass("primary");
    await user.click(demo);
    const dialog = await screen.findByRole("alertdialog", { name: "Simulated run" });
    await user.selectOptions(within(dialog).getByLabelText("How the run goes"), "Flaky step, then a retry");
    await user.click(within(dialog).getByRole("button", { name: "Run the demo" }));
    await expectStatus("Plan created; the task starts when a machine is free.");
    expect(scenario).toEqual({ scenario: "flaky" });
  });

  it("presents the demo in product copy, in Russian too: no mock jargon, no raw scenario values (KIN-184)", async () => {
    const scenarios = ["success", "fail", "flaky", "crash", "hang", "gate", "scope"];
    page(base(), { demo: true });
    await renderApp("/tasks/t1", "ru");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Демо" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Симулированный запуск" });
    const options = within(within(dialog).getByLabelText("Как пройдёт запуск")).getAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual(["Успешный путь", "Шаг с ошибкой", "Нестабильный шаг и повтор",
      "Сбой агента", "Долгий шаг (отмените сами)", "Шаг ждёт разрешения", "Изменения вне границ плана"]);
    expect(options.map((o) => (o as HTMLOptionElement).value)).toEqual(scenarios); // values stay the API's
    expect(dialog.textContent).not.toMatch(/mock|без ИИ|no AI/i);
    for (const sc of scenarios) expect(within(dialog).queryByText(sc)).toBeNull();
  });

  it("names the simulated planner and agent on the timeline instead of mock-planner and mock (KIN-184)", async () => {
    const done = step({ id: "s1", key: "implement", title: "Add login", state: "SUCCEEDED",
      attempts: [{ ...step().attempts[0]!, state: "SUCCEEDED", agent: "mock", finishedAt: "2026-11-25T09:11:00Z" }] });
    page(base({ task: { ...base().task, state: "RUNNING", planRevision: 1 },
      revision: { ...revision, risk: "L1", summary: "Add login", createdBy: "mock-planner",
        steps: [{ key: "implement", title: "Add login", repository: "acme/app", scope: ["demo"], dependsOn: [], capabilities: [], role: "implementer" }] },
      execution: { id: "e1", planRevision: 1, state: "RUNNING", steps: [done] } as TaskDetail["execution"] }), { demo: true });
    const { container } = await renderApp("/tasks/t1", "ru");
    expect(await screen.findByText(/Симулированный планировщик/)).toBeInTheDocument();
    expect((await screen.findAllByText(/Симулированный агент/)).length).toBeGreaterThan(0);
    expect(container.textContent).not.toMatch(/mock/i);
  });

  it("shows Demo in a developer build too", async () => {
    vi.mocked(devBuild).mockReturnValue(true);
    page(base());
    await renderApp("/tasks/t1");
    expect(await within(await header()).findByRole("button", { name: "Demo" })).toBeInTheDocument();
  });

  it("makes Review and approve the next action while the plan waits, with cancel beside it and replan in the menu", async () => {
    let cancelled = false;
    page(awaiting(), { approvals: [approval] });
    server.use(http.post("/api/tasks/t1/cancel", () => {
      cancelled = true;
      return json(awaiting({ task: { ...awaiting().task, state: "CANCELLED" } }));
    }));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const h = await header();
    const approve = await within(h).findByRole("link", { name: "Review and approve" });
    expect(approve).toHaveAttribute("href", "/approvals/ap1");
    expect(approve).toHaveClass("primary");
    await user.click(within(h).getByRole("button", { name: "More actions" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Make a new plan"]);
    await user.keyboard("{Escape}");
    await user.click(within(h).getByRole("button", { name: "Cancel task" })); // KIN-351: the way out is always in view
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel “Add login”?" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel task" }));
    await expectStatus("Task cancelled.");
    expect(cancelled).toBe(true);
  });

  // KIN-188: the header says what the task waits for once, not a status line and then the same thing as a hint.
  it("shows one status sentence while the plan waits for approval", async () => {
    page(awaiting(), { approvals: [approval] });
    await renderApp("/tasks/t1");
    const h = await header();
    expect(await within(h).findByRole("link", { name: "Review and approve" })).toBeInTheDocument();
    expect(within(h).getAllByText(/waits for/)).toHaveLength(1);
    expect(h.querySelector(".task-action-hint")).toBeNull();
  });

  it("shows one line under an empty plan discussion when the viewer cannot write", async () => {
    page(awaiting({ canManage: false, canMergeWithoutCI: false }), { me: member });
    await renderApp("/tasks/t1?tab=plan");
    const panel = await screen.findByRole("region", { name: "Plan discussion" });
    expect(await within(panel).findByText(/task's author, the Owner and project admins can write/)).toBeInTheDocument();
    expect(within(panel).queryByText(/No messages yet/)).not.toBeInTheDocument();
    expect(within(panel).queryByText(/messages used/)).not.toBeInTheDocument();
  });

  it("resumes a task blocked on CI first; retry merge and merge without CI confirm from the menu", async () => {
    let retried = false;
    const blocked = base({ task: { ...base().task, state: "BLOCKED", blockReason: "ci", planRevision: 1 }, revision,
      pullRequests: [pr()] });
    page(blocked);
    server.use(http.post("/api/tasks/t1/retry-merge", () => {
      retried = true;
      return json(blocked);
    }));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const h = await header();
    expect(within(h).getByRole("button", { name: "Resume" })).toHaveClass("primary");
    const prChip = within(h).getByRole("link", { name: /PR #7/ });
    expect(prChip).toHaveAttribute("href", "https://github.com/acme/app/pull/7");
    expect(within(h).getByText("CI failed")).toBeInTheDocument();
    await user.click(within(h).getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Retry merge" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Retry the merge?" });
    await user.click(within(dialog).getByRole("button", { name: "Retry merge" }));
    await expectStatus("Merge retried.");
    expect(retried).toBe(true);
  });

  it("retries a failed task as the next action", async () => {
    page(base({ task: { ...base().task, state: "FAILED", planRevision: 1 }, revision }));
    await renderApp("/tasks/t1");
    expect(within(await header()).getByRole("button", { name: "Retry task" })).toHaveClass("primary");
  });

  // KIN-277: blocked and waiting states say what happened, who acts and what to do, beside the button that does it.
  it.each([
    ["en", "CI failed on the pull request", /^Fix the failing checks/, "Who acts: You", "Open CI status", "Resume"],
    ["ru", "CI не прошёл на пул-реквесте", /^Исправьте проверки/, "Кто действует: Вы", "Открыть статус CI", "Продолжить"],
  ] as const)("explains red CI that waits for the person (%s)", async (lng, what, todo, who, link, button) => {
    page(base({ task: { ...base().task, state: "BLOCKED", blockReason: "ci", planRevision: 1, reason: "raw reason" }, revision,
      pullRequests: [pr({ merge: undefined, mergeError: undefined, ciRound: 3, ciMaxRounds: 3 })] }));
    server.use(http.get("/api/blockers", ({ request }) => json(new URL(request.url).searchParams.get("taskId") === "t1" ? held() : none)));
    const { container } = await renderApp("/tasks/t1", lng);
    const h = (await screen.findByRole("heading", { level: 1, name: "Add login" })).closest("header") as HTMLElement;
    const status = within(h).getByRole("status");
    expect(within(status).getByText(what)).toBeInTheDocument();
    expect(within(status).getByText(todo)).toBeInTheDocument();
    expect(within(status).getByText(who)).toBeInTheDocument();
    expect(within(h).getByText("failed checks: test (failure)")).toBeInTheDocument();
    expect(within(h).getByRole("link", { name: link })).toHaveAttribute("href", "/tasks/t1#ci");
    expect(within(h).getByRole("button", { name: button })).toHaveClass("primary");
    expect(container.querySelectorAll("main .button.primary")).toHaveLength(1);
    await expectAccessible(container);
  });

  it("says when it could not load what the task waits for, instead of showing nothing to do", async () => {
    let fail = true;
    page(awaiting());
    server.use(http.get("/api/approvals", () => (fail ? apiError(500, "internal") : json([approval]))));
    await renderApp("/tasks/t1");
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("What this task waits for could not be loaded");
    fail = false;
    await userEvent.setup().click(screen.getByRole("button", { name: "Try again" }));
    expect(await within(await header()).findByRole("link", { name: "Review and approve" })).toBeInTheDocument();
  });

  it("keeps the approvals on the page when a refresh of them fails (KIN-608)", async () => {
    page(awaiting(), { approvals: [approval] });
    const { client } = await renderApp("/tasks/t1?tab=details");
    const row = { name: /, version \d/ };
    const list = await screen.findByRole("region", { name: "Approvals" });
    expect(await within(list).findByRole("link", row)).toBeInTheDocument();
    server.use(http.get("/api/approvals", () => apiError(500, "internal")));
    await waitFor(() => expect(client.getQueryState(["approvals", "task", "t1"])?.status).toBe("error"), { timeout: 10_000 });
    expect(within(list).getByRole("link", row)).toBeInTheDocument();
  });

  it("leads back to a list that has the task in it", async () => {
    page(base({ task: { ...base().task, state: "COMPLETED", planRevision: 1 }, revision }));
    const { container } = await renderApp("/tasks/t1");
    await header();
    expect(container.querySelector(".breadcrumbs a")).toHaveAttribute("href", "/tasks?projectId=p1&state=all");
  });

  it("says that the agent is fixing red CI by itself, and when it would ask for help", async () => {
    page(base({ task: { ...base().task, state: "VERIFYING", planRevision: 1 }, revision,
      pullRequests: [pr({ merge: undefined, mergeError: undefined, ciRound: 1, ciMaxRounds: 3 })] }));
    await renderApp("/tasks/t1");
    const status = within(await header()).getByRole("status");
    expect(status).toHaveTextContent("CI failed on acme/app #7. The agent is fixing it.");
    expect(status).toHaveTextContent(/Fix round 1 of 3: nothing is needed from you/);
  });

  it("drops a blocker that was read before the task moved on", async () => {
    page(base({ task: { ...base().task, state: "VERIFYING", planRevision: 1 }, revision }));
    server.use(http.get("/api/blockers", () => json(held())));
    await renderApp("/tasks/t1");
    expect(within(await header()).getByRole("status")).toHaveTextContent("The changes are being checked: review, CI and the merge.");
  });

  it("leads a project admin to the request without promising that they decide", async () => {
    page(awaiting(), { me: member, approvals: [approval] });
    await renderApp("/tasks/t1");
    const h = await header();
    expect(await within(h).findByRole("link", { name: "See the request" })).toHaveAttribute("href", "/approvals/ap1");
    expect(within(h).queryByRole("link", { name: "Review and approve" })).toBeNull();
  });

  it("has one main button, also with the reply to the plan open", async () => {
    page(awaiting(), { approvals: [approval], messages: [msg({})] });
    const { container } = await openPlanReply();
    expect(await screen.findByRole("button", { name: "Send" })).not.toHaveClass("primary");
    expect(container.querySelectorAll("main .button.primary")).toHaveLength(1);
  });

  it("has no primary action while the agent works, and says so", async () => {
    page(base({ task: { ...base().task, state: "RUNNING", planRevision: 1 }, revision,
      execution: { id: "e1", planRevision: 1, planHash: "a".repeat(64), state: "RUNNING", createdAt: "2026-11-25T09:00:00Z",
        finishedAt: null, steps: [step()], agentTime: { ms: 60_000, status: "running" } } }));
    await renderApp("/tasks/t1");
    const h = await header();
    expect(within(h).getByText("The agent is working on the plan. This page updates by itself.")).toBeInTheDocument();
    expect(h.querySelector(".button.primary")).toBeNull();
    expect(within(h).getByRole("button", { name: "Cancel task" })).toBeInTheDocument(); // KIN-351: in view, no menu for one action
    expect(within(h).queryByRole("button", { name: "More actions" })).not.toBeInTheDocument();
  });

  const withoutRepository = (me: object, myRole: string) => {
    page(base({ task: { ...base().task, state: "CREATED", planRevision: 0 }, revision: null, execution: null }));
    server.use(
      http.get("/api/auth/me", () => json(me)),
      http.get("/api/projects", () => json([{ ...alpha, myRole }])),
      http.get("/api/projects/:id/repositories", () => json({ repositories: [] })),
    );
  };

  it("offers the Owner the missing repository instead of a plan that can only fail (KIN-351)", async () => {
    withoutRepository(owner, "owner");
    await renderApp("/tasks/t1");
    const h = await header();
    expect(await within(h).findByText(/the project has no repository yet/)).toBeInTheDocument();
    expect(within(h).getByRole("link", { name: "Add a repository" })).toHaveAttribute("href", "/projects/p1/repositories");
    expect(within(h).queryByRole("button", { name: "Make a plan" })).not.toBeInTheDocument();
  });

  it("sends a project admin without a repository to the Owner, who alone may add one (KIN-351)", async () => {
    withoutRepository({ ...owner, role: "user" }, "project_admin");
    await renderApp("/tasks/t1");
    const h = await header();
    expect(await within(h).findByText(/no repository yet\. Ask the Owner/)).toBeInTheDocument();
    expect(within(h).queryByRole("link", { name: "Add a repository" })).not.toBeInTheDocument();
    expect(within(h).queryByRole("button", { name: "Make a plan" })).not.toBeInTheDocument();
  });

  it("folds the scheduler's own words away, and keeps an answer the next step speaks of (KIN-351)", async () => {
    const blocker = { id: "b1", taskId: "t1", projectId: "p1", projectName: "Alpha", title: "Add login", since: "2026-11-25T09:00:00Z", impact: 1, actionable: true, mine: true, who: { kind: "owner" } };
    const heldBy = (b: object) => {
      page(base({ task: { ...base().task, state: "BLOCKED" } }));
      server.use(http.get("/api/blockers", () => json({ blockers: [{ ...blocker, ...b }], summary: { total: 1, mine: 1 } })));
    };
    heldBy({ kind: "no_runner", action: "add_runner", where: { href: "/runners" }, detail: "waiting for a runner: none" });
    const first = await renderApp("/tasks/t1", "ru");
    const words = await screen.findByText("waiting for a runner: none");
    expect(words.closest("details")).not.toHaveAttribute("open");
    expect(words.closest("[lang]")).toHaveAttribute("lang", "en");
    expect(screen.getByText("Технические подробности")).toBeInTheDocument();
    first.unmount();

    heldBy({ kind: "merge_failed", action: "retry_merge", where: { href: "/tasks/t1#ci" }, detail: "dev has conflicting changes" });
    await renderApp("/tasks/t1");
    // KIN-583: what happened and what to do are words; GitHub's sentence is folded.
    expect((await screen.findByText("dev has conflicting changes")).closest("details")).not.toHaveAttribute("open");
    expect(screen.getByRole("link", { name: "Open the task's pull request" })).toHaveAttribute("href", "/tasks/t1#ci");
  });

  // KIN-164: a state change is announced politely by one status line that stays in place (a live region inserted
  // with its text is not announced); the live log lines are not.
  it("announces a state change in the header's status line, the same region before and after", async () => {
    page(base());
    const { client } = await renderApp("/tasks/t1");
    const h = await header();
    const status = within(h).getByRole("status");
    expect(status).toHaveTextContent("Work has not started yet.");
    server.use(http.get("/api/tasks/t1", () => json(base({ task: { ...base().task, state: "BLOCKED", blockReason: "runner" } }))));
    await client.invalidateQueries();
    await waitFor(() => expect(status).toHaveTextContent("Waiting for a machine"));
    expect(within(h).getByRole("status")).toBe(status);
  });

  it("shows members no actions and the plan discussion read-only, with the reason", async () => {
    page(awaiting({ canManage: false, canMergeWithoutCI: false }), { me: member, messages: [msg({})] });
    await renderApp("/tasks/t1?tab=plan");
    const h = await header();
    expect(within(h).queryByRole("button")).toBeNull();
    expect(await screen.findByText(/task's author, the Owner and project admins can write/)).toBeInTheDocument();
  });

  // KIN-384
  it("lets a member work on their own task, without a way to approve it", async () => {
    page(awaiting({ canManage: false, canWork: true, canMergeWithoutCI: false, startedBy: "ivan" }), { me: member });
    await renderApp("/tasks/t1");
    const h = await header();
    expect(within(h).getByRole("button", { name: /cancel/i })).toBeInTheDocument();
    expect(within(h).queryByRole("link", { name: /approve|request/i })).toBeNull();
    // KIN-684: who started it is among the details, not in the header.
    expect(within(h).queryByText("ivan")).toBeNull();
    await userEvent.click(screen.getByRole("tab", { name: "Details" }));
    expect(await screen.findByText("ivan")).toBeInTheDocument();
  });

  it.each([
    ["member_starts_off", /the Owner has not allowed it to members yet/],
    ["not_your_task", /The task's author, the Owner or a project admin can start/],
  ] as const)("says who can start a task that the member cannot (%s)", async (whyNot, words) => {
    page(base({ canManage: false, canWork: false, whyNot, canMergeWithoutCI: false, task: { ...base().task, state: "CREATED" } }), { me: member });
    await renderApp("/tasks/t1");
    const h = await header();
    expect(within(h).getByText(words)).toBeInTheDocument();
    expect(within(h).queryByRole("button")).toBeNull();
  });

  it("is translated to Russian", async () => {
    page(awaiting(), { approvals: [approval], messages: [msg({})] });
    const { container } = await renderApp("/tasks/t1", "ru");
    const h = (await screen.findByRole("heading", { level: 1, name: "Add login" })).closest("header") as HTMLElement;
    expect(await within(h).findByRole("link", { name: "Проверить и одобрить" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Ход работы" })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByRole("heading", { level: 2, name: "Ход работы" })).toBeInTheDocument();
    await expectAccessible(container);
  });
});

describe("task timeline (KIN-159)", () => {
  it("shows chat, revisions, approvals and attempts in time order, grouped by day, with relative times", async () => {
    const d = awaiting({
      task: { ...awaiting().task, state: "RUNNING" },
      execution: { id: "e1", planRevision: 1, planHash: "a".repeat(64), state: "RUNNING", createdAt: "2026-11-25T09:00:00Z",
        finishedAt: null, steps: [step()], agentTime: { ms: 60_000, status: "running" } },
      pullRequests: [pr({ ci: "passed", merge: "merged", mergeError: undefined })],
    });
    page(d, {
      approvals: [{ ...approval, state: "approved", approver: "max", decidedAt: "2026-11-25T08:30:00Z" }],
      messages: [msg({}), msg({ id: "m2", role: "assistant", author: "planner/claude", text: "Done, see revision 1.",
        createdAt: "2026-11-25T08:05:00Z" })],
    });
    const { container } = await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Task activity" });
    await within(log).findByText("Use OAuth");
    const items = within(log).getAllByRole("listitem").map((li) => li.dataset.kind);
    expect(items).toEqual(["day", "created", "revision", "approval", "day", "message", "message", "approval", "attempt", "pr"]);
    const days = within(log).getAllByRole("heading", { level: 3 }).map((h) => h.textContent);
    expect(days).toHaveLength(2);
    const created = within(log).getAllByRole("listitem").find((li) => li.dataset.kind === "created") as HTMLElement;
    const time = created.querySelector("time") as HTMLTimeElement;
    expect(time).toHaveAttribute("dateTime", "2026-11-24T10:00:00Z");
    expect(time.title).toMatch(/2026/);
    // KIN-186: under its day header an item shows the clock time only, never the date again.
    expect(time.textContent).toBe(formatTime("2026-11-24T10:00:00Z", "en"));
    expect(within(log).getByRole("link", { name: "Plan version 1" })).toHaveAttribute("href", "/tasks/t1/plan/revisions/1");
    expect(within(log).getByText("Approved by max")).toBeInTheDocument();

    // The attempt shows its live state; its log is collapsed until opened, then shown as monospace text.
    const attempt = within(log).getAllByRole("listitem").find((li) => li.dataset.kind === "attempt") as HTMLElement;
    expect(within(attempt).getByText("Running")).toBeInTheDocument();
    expect(within(attempt).queryByRole("region", { name: /log/i })).toBeNull();
    const logToggle = attempt.querySelector("summary") as HTMLElement;
    expect(logToggle).toHaveTextContent(/^API · attempt 1 · Claude Code\s*Running$/); // no running time in the live region
    expect(logToggle.closest("details")).not.toHaveAttribute("open");
    server.use(
      http.get("/api/tasks/t1/steps/s1/attempts/1/events", () => json({ events: [{ seq: 1, kind: "workspace.preparing", at: "2026-11-25T09:10:06Z", reason: "fetching" }], next: 1, more: false })),
      http.get("/api/tasks/t1/steps/s1/attempts/1/workspace", () => json({ prepared: null, changes: null })),
    );
    // KIN-186: the disclosure is the details' own summary, so it is in the tab order and the browser toggles it with
    // Enter and Space (jsdom does not synthesise that activation; the smoke run checks it in Chromium).
    expect(logToggle.parentElement?.firstElementChild).toBe(logToggle);
    expect(attempt.querySelectorAll("details")).toHaveLength(1); // KIN-277: one line to open, the log and the workspace inside
    logToggle.focus();
    expect(logToggle).toHaveFocus();
    await user.click(logToggle);
    await waitFor(() => expect(attempt.querySelector("pre.log")?.textContent).toMatch(/▸/));
    // KIN-371: among its actions, what the agent thinks: folded, and apart from what the live region announces.
    const thinking = within(attempt).getByText("Thinking");
    expect(within(attempt).getByRole("button", { name: /Thinking/ })).toHaveAttribute("aria-expanded", "false");
    expect(thinking.closest("[aria-live]")).toHaveAttribute("aria-live", "off");

    const prItem = within(log).getAllByRole("listitem").find((li) => li.dataset.kind === "pr") as HTMLElement;
    expect(within(prItem).getByRole("link", { name: "#7" })).toBeInTheDocument();
    expect(within(prItem).getByText("Merged")).toBeInTheDocument();

    // KIN-684: the timeline is read here, written in the task's one chat.
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.getByRole("link", { name: "Write in the task chat" })).toHaveAttribute("href", "/tasks/t1#chat");
    await expectAccessible(container);
  });

  it("keeps the plan, steps and details in their own tabs (selectable from the URL)", async () => {
    page(awaiting());
    await renderApp("/tasks/t1?tab=plan");
    expect(await screen.findByRole("tab", { name: "Plan" })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByText("Login API and page")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("tab", { name: "Details" }));
    expect(await screen.findByText("Calendar duration")).toBeInTheDocument();
  });

  it("lands on the pull requests and their CI from a blocker's #ci link (KIN-247)", async () => {
    page(base({ pullRequests: [pr()] }));
    await renderApp("/tasks/t1#ci");
    const heading = await screen.findByRole("heading", { name: "Pull requests" });
    await waitFor(() => expect(heading).toHaveFocus());
    expect(heading.closest("section")).toHaveAttribute("id", "ci");
    expect(screen.getByRole("tab", { name: "Steps" })).toHaveAttribute("aria-selected", "true");
    // Choosing another tab leaves the link behind.
    await userEvent.setup().click(screen.getByRole("tab", { name: "Plan" }));
    expect(screen.getByRole("tab", { name: "Plan" })).toHaveAttribute("aria-selected", "true");
  });

  it("opens the task's chat from a #chat link (KIN-435)", async () => {
    page(awaiting(), { messages: [msg({}), msg({ id: "m2", text: "And Google", createdAt: "2026-11-25T08:10:00Z" })] });
    await renderApp("/tasks/t1?tab=plan#chat"); // whatever tab the address names
    const log = await screen.findByRole("log", { name: "Everything said and done about the task" }, { timeout: 15_000 });
    expect(within(log).getByText("And Google")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Task chat" })).toHaveAttribute("aria-selected", "true");
    await waitFor(() => expect(screen.getByRole("region", { name: "Task chat" })).toHaveFocus());
  });

  it("the chat's link to a plan that waits leads to its approval (#decide), one place on the page", async () => {
    page(awaiting(), { messages: [] });
    server.use(http.get("/api/approvals", () => json([approval])));
    const { container } = await renderApp("/tasks/t1#decide");
    const link = await screen.findByRole("link", { name: "Review and approve" });
    await waitFor(() => expect(link).toHaveFocus());
    expect(container.querySelectorAll("#decide")).toHaveLength(1);
  });

  it.each(["#ask-%E0%A4%A", "#decide%"])("a broken address (%s) leaves the page as it is", async (hash) => {
    page(awaiting(), { messages: [] });
    await renderApp(`/tasks/t1${hash}`);
    expect(await screen.findByRole("heading", { level: 1, name: "Add login" })).toBeInTheDocument();
  });

  it("shows no merge card once the merge was decided elsewhere", async () => {
    let state: TaskDetail["task"]["state"] = "VERIFYING";
    page(awaiting(), { messages: [] });
    server.use(
      http.get("/api/tasks/t1", () => json(awaiting({ task: { ...awaiting().task, state } }))),
      http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000, review: { approvalId: "ap9", canDecide: false, pulls: [], decided: false, summary: "", hash: "h" } })),
    );
    const { client, container } = await renderApp("/tasks/t1");
    await waitFor(() => expect(container.querySelector("#decide")).not.toBeNull());
    state = "COMPLETED";
    await act(() => client.invalidateQueries({ queryKey: ["tasks"] }));
    await waitFor(() => expect(container.querySelector("#decide")).toBeNull());
  });
});

describe("taskActions", () => {
  it("picks one primary and puts the rest in the menu", () => {
    expect(taskActions(base(), [])).toEqual({ primary: "planAI", more: ["cancel"] });
    expect(taskActions(awaiting(), [approval])).toMatchObject({ primary: "approve", more: ["replanAI", "cancel"] });
    // KIN-277: a merge requested with the plan is no next step before verification; a refused merge with green CI is.
    const merge: Approval = { ...approval, id: "ap2", scope: "integrate_dev" };
    expect(decidable(awaiting(), [merge, approval])?.id).toBe("ap1");
    expect(taskActions(awaiting(), [merge]).primary).toBeUndefined();
    expect(taskActions(awaiting({ task: { ...awaiting().task, state: "VERIFYING" } }), [merge]).primary).toBe("approve");
    const refused = (ci: PullRequest["ci"]) => base({ task: { ...base().task, state: "BLOCKED", blockReason: "ci", planRevision: 1 }, revision,
      pullRequests: [pr({ ci })] });
    expect(taskActions(refused("passed"), [])).toEqual({ primary: "retryMerge", more: ["resumeCI", "cancel"] });
    expect(taskActions(refused("failed"), [])).toEqual({ primary: "resumeCI", more: ["retryMerge", "cancel"] });
    expect(taskActions(base({ canManage: false }), [])).toEqual({ more: [] });
    expect(taskActions(base({ task: { ...base().task, state: "COMPLETED" } }), [])).toEqual({ more: [] });
  });
});

describe("buildTimeline", () => {
  it("orders events by time and keeps equal times in a stable order", () => {
    const events = buildTimeline(awaiting(), [approval], []);
    expect(events.map((e) => e.kind)).toEqual(["created", "revision", "approval"]);
  });
});

// KIN-202: the timeline names deciders, roles and CLIs in words — never the raw "policy", "publish" or "planner/claude".
describe("timeline labels (KIN-202)", () => {
  const published = () => awaiting({
    task: { ...awaiting().task, state: "RUNNING" },
    planning: { id: "pl1", state: "SUCCEEDED", stepId: "ps1", attempt: 1, used: 1, maxAttempts: 3, agent: "claude",
      hasSession: false, notBefore: null, revision: 1, issueText: false, articles: [], createdAt: "2026-11-24T10:01:00Z",
      updatedAt: "2026-11-24T10:04:00Z" },
    execution: { id: "e1", planRevision: 1, planHash: "a".repeat(64), state: "RUNNING", createdAt: "2026-11-25T09:00:00Z",
      finishedAt: null, agentTime: { ms: 0, status: "none" },
      steps: [step({ attempts: [{ number: 3, runnerId: "r1", fence: 3, state: "SUCCEEDED", startedAt: "2026-11-25T09:10:00Z",
        finishedAt: "2026-11-25T09:11:00Z", agent: "publish", workStartedAt: null, workEndedAt: null, workStatus: "none",
        workMs: 0, role: "publisher", round: 0 }] })] },
  });
  const policyApproval: Approval = { ...approval, state: "approved", approver: "policy", decidedAt: "2026-11-25T08:30:00Z" };

  it.each([
    ["en", "Approved by the risk policy", "Planner (Claude Code)", "Claude Code", /attempt 3 · publisher$/],
    ["ru", "Одобрено политикой риска", "Планировщик (Claude Code)", "Claude Code", /попытка 3 · публикация$/],
  ] as const)("reads as words in %s", async (lng, approved, author, cli, attempt) => {
    page(published(), { approvals: [policyApproval] });
    await renderApp("/tasks/t1", lng);
    const log = await screen.findByRole("log");
    expect(await within(log).findByText(approved)).toBeInTheDocument();
    expect(within(log).getByText(`· ${author}`)).toBeInTheDocument();
    expect(within(log).getByText(`· ${cli}`)).toBeInTheDocument();
    const item = within(log).getAllByRole("listitem").find((li) => li.dataset.kind === "attempt") as HTMLElement;
    expect(item.querySelector("summary")?.textContent?.replace(/\s*(Succeeded|Успешно)\s*$/, "").trim()).toMatch(attempt);
    expect(log).not.toHaveTextContent(/by policy|Одобрил policy|planner\/|· publish\b|· claude\b/);
  });
});
