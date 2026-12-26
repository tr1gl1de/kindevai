// KIN-392: the left panel's list of what goes on, variant B's groups.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentQueues, Alert, Approval, Project, QueueItem } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp, renderWithI18n } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import { Icon } from "../../ui/Icon";
import { inboxIcon } from "../../ui/icons";
import { FIRST_READ_WAIT_MS } from "../../ui/useCappedWait";

vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-12-15T10:00:00Z" };
const beta: Project = { ...alpha, id: "p2", slug: "beta", name: "Beta" };
const plan: Approval = {
  id: "a1", projectId: "p1", projectName: "Alpha", taskId: "t1", taskTitle: "Add billing tables", planRevision: 2, planHash: "2".repeat(64),
  scope: "execute", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: "2026-12-15T10:00:00Z", decidedAt: null,
};
const item = (q: Partial<QueueItem> & Pick<QueueItem, "id" | "taskId" | "taskTitle">): QueueItem => ({
  kind: "step", projectId: "p2", status: "queued", position: 0, eligibleRunners: [], since: "2026-12-15T10:00:00Z", elapsedMs: 0, eta: null, ...q,
}) as QueueItem;
const queues = (over: Partial<AgentQueues> = {}): AgentQueues => ({
  generatedAt: "2026-12-15T10:00:00Z", paused: false, runners: [], agents: [], truncated: false,
  running: [item({ id: "q1", taskId: "t2", taskTitle: "Apple Pay", status: "running", stepTitle: "Button" }),
    item({ id: "q2", taskId: "t2", taskTitle: "Apple Pay", status: "running", stepTitle: "Server" })],
  queue: [item({ id: "q3", taskId: "t3", taskTitle: "Retry captures", position: 1 })],
  ...over,
});

const offline: Alert = {
  id: "A1", kind: "runner_unreachable", severity: "warning", subject: "r1", details: { runnerId: "r1" }, state: "OPEN", occurrences: 1,
  firstSeenAt: "2026-12-15T10:00:00Z", lastSeenAt: "2026-12-15T10:20:00Z", ackedAt: null, closedAt: null, canManage: true,
  names: { r1: "build-01" },
};

function serve(q: AgentQueues | null = queues(), alerts: Alert[] = []) {
  sessionStorage.setItem("kindevai.shell", "ide");
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([alpha, beta])),
    http.get("/api/approvals", () => json([plan])),
    http.get("/api/agent-queues", () => (q ? json(q) : apiError(500, "internal"))),
    http.get("/api/alerts", () => json(alerts)),
  );
}

const panel = () => screen.findByRole("complementary", { name: "Projects and tasks" });

