// KIN-563: the task page: a compact header, the tabs right under it, one feed of steps, each fact once.
import { readFileSync } from "node:fs";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Approval, Blocker, ReviewCardData, Step, TaskDetail } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";


vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const at = "2026-12-15T10:00:00Z";
const step: Step = {
  id: "s1", key: "api", title: "Billing API", repository: "acme/api", dependsOn: [], state: "SUCCEEDED", fence: 1,
  agentTime: { ms: 1000, status: "complete" }, report: "Bills are stored and can be listed.",
  attempts: [{ number: 1, runnerId: "r1", fence: 1, state: "SUCCEEDED", startedAt: at, finishedAt: at, workStartedAt: at, workEndedAt: at, workMs: 1000, workStatus: "complete" }],
  review: { phase: "publish", round: 0, maxRounds: 2,
    handoff: { attempt: 1, summary: "handoff words", docs: [], openQuestions: [], files: ["internal/billing/bill.go"], filesTotal: 1,
      testStatus: "passed", tests: { command: "go test ./...", exitCode: 0, timedOut: false, durationMs: 10, output: "ok" } },
    verdict: { attempt: 1, round: 0, verdict: "approve", summary: "LGTM", findings: [] } },
} as Step;
const task = (state: TaskDetail["task"]["state"], more: Partial<TaskDetail> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add billing", state, planRevision: 2, createdAt: at, updatedAt: at },
  revision: { number: 2, hash: "2".repeat(64), risk: "L2", summary: "Billing tables and API", maxParallel: 1, contracts: [], migrations: [], tests: [], docs: [],
    repositories: [], createdBy: "planner", createdAt: at, steps: [{ key: "api", title: "Billing API", repository: "acme/api", role: "implementer", scope: [], dependsOn: [], capabilities: [], reads: [] }] },
  planning: null, canManage: true, canWork: true, canMergeWithoutCI: false,
  execution: { id: "e1", planRevision: 2, planHash: "2".repeat(64), state: "SUCCEEDED", createdAt: at, finishedAt: null, steps: [step], agentTime: { ms: 1000, status: "complete" }, summary: "" },
  pullRequests: [{ repository: "acme/api", branch: "feature/t1--s1", headSha: "h", state: "open", number: 7, url: "https://github.com/acme/api/pull/7", current: true, ci: "passed", updatedAt: at }],
  time: { agentMs: 1000, agentStatus: "complete", calendarMs: 0, running: false, started: true },
  ...more,
}) as TaskDetail;

const mergeApproval = { id: "m1", projectId: "p1", projectName: "Alpha", taskId: "t1", taskTitle: "Add billing", planRevision: 2, planHash: "2".repeat(64),
  scope: "integrate_dev", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: at, decidedAt: null } as Approval;
const card: ReviewCardData = {
  approvalId: "m1", fingerprint: "f", ci: "passed", canDecide: true, reworkRound: 0, reworkLimit: 2,
  pulls: [{ repository: "acme/api", number: 7, url: "https://github.com/acme/api/pull/7", base: "dev", ci: "passed", filesTotal: 1, files: ["internal/billing/bill.go"] }],
  reviewer: { verdict: "approve", findings: 0, summary: "LGTM" },
} as ReviewCardData;

function serve(d: TaskDetail, approvals: Approval[] = [], review?: ReviewCardData) {
  sessionStorage.setItem("kindevai.shell", "ide");
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/approvals", () => json(approvals)),
    http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: true, maxMessageChars: 1000 })),
    http.get("/api/projects/p1", () => json({ id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at, members: [] })),
    http.get("/api/tasks/t1/tracker-actions", () => json({ actions: [] })),
    http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000, review })),
    http.get("/api/projects", () => json([{ id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at }])),
  );
}
const open = async (path = "/tasks/t1", lang: "en" | "ru" = "en") => {
  const r = await renderApp(path, lang);
  await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
  const main = screen.getByRole("main");
  await within(main).findByRole("tablist", {}, { timeout: 15_000 });
  return { ...r, main };
};

