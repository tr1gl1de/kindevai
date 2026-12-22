// KIN-583: on the task page Merge and Rework stand in one place, and a failure says what happened, what was tried and
// what to do.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import type { Approval, Blocker, ReviewCardData, TaskDetail } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

const at = "2026-12-22T10:00:00Z";
const H = "2".repeat(64);
const merge: Approval = {
  id: "a5", projectId: "p1", projectName: "Alpha", taskId: "t1", taskTitle: "Add billing", planRevision: 1, planHash: H,
  scope: "integrate_dev", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: at, decidedAt: null,
};
const card = (over: Partial<ReviewCardData> = {}): ReviewCardData => ({
  approvalId: "a5", fingerprint: "fp1", planRevision: 1, planHash: H, risk: "L2", canDecide: true, ci: "passed",
  pulls: [{ repository: "acme/api", branch: "feature/x", base: "dev", number: 7, url: "https://github.com/acme/api/pull/7",
    files: ["a.go"], filesTotal: 1, ci: "passed", merged: false }],
  reviewer: { verdict: "approve", summary: "Fine.", findings: 0 }, reworkRound: 0, reworkLimit: 3, ...over,
});
const task = (state: TaskDetail["task"]["state"], over: Partial<TaskDetail> = {}, more: Partial<TaskDetail["task"]> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add billing", state, planRevision: 1, createdAt: at, updatedAt: at, ...more },
  revision: null, planning: null, execution: null, canManage: true, canWork: true, pullRequests: [],
  time: { agentMs: 0, agentStatus: "complete", calendarMs: 0, running: false, started: true }, ...over,
}) as TaskDetail;

function serve(d: TaskDetail, { approvals = [] as Approval[], review = null as ReviewCardData | null, blockers = [] as Blocker[] } = {}) {
  sessionStorage.setItem("kindevai.shell", "ide");
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/approvals", () => json(approvals)),
    http.get("/api/blockers", () => json({ blockers, total: blockers.length, truncated: false })),
    http.get("/api/tasks/t1/chat", () => json({ review, messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 })),
    http.get("/api/projects", () => json([{ id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at }])),
  );
}
const open = async (path = "/tasks/t1") => {
  const out = await renderApp(path);
  await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
  return { ...out, main: screen.getByRole("main") };
};
const title = "Pull request ready for your review";

let restore = () => {};
afterEach(() => {
  restore();
  localStorage.clear();
});

describe("the merge decision on the task page (KIN-583)", () => {
  it("is the review card with Merge and Rework, once, on the chat tab too", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING"), { approvals: [merge], review: card() });
    const { main, container } = await open("/tasks/t1?tab=chat");
    const region = await within(main).findByRole("region", { name: title });
    expect(within(region).getByRole("button", { name: "Merge into dev" })).toBeInTheDocument();
    expect(within(region).getByRole("button", { name: "Rework" })).toBeInTheDocument();
    await within(main).findByRole("textbox", { name: "Your question to the agent" }, { timeout: 15_000 });
    expect(within(main).getAllByRole("button", { name: "Merge into dev" })).toHaveLength(1);
    expect(within(main).queryByRole("link", { name: "Review and decide" })).toBeNull();
    // The chat's own send button aside, the page offers one primary action.
    expect([...main.querySelectorAll(".button.primary")].filter((b) => !b.closest("form"))).toHaveLength(1);
    expect(region.closest(".card")).toBeNull();
    await expectAccessible(container);
  });

  it("merges with the revision and fingerprint shown, and a stale refusal is explained", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING"), { approvals: [merge], review: card() });
    const sent: unknown[] = [];
    server.use(http.post("/api/approvals/a5/approve", async ({ request }) => {
      sent.push(await request.json());
      return apiError(409, "stale_revision");
    }));
    const { main } = await open();
    await userEvent.click(await within(main).findByRole("button", { name: "Merge into dev" }));
    expect(await within(main).findByRole("alert")).toHaveTextContent("changed while you were looking");
    expect(sent).toEqual([{ comment: "", planRevision: 1, planHash: H, reviewed: "fp1" }]);
  });

  it("falls back to the link to the request when the server has no card for it", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING"), { approvals: [merge], review: null });
    const { main } = await open();
    expect(await within(main).findByRole("link", { name: "Review and decide" })).toBeInTheDocument();
    expect(within(main).queryByRole("button", { name: "Merge into dev" })).toBeNull();
  });

  it("tells a member who decides", async () => {
    restore = stubViewport(1440);
    serve(task("VERIFYING", { canManage: false, canWork: false }), { review: card({ canDecide: false, approvalId: "", fingerprint: "", planHash: "" }) });
    const { main } = await open();
    const region = await within(main).findByRole("region", { name: title });
    expect(within(region).getByText(/Only the Owner merges/)).toBeInTheDocument();
    expect(within(region).queryByRole("button")).toBeNull();
  });
});

