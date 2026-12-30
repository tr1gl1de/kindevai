// KIN-684 (docs/design/calm-ui.md): the task list and the classic task page, calm. One task has one place to write to the
// agent, its chat: the activity leads there, a reply on the plan opens on demand.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { DiscussionThread, TaskDetail, TaskList, TaskListItem } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

const at = "2026-11-24T10:00:00Z";
const project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at };
const item = (over: Partial<TaskListItem> = {}): TaskListItem => ({
  id: "t1", projectId: "p1", title: "Add login", state: "CREATED", planRevision: 0, createdAt: at, updatedAt: at,
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false }, ...over,
});

describe("criterion 4: the task list", () => {
  const list = (tasks: TaskListItem[], total: TaskList["total"]) => server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/tasks", () => json<TaskList>({ tasks, total })),
  );

  it("shows five columns: the plan and the calendar are on the task's page", async () => {
    list([item()], { ms: 0, status: "none" });
    const { container } = await renderApp("/tasks");
    await screen.findByRole("link", { name: "Add login" });
    expect(screen.getAllByRole("columnheader").map((h) => h.textContent?.replace(/Sortable|, .*$/gi, "").trim()))
      .toEqual([expect.stringMatching(/^Task/), expect.stringMatching(/^Project/), expect.stringMatching(/^State/), expect.stringMatching(/^Agent time/), expect.stringMatching(/^Created/)]);
    await expectAccessible(container);
  });

  it.each([["en", "No agent work"], ["ru", "Без работы агента"]] as const)("draws a dash where no agent worked, with a name for a screen reader (%s)", async (lang, name) => {
    list([item()], { ms: 0, status: "none" });
    await renderApp("/tasks", lang);
    const row = (await screen.findByRole("link", { name: "Add login" })).closest("tr") as HTMLElement;
    expect(within(row).getByText("—")).toHaveAttribute("aria-hidden", "true");
    expect(within(row).getByText(name)).toHaveClass("visually-hidden");
  });

  it("keeps the filters and the time they add up to in one row, and no time where none was spent", async () => {
    list([item({ time: { agentMs: 60_000, agentStatus: "complete", calendarMs: 0, running: false, started: true } })], { ms: 60_000, status: "complete" });
    const { unmount } = await renderApp("/tasks");
    const total = await screen.findByRole("region", { name: "Agent time for this filter" });
    expect(total.parentElement).toContainElement(screen.getByRole("form", { name: "Filter tasks" }));
    unmount();
    list([item()], { ms: 0, status: "none" });
    await renderApp("/tasks");
    await screen.findByRole("link", { name: "Add login" });
    expect(screen.queryByRole("region", { name: "Agent time for this filter" })).toBeNull();
  });
});

describe("one place to write to the agent on the classic task page", () => {
  const detail: TaskDetail = {
    task: { id: "t1", projectId: "p1", title: "Add login", youtrackIssue: "KIN-7", state: "AWAITING_APPROVAL", planRevision: 1, createdAt: at, updatedAt: at },
    revision: { number: 1, hash: "a".repeat(64), risk: "L2", summary: "Login API and page", createdBy: "planner/claude", createdAt: at, maxParallel: 1,
      steps: [], contracts: [], migrations: [], tests: [], docs: [] },
    planning: null, execution: null, canManage: true, canWork: true, canMergeWithoutCI: true, startedBy: "ivan",
    pullRequests: [], time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
  };
  const page = (thread: Partial<DiscussionThread> = {}, d: TaskDetail = detail) => server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/artifacts", () => json({ groups: [], canDelete: false })),
    http.get("/api/tasks/t1/discussion", () => json({ messages: [], canWrite: true, inFlight: false, used: 0, hasSession: true,
      limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 }, ...thread })),
  );
  const fields = () => document.querySelectorAll("main form.composer");

  it("the activity has no field of its own: it leads to the task's chat", async () => {
    page();
    const { container } = await renderApp("/tasks/t1");
    const to = await screen.findByRole("link", { name: "Write in the task chat" });
    expect(fields()).toHaveLength(0);
    await expectAccessible(container);
    await userEvent.click(to);
    expect(screen.getByRole("tab", { name: "Task chat" })).toHaveAttribute("aria-selected", "true");
    await waitFor(() => expect(fields()).toHaveLength(1), { timeout: 15_000 });
    // Past the whole history, straight to the field.
    await waitFor(() => expect(document.querySelector("main form.composer textarea")).toHaveFocus());
  });

  it("who may not write is led to the chat itself, not to a field", async () => {
    page({ canWrite: false }, { ...detail, canManage: false, canWork: false });
    await renderApp("/tasks/t1");
    await userEvent.click(await screen.findByRole("link", { name: "Open the task chat" }));
    await waitFor(() => expect(screen.getByRole("region", { name: "Task chat" })).toHaveFocus(), { timeout: 15_000 });
  });

  it("the plan is answered on demand, what the answer changes is said before", async () => {
    page();
    const { container } = await renderApp("/tasks/t1?tab=plan");
    const region = await screen.findByRole("region", { name: "Plan discussion" });
    const reply = await within(region).findByRole("button", { name: "Reply to the plan" });
    expect(fields()).toHaveLength(0);
    expect(within(region).getByText("A changed plan needs approval again.")).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.click(reply);
    expect(within(region).getByRole("textbox", { name: "Message to the agent" })).toHaveFocus();
    expect(within(region).getAllByText("A changed plan needs approval again.")).toHaveLength(1);
  });

  it("keeps the field open while an answer is on its way, so that it can be stopped", async () => {
    page({ inFlight: true, messages: [{ id: "m1", role: "user", author: owner.id, planRevision: 1, text: "Why?", status: "DELIVERED", createdAt: at, updatedAt: at }] });
    await renderApp("/tasks/t1?tab=plan");
    const region = await screen.findByRole("region", { name: "Plan discussion" });
    expect(await within(region).findByRole("button", { name: "Stop" })).toBeInTheDocument();
  });

  it("who may not write reads why, without a button", async () => {
    page({ canWrite: false }, { ...detail, canManage: false, canWork: false });
    await renderApp("/tasks/t1?tab=plan");
    const region = await screen.findByRole("region", { name: "Plan discussion" });
    expect(await within(region).findByText(/can write/)).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Reply to the plan" })).toBeNull();
  });

  it("shows the pull request as a muted link among at most three facts, a failure in words", async () => {
    page({}, { ...detail, time: { ...detail.time, agentMs: 60_000, agentStatus: "complete" },
      pullRequests: [{ repository: "acme/app", branch: "b", headSha: "c", state: "open", number: 7, url: "https://github.com/acme/app/pull/7", base: "dev", ci: "failed", updatedAt: at }] });
    await renderApp("/tasks/t1");
    const header = (await screen.findByRole("heading", { level: 1, name: "Add login" })).closest("header") as HTMLElement;
    const facts = within(header).getByRole("list", { name: "Task facts" });
    expect(within(facts).getAllByRole("listitem")).toHaveLength(4);
    expect(within(facts).getByRole("link", { name: /PR #7/ })).toBeInTheDocument();
    expect(within(facts).getByText("CI failed")).not.toHaveClass("badge");
    expect(facts.querySelectorAll(".badge")).toHaveLength(1);
  });
});