describe("task page (KIN-563)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  it("keeps the secondary actions in the menu and the tabs right under the header", async () => {
    restore = stubViewport(1440);
    serve(task("RUNNING"));
    const { main, container } = await open();
    expect(within(main).queryByRole("button", { name: "Cancel task" })).toBeNull();
    await userEvent.click(within(main).getByRole("button", { name: "More actions" }));
    expect(await screen.findByRole("menuitem", { name: "Cancel task" })).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    expect(within(main).getAllByRole("tab").map((x) => x.textContent)).toEqual(["Steps", "About the task", "Ask the agent"]);
    expect(within(main).getByRole("tab", { name: "Steps" })).toHaveAttribute("aria-selected", "true");
    await expectAccessible(container);
  });

  it("has one feed: the report, the tests and the verdict at the step, attempts and logs folded, no plan or checks blocks", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING"));
    const { main } = await open();
    const feed = await within(main).findByRole("region", { name: "Steps" });
    expect(within(feed).getByText("Bills are stored and can be listed.")).toBeInTheDocument();
    expect(within(feed).getByText("Passed")).toBeInTheDocument();
    expect(within(feed).getByText("Approved")).toBeInTheDocument();
    expect(within(feed).getByText("How it was done").closest("details")).not.toHaveAttribute("open");
    for (const name of ["Plan", "Checks", "What was done"]) expect(within(main).queryByRole("region", { name })).toBeNull();
    expect(main).not.toHaveTextContent("go test");
    await userEvent.click(within(feed).getByText("How it was done"));
    expect(await within(feed).findByRole("list", { name: /api/ })).toBeInTheDocument();
  });

  it("says the pull request, its CI and the verdict once while the merge waits", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING"), [mergeApproval], card);
    const { main } = await open("/tasks/t1", "ru");
    await within(main).findByRole("region", { name: "Пул-реквест ждёт вашей проверки" });
    await within(main).findByRole("region", { name: "Шаги" });
    expect(within(main).getAllByRole("link", { name: /7/ })).toHaveLength(1);
    expect(main).not.toHaveTextContent("№");
    expect(within(main).queryByRole("region", { name: "Пул-реквесты" })).toBeNull();
    expect(within(main).getAllByText(/CI прош/)).toHaveLength(1);
    expect(within(main).queryByText("Одобрено")).toBeNull();
    expect(within(main).getAllByText(/bill\.go/)).toHaveLength(1);
  });

  it("?tab=about opens the request and the details, ?tab=steps the feed", async () => {
    restore = stubViewport(1440);
    serve(task("COMPLETED", { description: "Please add billing." }));
    const { main } = await open("/tasks/t1?tab=about");
    expect(within(main).getByRole("tab", { name: "About the task" })).toHaveAttribute("aria-selected", "true");
    expect(await within(main).findByText("Please add billing.")).toBeInTheDocument();
  });

  it("a task with no plan opens on what it was asked to do", async () => {
    restore = stubViewport(1440);
    serve(task("CREATED", { revision: undefined, execution: undefined, pullRequests: [], description: "Please add billing." } as Partial<TaskDetail>));
    const { main } = await open();
    expect(within(main).getByRole("tab", { name: "About the task" })).toHaveAttribute("aria-selected", "true");
  });

  it("says above the tabs that the Owner is asked because a member started the task (KIN-570)", async () => {
    restore = stubViewport(1440);
    serve(task("AWAITING_APPROVAL"));
    server.use(http.get("/api/tasks/t1/autonomy", () => json({ inForce: { start: false, merge: false }, actions: [], askMe: false, canEdit: true,
      memberHeld: true, member: { by: "ivan" } })));
    const { main } = await open();
    const line = await within(main).findByText(/The member ivan started this task/);
    expect(line.compareDocumentPosition(within(main).getByRole("tablist")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(main).getAllByText(/The member ivan/)).toHaveLength(1);
  });

  it("on a phone the same tabs stand under the header, without the chat one", async () => {
    restore = stubViewport(390);
    serve(task("RUNNING"));
    const { main } = await open();
    expect(within(main).getAllByRole("tab").map((x) => x.textContent)).toEqual(["Steps", "About the task"]);
  });

  it("scrolls as a document in print and in a window 440 px tall", () => {
    const css: string = readFileSync("src/features/workbench/workbench.css", "utf8");
    const block = css.slice(css.indexOf("@media print, (min-width: 1024px) and (max-height: 479.98px)"));
    expect(block).toMatch(/\.workbench \{[^}]*height: auto;[^}]*overflow: visible/);
    expect(block).toMatch(/\.wb-main[^{]*\{[^}]*overflow: visible/);
  });
});