const blocked = (over: Partial<Blocker> = {}): Blocker => ({
  id: "b1", kind: "merge_failed", projectId: "p1", projectName: "Alpha", title: "Add billing", taskId: "t1", since: at,
  who: { kind: "owner" }, action: "retry_merge", where: { href: "/tasks/t1#ci" }, detail: "Pull Request is not mergeable",
  impact: 1, actionable: true, mine: true, ...over,
});
const failedSteps = { id: "e1", state: "FAILED", steps: [{ id: "s1", key: "a", title: "A", state: "FAILED", reason: "exit status 2", dependsOn: [], attempts: [
  { number: 1, state: "FAILED", startedAt: at }, { number: 2, state: "FAILED", startedAt: at }] }] } as unknown as TaskDetail["execution"];

describe("why a task stands still (KIN-583)", () => {
  it("says what happened, what was tried and what to do, with the original text folded and one primary button", async () => {
    restore = stubViewport(1440);
    serve(task("BLOCKED", { pullRequests: [{ repository: "acme/api", branch: "b", headSha: "h", state: "open", number: 7, ci: "passed", merge: "failed", current: true, updatedAt: at }] }, { blockReason: "ci" }),
      { blockers: [blocked()] });
    const { main, container } = await open();
    expect(await within(main).findByText("GitHub refused the merge")).toBeInTheDocument();
    expect(within(main).getByText("What was tried")).toBeInTheDocument();
    expect(within(main).getByText("What to do")).toBeInTheDocument();
    const details = within(main).getByText("Technical details").closest("details")!;
    expect(details).not.toHaveAttribute("open");
    expect(details).toHaveTextContent("Pull Request is not mergeable");
    expect(main.querySelectorAll(".button.primary")).toHaveLength(1);
    expect(main.querySelector(".button.primary")).toHaveTextContent("Retry merge");
    expect(main.querySelector(".failure .card")).toBeNull();
    expect(main.querySelector(".failure")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("counts the attempts of a failed task and offers Retry", async () => {
    restore = stubViewport(1440);
    serve(task("FAILED", { execution: failedSteps }, { reason: "the agent gave up" }),
      { blockers: [blocked({ kind: "failed", action: "retry_task", detail: "the agent gave up", where: { href: "/tasks/t1" } })] });
    const { main } = await open();
    expect(await within(main).findByText("The agent's work failed")).toBeInTheDocument();
    expect(within(main).getByText("Agent attempts: 2")).toBeInTheDocument();
    expect(main.querySelector(".button.primary")).toHaveTextContent("Retry task");
  });

  it("says so when the cause is not known, and keeps the text in the details", async () => {
    restore = stubViewport(1440);
    serve(task("FAILED", {}, { reason: "<img src=x> weird" }));
    const { main } = await open();
    expect(await within(main).findByText("Cause not determined")).toBeInTheDocument();
    expect(within(main).getByText("Technical details").closest("details")).toHaveTextContent("<img src=x> weird");
    expect(main.querySelector("img[src=x]")).toBeNull();
    expect(within(main).getByText("The agent has not run anything yet.")).toBeInTheDocument();
  });

  it("names who decides to a participant who cannot", async () => {
    restore = stubViewport(1440);
    serve(task("BLOCKED", { canManage: false, canWork: false }, { blockReason: "ci" }),
      { blockers: [blocked({ actionable: false, mine: false })] });
    const { main } = await open();
    await within(main).findByText("GitHub refused the merge");
    await waitFor(() => expect(main).toHaveTextContent("Who acts: The Owner"));
    expect(within(main).queryByRole("button", { name: "Retry merge" })).toBeNull();
  });
});
