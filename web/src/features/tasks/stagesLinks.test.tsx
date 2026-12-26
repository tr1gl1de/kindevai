// KIN-690: where a task is and what it is linked with, on the task page and in the task list (ui/StageTrack,
// ui/RelationTree, ui/RelationCount).
import { screen, waitFor, within } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { IssueDetail, TaskDetail, TaskList, TaskListItem, TaskState, YouTrackIssuePage } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

const at = "2026-12-26T10:00:00Z";
const project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at };

const detail = (state: TaskState, task: Partial<TaskDetail["task"]> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add billing", state, planRevision: 0, createdAt: at, updatedAt: at, ...task },
  revision: null, planning: null, execution: null, canManage: true, canWork: true, pullRequests: [],
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
});
const local = { issue: { provider: "local" as const, key: "PAY-3" } };
const card = (links: IssueDetail["links"]) => ({ id: "i3", key: "PAY-3", projectId: "p1", title: "Billing", links }) as IssueDetail;
const linked: IssueDetail["links"] = [
  { kind: "blocked_by", issue: { id: "i1", key: "PAY-1", title: "Schema", done: false } },
  { kind: "parent", issue: { id: "i4", key: "PAY-4", title: "Invoices", done: true } },
];

function serve(d: TaskDetail, shell: "ide" | "classic" = "ide") {
  sessionStorage.setItem("kindevai.shell", shell);
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: true, maxMessageChars: 1000 })),
    http.get("/api/tasks/t1/tracker-actions", () => json({ actions: [] })),
    http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 })),
    http.get("/api/tasks/t1/artifacts", () => json({ groups: [], canDelete: false })),
  );
}
const header = async (lang: "en" | "ru" = "en") => {
  const r = await renderApp("/tasks/t1", lang);
  await screen.findByRole("tablist", {}, { timeout: 15_000 }); // past the skeleton, which has the title too
  const h1 = screen.getByRole("heading", { level: 1, name: "Add billing" });
  return { ...r, header: h1.closest("header") as HTMLElement };
};

describe.each(["ide", "classic"] as const)("criterion 1: the stages under the title (%s)", (shell) => {
  it.each([["en", "Stages", "Work"], ["ru", "Этапы", "Работа"]] as const)("marks where the task is (%s)", async (lang, label, stage) => {
    serve(detail("RUNNING"), shell);
    const { header: head, container } = await header(lang);
    const track = within(head).getByRole("list", { name: label });
    expect(within(track).getAllByRole("listitem")).toHaveLength(5);
    expect(track.querySelector("[aria-current=step]")).toHaveTextContent(stage);
    await expectAccessible(container);
  });

  it.each(["FAILED", "CANCELLED"] as const)("invents no place for a %s task", async (state) => {
    serve(detail(state), shell);
    const { header: head } = await header();
    expect(within(head).queryByRole("list", { name: "Stages" })).toBeNull();
  });
});

