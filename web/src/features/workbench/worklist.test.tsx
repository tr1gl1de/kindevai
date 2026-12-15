// KIN-392: the left panel's list of what goes on, variant B's groups.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentQueues, Approval, Project, QueueItem } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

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

function serve(q: AgentQueues | null = queues()) {
  localStorage.setItem("kindevai.shell", "ide");
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([alpha, beta])),
    http.get("/api/approvals", () => json([plan])),
    http.get("/api/agent-queues", () => (q ? json(q) : apiError(500, "internal"))),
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
    const needs = await within(p).findByRole("region", { name: /Needs you/ });
    const decision = await within(needs).findByRole("link", { name: /Decision.*Add billing tables.*Alpha/ });
    expect(decision).toHaveAttribute("href", "/tasks/t1");
    const working = within(p).getByRole("region", { name: /Agents at work/ });
    await waitFor(() => expect(within(working).getAllByRole("link")).toHaveLength(1));
    expect(within(working).getByRole("link", { name: /Apple Pay.*Button/ })).toHaveAttribute("href", "/tasks/t2");
    expect(within(p).getByRole("region", { name: /Next in the queue/ })).toHaveTextContent("No. 1 in the queue");
    await expectAccessible(container);
  });

  it("filters by project and remembers it", async () => {
    restore = stubViewport(1440);
    serve();
    await renderApp("/");
    const p = await panel();
    await within(p).findByRole("link", { name: /Add billing tables/ });
    await userEvent.selectOptions(within(p).getByRole("combobox", { name: "Project" }), "Beta");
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
    await userEvent.click(within(p).getByRole("button", { name: "Projects" }));
    expect(await within(p).findByRole("tree", { name: "Projects and tasks" })).toBeInTheDocument();
    expect(within(p).getByRole("button", { name: "Projects" })).toHaveAttribute("aria-pressed", "true");
  });
});