// Review fixes: the header's actions keep their state while the button and the menu change place, nothing is said
// twice and nothing gets lost.
describe("task page (KIN-563 review)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  /** The task as the server has it now; polling (refetch) picks up a change. */
  function live(first: TaskDetail, blockers: () => Blocker[] = () => []) {
    restore = stubViewport(1440);
    const state = { d: first };
    serve(first);
    server.use(
      http.get("/api/tasks/t1", () => json(state.d)),
      http.get("/api/blockers", () => json({ blockers: blockers(), generatedAt: at })),
    );
    return state;
  }
  const poll = (client: { refetchQueries: (f?: { type: "active" }) => Promise<void> }) => act(() => client.refetchQueries({ type: "active" }));
  const running = () => task("RUNNING", { execution: { ...task("RUNNING").execution!, state: "RUNNING" } });
  const paused = () => task("RUNNING", { task: { ...running().task, paused: true } });
  const blocked = () => task("BLOCKED", { task: { ...running().task, state: "BLOCKED", blockReason: "ci" } });
  const menu = async (main: HTMLElement, item: string) => {
    await userEvent.click(within(main).getByRole("button", { name: "More actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: item }));
  };

  it("tells that the task was paused although the button takes the menu's place, and keeps the focus on the page", async () => {
    const state = live(running());
    server.use(http.post("/api/tasks/t1/pause", async () => {
      state.d = paused();
      return json(state.d);
    }));
    const { main } = await open();
    await menu(main, "Pause");
    await within(main).findByRole("button", { name: "Resume" });
    await expectStatus("paused");
    await waitFor(() => expect(main.contains(document.activeElement)).toBe(true));
  });

  it("keeps the typed message to the agent when the task becomes blocked meanwhile", async () => {
    const state = live(running());
    const { main, client } = await open();
    await menu(main, "Interrupt");
    await userEvent.type(within(await screen.findByRole("alertdialog")).getByRole("textbox"), "use the old endpoint");
    state.d = blocked();
    await poll(client);
    await within(main).findByRole("button", { name: "Resume" });
    expect(within(screen.getByRole("alertdialog")).getByRole("textbox")).toHaveValue("use the old endpoint");
    await userEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Do not interrupt" }));
    await waitFor(() => expect(main.contains(document.activeElement)).toBe(true));
  });

  it("keeps the cancel confirmation open when the task becomes blocked meanwhile", async () => {
    const state = live(running());
    const { main, client } = await open();
    await menu(main, "Cancel task");
    await screen.findByRole("alertdialog", { name: /Cancel/ });
    state.d = blocked();
    await poll(client);
    await within(main).findByRole("button", { name: "Resume" });
    expect(screen.getByRole("alertdialog", { name: /Cancel/ })).toBeInTheDocument();
  });

  it("shows a refused action under the title, not beside it", async () => {
    live(running());
    server.use(http.post("/api/tasks/t1/pause", () => apiError(409, "conflict")));
    const { main } = await open();
    await menu(main, "Pause");
    const alert = await within(main).findByRole("alert");
    expect(alert.closest(".task-title-row")).toBeNull();
    expect(alert.closest(".desk-head")).not.toBeNull();
  });

  it("does not send a second pause while the first is on its way", async () => {
    live(running());
    server.use(http.post("/api/tasks/t1/pause", () => new Promise<never>(() => {})));
    const { main } = await open();
    await menu(main, "Pause");
    await userEvent.click(within(main).getByRole("button", { name: "More actions" }));
    expect(await screen.findByRole("menuitem", { name: "Pause" })).toHaveAttribute("aria-disabled", "true");
  });

  it("does not switch the open tab when the task changes under it", async () => {
    const state = live(task("CREATED", { revision: undefined, execution: undefined, pullRequests: [] } as Partial<TaskDetail>));
    const { main, client } = await open();
    state.d = running();
    await poll(client);
    expect(within(main).getByRole("tab", { name: "About the task" })).toHaveAttribute("aria-selected", "true");
  });

  it("says the refused merge of one repository when the red CI of the other stands above", async () => {
    const pr = task("BLOCKED").pullRequests![0]!;
    const d = task("BLOCKED", {
      task: { ...blocked().task },
      pullRequests: [{ ...pr, ci: "failed" }, { ...pr, repository: "acme/web", branch: "feature/t1--s2", number: 9, url: "https://github.com/acme/web/pull/9", merge: "failed", mergeCause: "review_required" }],
    });
    const blocker = (kind: Blocker["kind"]) => ({ id: kind, taskId: "t1", taskState: "BLOCKED", projectId: "p1", kind, who: { kind: "task_worker" }, actionable: true, since: at, where: { href: "/tasks/t1" } }) as unknown as Blocker;
    live(d, () => [blocker("ci_failing"), blocker("merge_failed")]);
    const { main } = await open();
    const prs = await within(main).findByRole("region", { name: "Pull requests" });
    expect(within(prs).getByRole("link", { name: /acme\/web/ })).toHaveAttribute("href", "https://github.com/acme/web/pull/9");
    expect(within(prs).getByText("Merge refused")).toBeInTheDocument();
  });

  it("keeps each step's verdict when the merge card covers more than one step", async () => {
    restore = stubViewport(1440);
    const two = [step, { ...step, id: "s2", key: "web", title: "Billing page" }];
    const pr = task("VERIFYING").pullRequests![0]!;
    const d = task("VERIFYING", {
      execution: { ...task("VERIFYING").execution!, steps: two },
      pullRequests: [pr, { ...pr, branch: "feature/t1--s2", number: 8, url: "https://github.com/acme/api/pull/8" }],
    });
    serve(d, [mergeApproval], { ...card, pulls: [card.pulls[0]!, { ...card.pulls[0]!, number: 8, url: "https://github.com/acme/api/pull/8" }] });
    const { main } = await open();
    const feed = await within(main).findByRole("region", { name: "Steps" });
    expect(within(feed).getAllByText("Approved")).toHaveLength(2);
  });

  it("says why a step failed once, folded", async () => {
    const why = "exit status 1: boom";
    const failed = { ...step, state: "FAILED", reason: why, report: "", review: undefined,
      attempts: [{ ...step.attempts[0]!, state: "FAILED", error: why }] } as Step;
    const d = task("FAILED", { execution: { ...task("FAILED").execution!, state: "FAILED", steps: [failed], reason: why } as TaskDetail["execution"] });
    live(d);
    const { main } = await open();
    await within(main).findByRole("region", { name: "Steps" });
    const said = within(main).getAllByText(why);
    expect(said).toHaveLength(1);
    expect(said[0]!.closest("details.technical-details")).not.toBeNull();
    expect(said[0]!.closest("details.technical-details")).not.toHaveAttribute("open");
  });

  it("skips no heading level in an opened step", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING"));
    const { main, container } = await open();
    const feed = await within(main).findByRole("region", { name: "Steps" });
    await userEvent.click(within(feed).getByText("How it was done"));
    await userEvent.click(await within(feed).findByText("Handoff and remarks"));
    await within(feed).findByRole("heading", { name: "Implementation and review" });
    const levels = within(feed).getAllByRole("heading").map((h) => Number(h.tagName.slice(1)));
    levels.forEach((l, i) => expect(l - (levels[i - 1] ?? 1)).toBeLessThanOrEqual(1));
    await expectAccessible(container);
  });
});