describe("work list (KIN-392)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  it("groups what needs you, what agents do and what comes next, one row per task", async () => {
    restore = stubViewport(1440);
    serve();
    const { container } = await renderApp("/");
    const p = await panel();
    const needs = await within(p).findByRole("region", { name: /Waiting for you/ });
    const decision = await within(needs).findByRole("link", { name: /Decision.*Add billing tables.*Alpha/ });
    expect(decision).toHaveAttribute("href", "/tasks/t1");
    const working = within(p).getByRole("region", { name: /Agents at work/ });
    await waitFor(() => expect(within(working).getAllByRole("link")).toHaveLength(1));
    expect(within(working).getByRole("link", { name: /Apple Pay.*Button/ })).toHaveAttribute("href", "/tasks/t2");
    expect(within(p).getByRole("region", { name: /Next in the queue/ })).toHaveTextContent("No. 1 in the queue");
    await expectAccessible(container);
  });

  it("draws the groups and the filter together, once each of their first answers is in: none moves the others (KIN-604)", async () => {
    restore = stubViewport(1440);
    serve();
    let answer: () => void = () => {};
    const held = new Promise<void>((r) => (answer = r));
    server.use(http.get("/api/agent-queues", async () => {
      await held;
      return json(queues());
    }));
    await renderApp("/");
    const p = await panel();
    await waitFor(() => expect(p.querySelector(".wb-worklist [aria-busy=true]")).not.toBeNull());
    await new Promise((r) => setTimeout(r, 100)); // the other answers are in by now
    expect(within(p).queryByRole("region", { name: /Waiting for you/ })).toBeNull();
    expect(within(p).queryByRole("combobox", { name: "Project" })).toBeNull();
    answer();
    expect(await within(p).findByRole("region", { name: /Waiting for you/ })).toHaveTextContent("Add billing tables");
    expect(within(p).getByRole("region", { name: /Agents at work/ })).toHaveTextContent("Apple Pay");
    expect(within(p).getByRole("combobox", { name: "Project" })).toBeInTheDocument();
  });

  it("does not let one source that hangs hide the list: after a short wait each group shows as it comes (KIN-604)", async () => {
    restore = stubViewport(1440);
    serve();
    server.use(http.get("/api/agent-queues", () => new Promise<never>(() => {})));
    await renderApp("/");
    const needs = await within(await panel()).findByRole("region", { name: /Waiting for you/ }, { timeout: FIRST_READ_WAIT_MS * 4 });
    expect(needs).toHaveTextContent("Add billing tables");
    const working = within(await panel()).getByRole("region", { name: /Agents at work/ });
    expect(working.querySelector(".skeleton")).not.toBeNull();
  });

  it("a step that waits for the person's answer to the agent stands under Needs you, not in the queue (KIN-481)", async () => {
    restore = stubViewport(1440);
    serve(queues({ queue: [item({ id: "q4", taskId: "t4", taskTitle: "Move invoices", status: "waiting", waitReason: "decision", canWork: true }),
      item({ id: "q3", taskId: "t3", taskTitle: "Retry captures", position: 1 })] }));
    await renderApp("/");
    const p = await panel();
    const needs = await within(p).findByRole("region", { name: /Waiting for you/ });
    const row = await within(needs).findByRole("link", { name: /Decision.*Move invoices.*Waiting for your answer/ });
    expect(row).toHaveAttribute("href", "/tasks/t4");
    expect(within(p).getByRole("region", { name: /Next in the queue/ })).not.toHaveTextContent("Move invoices");
  });

  it("a task whose agent asked a question is one row under Needs you, about the question, not a machine (KIN-568)", async () => {
    restore = stubViewport(1440);
    serve(queues({ queue: [item({ id: "q4", taskId: "t4", taskTitle: "Move invoices", status: "waiting", waitReason: "decision", canWork: true })] }));
    server.use(http.get("/api/blockers", () => json({ generatedAt: "2026-12-15T10:00:00Z", truncated: false,
      summary: { total: 1, mine: 1, byKind: { decision: 1 }, byWho: { owner: 1 } },
      blockers: [{ id: "decision/t4", kind: "decision", projectId: "p2", projectName: "Beta", title: "Move invoices", taskId: "t4",
        since: "2026-12-15T10:00:00Z", who: { kind: "owner" }, action: "answer_decision", where: { href: "/tasks/t4" },
        detail: "Which database?", impact: 1, actionable: true, mine: true }] })));
    await renderApp("/");
    const p = await panel();
    const needs = await within(p).findByRole("region", { name: /Waiting for you/ });
    const row = await within(needs).findByRole("link", { name: /Decision.*Move invoices.*Beta.*Waiting for your answer/ });
    expect(row).toHaveAttribute("href", "/tasks/t4");
    expect(within(needs).getAllByRole("link", { name: /Move invoices/ })).toHaveLength(1);
    expect(needs).not.toHaveTextContent(/Blocked|machine/);
  });

  it("marks a tab like the task's badge: what the person can lift waits for them, the rest only waits (KIN-590)", async () => {
    restore = stubViewport(1440);
    localStorage.setItem(`kindevai.workbench.tabs.${owner.id}`, JSON.stringify([{ id: "t4", title: "Mine to lift" }, { id: "t5", title: "Theirs" }]));
    serve();
    const holds = (id: string, actionable: boolean) => ({ id, kind: "runner_offline", projectId: "p2", projectName: "Beta", title: id, taskId: id, taskState: "BLOCKED",
      since: "2026-12-15T10:00:00Z", who: { kind: "owner" }, action: "open_runner", where: { href: `/tasks/${id}` }, impact: 1, actionable, mine: true });
    server.use(http.get("/api/blockers", () => json({ generatedAt: "2026-12-15T10:00:00Z", truncated: false,
      summary: { total: 2, mine: 2, byKind: {}, byWho: {} }, blockers: [holds("t4", true), holds("t5", false)] })));
    await renderApp("/");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    const mine = await within(tabs).findByRole("link", { name: /^waiting for you\W+Mine to lift$/ });
    const theirs = within(tabs).getByRole("link", { name: /^waiting\W+Theirs$/ });
    const { container } = await renderWithI18n(<Icon of={inboxIcon} size={14} />);
    const sign = container.querySelector("svg")!.innerHTML;
    expect(mine.querySelector(".wb-tab-mark")!.innerHTML).toBe(sign);
    expect(theirs.querySelector(".wb-tab-mark")!.innerHTML).not.toBe(sign);
  });

  // KIN-591: the queue carries every question of the projects one sees; "Waiting for you" takes only those one may answer.
  const question = item({ id: "q4", taskId: "t4", taskTitle: "Move invoices", status: "waiting", waitReason: "decision" });
  const blocker = { id: "decision/t4", kind: "decision", projectId: "p2", projectName: "Beta", title: "Move invoices", taskId: "t4",
    since: "2026-12-15T10:00:00Z", who: { kind: "task_worker" }, action: "answer_decision", where: { href: "/tasks/t4" },
    impact: 1, actionable: true, mine: true };
  it.each([
    ["the Owner", owner, true],
    ["a member who may answer", { ...owner, id: "u2", login: "alice", role: "user" as const }, true],
    ["a member who may not answer", { ...owner, id: "u2", login: "alice", role: "user" as const }, false],
  ])("shows the agent's question to %s in one place (KIN-591)", async (_who, me, may) => {
    restore = stubViewport(1440);
    serve(queues({ queue: [{ ...question, canWork: may }] }));
    server.use(
      http.get("/api/auth/me", () => json(me)),
      http.get("/api/blockers", () => json({ generatedAt: "2026-12-15T10:00:00Z", truncated: false,
        summary: { total: 1, mine: may ? 1 : 0, byKind: { decision: 1 }, byWho: { task_worker: 1 } }, blockers: may ? [blocker] : [] })),
    );
    await renderApp("/");
    const p = await panel();
    const needs = await within(p).findByRole("region", { name: /Waiting for you/ });
    const next = within(p).getByRole("region", { name: /Next in the queue/ });
    const [there, elsewhere] = may ? [needs, next] : [next, needs];
    await within(there).findByRole("link", { name: /Move invoices/ });
    expect(within(there).getAllByRole("link", { name: /Move invoices/ })).toHaveLength(1);
    expect(within(elsewhere).queryByRole("link", { name: /Move invoices/ })).toBeNull();
    expect(needs.textContent.includes("Waiting for your answer")).toBe(may);
  });

  it("keeps a question one may answer under Needs you while the blockers cannot be read (KIN-591)", async () => {
    restore = stubViewport(1440);
    serve(queues({ queue: [{ ...question, canWork: true }] }));
    server.use(http.get("/api/blockers", () => apiError(500, "internal")));
    await renderApp("/");
    const needs = await within(await panel()).findByRole("region", { name: /Waiting for you/ });
    expect(await within(needs).findByRole("link", { name: /Move invoices.*Waiting for your answer/ })).toBeInTheDocument();
  });

  it("filters by project and remembers it", async () => {
    restore = stubViewport(1440);
    serve();
    await renderApp("/");
    const p = await panel();
    await within(p).findByRole("link", { name: /Add billing tables/ });
    await userEvent.selectOptions(await within(p).findByRole("combobox", { name: "Project" }), "Beta");
    expect(within(p).queryByRole("link", { name: /Add billing tables/ })).toBeNull();
    expect(within(p).getByRole("link", { name: /Apple Pay/ })).toBeInTheDocument();
    expect(localStorage.getItem(`kindevai.workbench.project.${owner.id}`)).toBe('"p2"');
  });

  it("says where a part failed and keeps the rest", async () => {
    restore = stubViewport(1440);
    serve(null);
    await renderApp("/");
    const p = await panel();
    await within(p).findByRole("link", { name: /Add billing tables/ });
    const working = within(p).getByRole("region", { name: /Agents at work/ });
    expect(await within(working).findByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("switches to the projects view and back", async () => {
    restore = stubViewport(1440);
    serve(queues({ running: [], queue: [] }));
    await renderApp("/");
    const p = await panel();
    expect(await within(p).findByText("No agent works now.")).toBeInTheDocument();
    // KIN-567: a radio group (Segmented), not two buttons; the choice is remembered per person.
    const view = within(within(p).getByRole("group", { name: "Show in the panel" }));
    expect(view.getByRole("radio", { name: "What goes on" })).toBeChecked();
    await userEvent.click(view.getByRole("radio", { name: "Projects" }));
    expect(await within(p).findByRole("tree", { name: "Projects and tasks" })).toBeInTheDocument();
    expect(view.getByRole("radio", { name: "Projects" })).toBeChecked();
    expect(JSON.parse(localStorage.getItem(`kindevai.workbench.leftView.${owner.id}`) ?? "null")).toBe("projects");
    await userEvent.click(view.getByRole("radio", { name: "What goes on" }));
    expect(await within(p).findByText("No agent works now.")).toBeInTheDocument();
  });

  it("keeps platform failures under a project filter, names them, and ignores a project that is gone", async () => {
    restore = stubViewport(1440);
    serve(queues(), [offline]);
    localStorage.setItem(`kindevai.workbench.project.${owner.id}`, JSON.stringify("gone"));
    await renderApp("/");
    const p = await panel();
    // The stale project filters nothing.
    expect(await within(p).findByRole("link", { name: /Add billing tables/ })).toBeInTheDocument();
    await userEvent.selectOptions(await within(p).findByRole("combobox", { name: "Project" }), "Beta");
    const failure = await within(p).findByRole("link", { name: /Failure.*build-01/ });
    expect(failure).toHaveAttribute("href", "/alerts");
  });

  it("shows eight rows a group and leads to the rest", async () => {
    restore = stubViewport(1440);
    const many = Array.from({ length: 11 }, (_, i) => item({ id: `q${i}`, taskId: `t${i + 10}`, taskTitle: `Task ${i}`, position: i + 1 }));
    serve(queues({ queue: many }));
    await renderApp("/");
    const next = await within(await panel()).findByRole("region", { name: /Next in the queue/ });
    await waitFor(() => expect(within(next).getAllByRole("listitem")).toHaveLength(8));
    expect(within(next).getByRole("link", { name: "And 3 more" })).toHaveAttribute("href", "/queues");
  });
});
