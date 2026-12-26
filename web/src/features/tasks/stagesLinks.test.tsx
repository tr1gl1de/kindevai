// KIN-690: where a task is and what it is linked with, on the task page and in the task list (ui/StageTrack,
// ui/RelationTree, ui/RelationCount).
import { focusManager } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http } from "msw";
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

const ytTask = { issue: { provider: "youtrack" as const, key: "KIN-7" } };
const ytPage = (over: Partial<YouTrackIssuePage> = {}): YouTrackIssuePage => ({
  status: {} as YouTrackIssuePage["status"], href: "https://yt.example.com/issue/KIN-7", readAt: at, loading: false,
  issue: { id: "KIN-7", summary: "Billing", state: "Open", priority: "Normal", tags: [], updatedAt: at, resolved: false },
  detail: null, ...over,
});
const ytDetail: YouTrackIssuePage["detail"] = {
  description: "", descriptionCut: false, createdAt: at, comments: [], olderComments: false, attachments: [],
  links: [{ kind: "blocks", relation: "is required for", issueId: "KIN-9", summary: "Reports", resolved: false, href: "https://yt.example.com/issue/KIN-9", here: true }],
};
/** `answer` is called with the number of the read and whether YouTrack was asked anew. */
const serveYouTrack = (answer: (n: number, fresh: boolean) => Response | Promise<Response>) => {
  const reads: boolean[] = [];
  server.use(
    http.get("/api/projects/p1/tracker", () => json({ projectId: "p1", provider: "youtrack" })),
    http.get("/api/projects/p1/youtrack/issues/KIN-7", ({ request }) => {
      reads.push(new URL(request.url).searchParams.get("fresh") === "true");
      return answer(reads.length, reads.at(-1)!);
    }),
  );
  return reads;
};

describe.each(["ide", "classic"] as const)("the links' read that failed or is slow (%s)", (shell) => {
  const region = (head: HTMLElement) => within(head).findByRole("region", { name: "Links" }, { timeout: 15_000 });

  it("stays on the page while it is asked again, and gives way to the links", async () => {
    let reads = 0;
    let answer: () => void = () => {};
    serve(detail("RUNNING", local), shell);
    server.use(http.get("/api/issues/PAY-3", async () => {
      if (++reads === 1) return apiError(500, "internal");
      await new Promise<void>((done) => { answer = done; });
      return json(card(linked));
    }));
    const { header: head } = await header();
    const links = await region(head);
    await userEvent.click(within(links).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(reads).toBe(2));
    expect(links).toBeInTheDocument();
    expect(within(links).getByText("The links could not be loaded.")).toBeInTheDocument();
    answer();
    expect(await within(head).findByRole("list", { name: "Links of PAY-3" })).toBeInTheDocument();
    expect(within(head).queryByText("The links could not be loaded.")).toBeNull();
  });

  it("stays on the page while the window's focus asks again", async () => {
    let reads = 0;
    serve(detail("RUNNING", local), shell);
    server.use(http.get("/api/issues/PAY-3", async () => {
      if (++reads > 1) await delay("infinite");
      return apiError(500, "internal");
    }));
    const { header: head } = await header();
    const links = await region(head);
    act(() => { focusManager.setFocused(false); focusManager.setFocused(true); });
    await waitFor(() => expect(reads).toBe(2));
    expect(links).toBeInTheDocument();
    focusManager.setFocused(undefined);
  });

  it("is drawn with the page when YouTrack answers the second time", async () => {
    serve(detail("RUNNING", ytTask), shell);
    serveYouTrack((n) => json(ytPage(n === 1 ? { loading: true } : { detail: ytDetail })));
    const { header: head } = await header();
    expect(within(head).getByRole("list", { name: "Links of KIN-7" })).toBeInTheDocument();
  });

  it("says that YouTrack could not be read, and asks it anew on demand", async () => {
    serve(detail("RUNNING", ytTask), shell);
    let answered = false;
    const reads = serveYouTrack((_, fresh) => {
      if (reads.length === 1) return json(ytPage({ problem: "unreachable" }));
      if (fresh) return json(ytPage({ loading: true }));
      return json(ytPage(answered ? { detail: ytDetail } : { loading: true }));
    });
    const { header: head } = await header();
    const links = await region(head);
    expect(within(links).getByText("The links could not be loaded.")).toBeInTheDocument();
    await userEvent.click(within(links).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(reads).toContain(true));
    expect(links).toBeInTheDocument();
    answered = true;
    expect(await within(head).findByRole("list", { name: "Links of KIN-7" }, { timeout: 15_000 })).toBeInTheDocument();
  });

  it("says nothing of an issue YouTrack no longer has", async () => {
    serve(detail("RUNNING", ytTask), shell);
    const reads = serveYouTrack(() => json(ytPage({ problem: "issue_missing" })));
    const { header: head } = await header();
    await waitFor(() => expect(reads.length).toBeGreaterThan(0));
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