describe.each(["ide", "classic"] as const)("criterion 2: the links of the task's card (%s)", (shell) => {
  it("shows a local card among its neighbours, after what happens now", async () => {
    serve(detail("RUNNING", local), shell);
    server.use(http.get("/api/issues/PAY-3", () => json(card(linked))));
    const { header: head, container } = await header();
    const tree = await within(head).findByRole("list", { name: "Links of PAY-3" });
    expect(within(tree).getByRole("link", { name: /PAY-1 Schema/ })).toHaveAttribute("href", "/issues/PAY-1");
    expect(within(within(tree).getByRole("list", { name: "Blocked by" })).getByText(/Schema/)).toBeInTheDocument();
    expect(within(within(tree).getByRole("list", { name: "Subtasks" })).getByText(/Invoices/)).toBeInTheDocument();
    expect(within(head).getByRole("region", { name: "Links" })).toContainElement(tree);
    expect(head.querySelector(".task-now")!.compareDocumentPosition(tree) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await expectAccessible(container);
  });

  it("shows a YouTrack issue's links from its one read", async () => {
    serve(detail("RUNNING", { issue: { provider: "youtrack", key: "KIN-7" } }), shell);
    const page: YouTrackIssuePage = {
      status: {} as YouTrackIssuePage["status"], href: "https://yt.example.com/issue/KIN-7", readAt: at, loading: false,
      issue: { id: "KIN-7", summary: "Billing", state: "Open", priority: "Normal", tags: [], updatedAt: at, resolved: false },
      detail: { description: "", descriptionCut: false, createdAt: at, comments: [], olderComments: false, attachments: [],
        links: [{ kind: "blocks", relation: "is required for", issueId: "KIN-9", summary: "Reports", resolved: false, href: "https://yt.example.com/issue/KIN-9", here: true }] },
    };
    server.use(
      http.get("/api/projects/p1/tracker", () => json({ projectId: "p1", provider: "youtrack" })),
      http.get("/api/projects/p1/youtrack/issues/KIN-7", () => json(page)),
    );
    const { header: head } = await header();
    const tree = await within(head).findByRole("list", { name: "Links of KIN-7" });
    expect(within(tree).getByRole("link", { name: /KIN-9 Reports/ })).toHaveAttribute("href", "/projects/p1/youtrack/KIN-9");
  });

  it("does not ask for a YouTrack issue of a project that no longer reads from YouTrack", async () => {
    let asked = 0;
    serve(detail("RUNNING", { issue: { provider: "youtrack", key: "KIN-7" } }), shell);
    let read = 0;
    server.use(http.get("/api/projects/p1/tracker", () => { asked++; return json({ projectId: "p1", provider: "local" }); }),
      http.get("/api/projects/p1/youtrack/issues/:issue", () => { read++; return apiError(409, "local_tracker"); }));
    const { header: head } = await header();
    await waitFor(() => expect(asked).toBeGreaterThan(0));
    expect(read).toBe(0);
    expect(within(head).queryByRole("region", { name: "Links" })).toBeNull();
  });

  it("draws no block for a card without links", async () => {
    let asked = 0;
    serve(detail("RUNNING", local), shell);
    server.use(http.get("/api/issues/PAY-3", () => { asked++; return json(card([])); }));
    const { header: head } = await header();
    await waitFor(() => expect(asked).toBeGreaterThan(0));
    expect(within(head).queryByRole("region", { name: "Links" })).toBeNull();
  });

  it("asks for nothing without a card", async () => {
    let asked = 0;
    serve(detail("RUNNING"), shell);
    server.use(http.get("/api/issues/:key", () => { asked++; return json(card(linked)); }),
      http.get("/api/projects/p1/youtrack/issues/:issue", () => { asked++; return apiError(404, "not_found"); }));
    const { header: head } = await header();
    expect(asked).toBe(0);
    expect(within(head).queryByRole("region", { name: "Links" })).toBeNull();
  });

  it("keeps the page and offers a retry when the read fails", async () => {
    serve(detail("RUNNING", local), shell);
    server.use(http.get("/api/issues/PAY-3", () => apiError(500, "internal")));
    const { header: head } = await header();
    const region = await within(head).findByRole("region", { name: "Links" }, { timeout: 15_000 });
    expect(within(region).getByText("The links could not be loaded.")).toBeInTheDocument();
    expect(within(region).getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(screen.getByRole("tablist")).toBeInTheDocument();
  });

  it("says nothing of a card the viewer may not see", async () => {
    let asked = 0;
    serve(detail("RUNNING", local), shell);
    server.use(http.get("/api/issues/PAY-3", () => { asked++; return apiError(404, "not_found"); }));
    const { header: head } = await header();
    await waitFor(() => expect(asked).toBeGreaterThan(0));
    expect(within(head).queryByRole("region", { name: "Links" })).toBeNull();
  });
});

describe("criteria 3 and 4: the task list", () => {
  const item = (id: string, state: TaskState, over: Partial<TaskListItem> = {}): TaskListItem => ({
    id, projectId: "p1", title: `Task ${id}`, state, planRevision: 0, createdAt: at, updatedAt: at,
    time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false }, ...over,
  });
  const list = (tasks: TaskListItem[]) => server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/tasks", () => json<TaskList>({ tasks, total: { ms: 0, status: "none" } })),
  );
  const row = async (name: string) => (await screen.findByRole("link", { name })).closest("tr") as HTMLElement;

  it.each([["en", "Stage 3 of 5: Work", "Links: blocked by 1, subtasks done 1 of 3"], ["ru", "Этап 3 из 5: Работа", "Связи: ждёт задач: 1, подзадач готово: 1 из 3"]] as const)(
    "has a short track beside the state and the number of links (%s)", async (lang, spoken, links) => {
      list([item("a", "RUNNING", { relations: { blockedBy: 1, subtasks: { done: 1, total: 3 } } })]);
      const { container } = await renderApp("/tasks", lang);
      const tr = await row("Task a");
      expect(within(tr).getByText(spoken)).toHaveClass("visually-hidden");
      expect(tr.querySelectorAll(".badge")).toHaveLength(1);
      expect(tr.querySelector(".stage-segments")).not.toHaveAttribute("data-tone");
      expect(tr.querySelector(".relation-count")).not.toBeNull();
      expect(within(tr).getByText(links, { selector: ".visually-hidden" })).toBeInTheDocument();
      await expectAccessible(container);
    });

  it("does not count again the cards the line under the state names", async () => {
    list([item("a", "BLOCKED", { relations: { blockedBy: 1 } })]);
    server.use(http.get("/api/blockers", () => json({ truncated: false, blockers: [{ id: "b1", kind: "dependency", taskId: "a", projectId: "p1", title: "Task a",
      actionable: false, who: { kind: "system" }, where: { href: "/tasks/a" }, blockedBy: { key: "PAY-1", title: "Schema" }, since: at }] })));
    await renderApp("/tasks");
    const tr = await row("Task a");
    await waitFor(() => expect(tr).toHaveTextContent("PAY-1"));
    expect(tr.querySelector(".relation-count")).toBeNull();
  });

  it.each(["COMPLETED", "FAILED", "CANCELLED"] as const)("leaves the state's word alone for a %s task, and no count without links", async (state) => {
    list([item("a", state)]);
    await renderApp("/tasks?state=all");
    const tr = await row("Task a");
    expect(tr.querySelector(".stage-short, .relation-count")).toBeNull();
    expect(tr.querySelectorAll(".badge")).toHaveLength(1);
  });
});
