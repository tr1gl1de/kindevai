// KIN-246: the card page — fields saved with the version, a conflict that keeps the user's text, comments by people
// and the agent, links with the cycle explained, history, Run with agent with every refusal, previous runs, delete.
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type {
  Blocker, AddLinkRequest, IssueComment, IssueDetail, IssueEvent, IssueRun, Me, Member, MoveIssueRequest, PatchIssueRequest, RunIssueRequest,
  TrackerSettings,
} from "../../../api/types";
import { apiError, json, owner, server } from "../../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../../test/render";
import { stubViewport } from "../../../test/viewport";
import { issueFixture, settingsFixture } from "./fixtures";

const member: Me = { id: "u2", login: "anna.k", role: "user", mustChangePassword: false };
const members: Member[] = [{ userId: "u2", login: "anna.k", role: "member" }];
const at = "2026-12-01T09:00:00Z";
const blocker = { kind: "blocked_by" as const, issue: { id: "i9", key: "DEMO-9", title: "Idempotency keys", done: false } };

interface World {
  issue?: Partial<IssueDetail>;
  me?: Me;
  settings?: Partial<TrackerSettings>;
  comments?: IssueComment[];
  history?: IssueEvent[];
  runs?: IssueRun[];
  blockers?: Blocker[];
}

/** A server holding one card; change() is "someone else" editing it. */
function setup({ issue = {}, me = owner, settings, comments = [], history = [], runs = [], blockers = [] }: World = {}) {
  let card = issueFixture(issue);
  const list = [...comments];
  const sent = { patches: [] as PatchIssueRequest[], moves: [] as MoveIssueRequest[], runs: [] as RunIssueRequest[], links: [] as [string, AddLinkRequest][], comments: [] as unknown[], deletes: [] as string[] };
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects/p1/tracker", () => json(settingsFixture(settings))),
    http.get("/api/projects/p1/labels", () => json([{ id: "l-ui", name: "ui", color: "#3366ff" }, { id: "l-api", name: "api", color: "#b42335" }])),
    http.get("/api/projects/p1/members", () => json(members)),
    http.get("/api/projects/p1/board", () => json({ projectId: "p1", provider: "local", version: 1, columns: [], issues: [], labels: [], doneTruncated: false })),
    http.get("/api/issues/DEMO-5", () => json(card)),
    http.get("/api/issues/DEMO-5/attachments", () => json({ attachments: [], canUpload: true, limits: { maxFileBytes: 1024, maxCardBytes: 4096, maxCardFiles: 10 } })),
    http.get("/api/issues/DEMO-5/comments", () => json(list)),
    http.get("/api/issues/DEMO-5/history", () => json(history)),
    http.get("/api/issues/DEMO-5/runs", () => json(runs)),
    http.get("/api/blockers", ({ request }) => (new URL(request.url).search === "?issue=DEMO-5" ? json({ generatedAt: at, blockers, truncated: false, summary: { total: blockers.length, mine: 0, byKind: {}, byWho: {} } }) : apiError(404, "not_found"))),
    http.patch("/api/issues/DEMO-5", async ({ request }) => {
      const body = (await request.json()) as PatchIssueRequest;
      sent.patches.push(body);
      if (body.version !== card.version) return apiError(409, "conflict");
      const { version: _v, estimateMinutes, ...rest } = body;
      card = { ...card, ...(rest as Partial<IssueDetail>), version: card.version + 1 };
      if (estimateMinutes !== undefined) card.estimateMinutes = estimateMinutes === -1 ? undefined : estimateMinutes;
      return json(card);
    }),
    http.post("/api/issues/DEMO-5/move", async ({ request }) => {
      const body = (await request.json()) as MoveIssueRequest;
      sent.moves.push(body);
      if (card.task?.state === "RUNNING" && !body.cancelTask) return apiError(409, "active_task");
      card = { ...card, columnId: body.columnId, version: card.version + 1 };
      return json(card);
    }),
    http.post("/api/issues/DEMO-5/run", async ({ request }) => {
      sent.runs.push((await request.json()) as RunIssueRequest);
      card = { ...card, task: { id: "t9", state: "ANALYZING" } };
      return json({ taskId: "t9" });
    }),
    http.post("/api/issues/DEMO-5/comments", async ({ request }) => {
      const { body } = (await request.json()) as { body: string };
      sent.comments.push(body);
      list.push({ id: `m${list.length + 1}`, authorKind: "user", authorId: me.id, authorName: me.login, body, createdAt: at, deleted: false });
      return json(list.at(-1)!, 201);
    }),
    http.patch("/api/issues/DEMO-5/comments/:id", async ({ params, request }) => {
      const { body } = (await request.json()) as { body: string };
      sent.comments.push([params.id, body]);
      const i = list.findIndex((c) => c.id === params.id);
      list[i] = { ...list[i]!, body, editedAt: at };
      return json(list[i]);
    }),
    http.delete("/api/issues/DEMO-5", ({ request }) => {
      sent.deletes.push(new URL(request.url).search);
      return new Response(null, { status: 204 });
    }),
  );
  const link = (method: "post" | "delete") =>
    http[method]("/api/issues/DEMO-5/links", async ({ request }) => {
      const body = (await request.json()) as AddLinkRequest;
      sent.links.push([method, body]);
      if (body.issueKey === "DEMO-7") return json({ error: "validation", message: "link_cycle", field: "to" }, 422);
      if (body.issueKey === "DEMO-71") return json({ error: "validation", message: "parent_cycle", field: "to" }, 422);
      if (body.issueKey === "DEMO-72") return json({ error: "validation", message: "has_parent", field: "issueKey" }, 422);
      if (body.issueKey === "DEMO-8") return apiError(409, "link_exists");
      if (body.issueKey === "DEMO-99") return json({ error: "validation", message: "link_issue_unknown", field: "issueKey" }, 422);
      card = { ...card, links: method === "post" ? [...card.links, blocker] : card.links.filter((l) => l.issue.key !== body.issueKey) };
      return new Response(null, { status: 204 });
    });
  server.use(link("post"), link("delete"));
  return { sent, now: () => card, change: (c: Partial<IssueDetail>) => (card = { ...card, ...c, version: card.version + 1 }) };
}

const open = async (locale: "en" | "ru" = "en") => {
  const r = await renderApp("/issues/demo-5", locale);
  await screen.findByRole("heading", { level: 1, name: "DEMO-5 Show refund status" }); // the loading page has only the key
  return r;
};
const region = (name: string) => screen.findByRole("region", { name });

describe("reading a card", () => {
  it("shows the card with safe Markdown, its fields, comments and history, accessibly", async () => {
    setup({
      issue: { description: "# Goal\nShow the **refund** state. <img src=x onerror=alert(1)> [x](javascript:alert(1))", labelIds: ["l-ui"], assignee: "user:u2", assigneeName: "anna.k",
        estimateMinutes: 90, source: { provider: "youtrack", key: "SHOP-4", href: "https://yt.example/issue/SHOP-4" },
        links: [blocker, { kind: "relates", issue: { id: "i3", key: "DEMO-3", title: "Docs", done: true } }], blockedBy: ["DEMO-9"] },
      comments: [
        { id: "m1", authorKind: "user", authorId: "u2", authorName: "anna.k", body: "Use the **new** badge", createdAt: at, deleted: false },
        { id: "m2", authorKind: "agent", taskId: "t3", body: "Plan accepted", createdAt: at, deleted: false },
        { id: "m3", authorKind: "user", authorId: "u2", authorName: "anna.k", body: "", createdAt: at, deleted: true },
      ],
      history: [
        { at, actor: "user:u1", actorName: "owner", field: "created", old: "", new: "DEMO-5" },
        { at, actor: "user:u1", actorName: "owner", field: "assignee", old: "", new: "user:u2", newText: "anna.k" },
        { at, actor: "agent", field: "column", old: "todo", new: "doing", oldText: "To do", newText: "In progress" },
        { at, actor: "agent", field: "column", old: "doing", new: "c-gone", oldText: "In progress" },
        { at, actor: "user:u1", actorName: "owner", field: "link", old: "", new: "blocked_by DEMO-9" },
        { at, actor: "user:u1", actorName: "owner", field: "run", old: "forced", new: "t3" },
      ],
    });
    const { container } = await open();
    const text = await region("Description");
    expect(within(text).getByRole("heading", { name: "Goal" })).toBeInTheDocument();
    expect(within(text).getByText("refund").tagName).toBe("STRONG");
    expect(text.querySelector("img")).toBeNull();
    expect(within(text).queryByRole("link")).not.toBeInTheDocument();

    const details = await region("Details");
    expect(within(details).getByText("To do")).toBeInTheDocument();
    await waitFor(() => expect(within(details).getByRole("combobox", { name: "Assignee" })).toHaveDisplayValue("anna.k"));
    expect(within(details).getByRole("textbox", { name: "Estimate" })).toHaveValue("1h 30m");
    expect(await within(details).findByText("ui")).toBeInTheDocument();

    expect(within(details).getByRole("link", { name: "SHOP-4" })).toHaveAttribute("href", "https://yt.example/issue/SHOP-4"); // KIN-252

    // The agent's comment is told apart by a badge, not only its look, and leads to its task.
    const agent = await screen.findByRole("listitem", { name: "Comment by Agent" });
    expect(agent).toHaveAttribute("data-author", "agent");
    expect(within(agent).getByRole("link", { name: "Open agent task" })).toHaveAttribute("href", "/tasks/t3");
    expect(screen.getByText("Comment deleted.")).toBeInTheDocument();

    const history = await region("History");
    const lines = (await within(history).findAllByRole("listitem")).map((l) => l.querySelector("p")?.textContent);
    expect(lines).toEqual([
      "Started the agent despite open blocking cards",
      "Added a link: Blocked by DEMO-9",
      "Moved it from In progress to a deleted column",
      "Moved it from To do to In progress",
      "Assignee: Unassigned → anna.k",
      "Created the card",
    ]);
    expect(screen.getAllByRole("link", { name: "Board", current: "page" })[0]).toHaveAttribute("aria-current", "page");
    await expectAccessible(container);
  });

  it("makes its project's board the one Telegram's Back button opens (KIN-249)", async () => {
    localStorage.setItem("kindevai.lastBoard", "another-project");
    const { now } = setup({});
    await open();
    expect(localStorage.getItem("kindevai.lastBoard")).toBe(now().projectId);
  });

  it("reads in Russian", async () => {
    setup({ issue: { task: { id: "t1", state: "BLOCKED", blockReason: "runner" } } });
    const { container } = await open("ru");
    expect(await region("Свойства")).toBeInTheDocument();
    expect(await region("Комментарии")).toBeInTheDocument();
    expect(await screen.findByText("К выполнению")).toBeInTheDocument(); // a default column name, translated
    expect(screen.getByRole("link", { name: "Открыть задачу агента" })).toHaveAttribute("href", "/tasks/t1");
    await expectAccessible(container);
  });

  it("says when the card does not exist", async () => {
    setup();
    server.use(http.get("/api/issues/DEMO-404", () => apiError(404, "not_found")));
    await renderApp("/issues/DEMO-404");
    expect(await screen.findByText("This card does not exist, or you cannot see its project.")).toBeInTheDocument();
  });
});

describe("the repository to start in (KIN-325)", () => {
  it("is chosen on the card of a project with several repositories, in Russian too", async () => {
    const { sent } = setup({ issue: { repository: "acme/gone" } });
    server.use(http.get("/api/projects/p1/repositories", () => json({ repositories: [{ name: "acme/api" }, { name: "acme/web", role: "frontend" }] })));
    await open("ru");
    const field = await screen.findByLabelText("Начать с репозитория");
    await waitFor(() => expect(within(field).getAllByRole("option").map((o) => o.textContent)).toEqual(["По умолчанию", "acme/api", "acme/web · Фронтенд", "acme/gone"]));
    expect(field).toHaveValue("acme/gone"); // it left the project; nothing changes it but a person
    // KIN-632: planning does not start there (the server falls back), and the hint says so.
    expect(field).toHaveAccessibleDescription("Репозитория acme/gone больше нет в проекте, поэтому агент начнёт с acme/api. Можно выбрать другой.");
    await userEvent.selectOptions(field, "acme/web");
    await waitFor(() => expect(sent.patches[0]).toMatchObject({ repository: "acme/web" }));
  });
});

describe("editing", () => {
  const edit = async (user: ReturnType<typeof userEvent.setup>, text: string) => {
    await user.click(await screen.findByRole("button", { name: "Edit title and description" }));
    const box = screen.getByRole("textbox", { name: "Description" });
    await user.clear(box);
    await fill(user, box, text);
  };

  it("edits the title and description with a preview, sending the version", async () => {
    const user = userEvent.setup();
    const { sent } = setup();
    await open();
    await edit(user, "Show **every** refund");
    expect(screen.getByRole("textbox", { name: "Title" })).toHaveValue("Show refund status");
    await user.click(screen.getByRole("radio", { name: "Preview" }));
    expect(within(screen.getByRole("region", { name: "Preview" })).getByText("every").tagName).toBe("STRONG");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await expectStatus("Saved.");
    expect(sent.patches).toEqual([{ version: 4, description: "Show **every** refund" }]);
    expect(screen.getByRole("button", { name: "Edit title and description" })).toHaveFocus();
  });

  it("refuses an empty title next to the field", async () => {
    const user = userEvent.setup();
    const { sent } = setup();
    await open();
    await user.click(screen.getByRole("button", { name: "Edit title and description" }));
    const title = screen.getByRole("textbox", { name: "Title" });
    await user.clear(title);
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(title).toHaveAccessibleDescription("Enter a title.");
    expect(title).toHaveFocus();
    expect(sent.patches).toHaveLength(0);
  });

  it("a conflict keeps the user's text, shows the other one and lets the user decide", async () => {
    const user = userEvent.setup();
    const { sent, change, now } = setup();
    await open();
    await edit(user, "mine");
    change({ description: "theirs" });
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Someone changed this text while you were editing");
    expect(screen.getByRole("textbox", { name: "Description" })).toHaveValue("mine");
    expect(screen.getByRole("textbox", { name: "Their description" })).toHaveValue("theirs");
    expect(now().description).toBe("theirs"); // nothing was overwritten
    await user.click(screen.getByRole("button", { name: "Save my text" }));
    await expectStatus("Saved.");
    expect(now().description).toBe("mine");
    expect(sent.patches.map((p) => p.version)).toEqual([4, 5]);
  });

  it("is not a conflict when the agent only moved the card meanwhile", async () => {
    const user = userEvent.setup();
    const { change, now } = setup();
    await open();
    await edit(user, "mine");
    change({ columnId: "doing" });
    await user.click(screen.getByRole("button", { name: "Save" }));
    await expectStatus("Saved.");
    expect(now()).toMatchObject({ description: "mine", columnId: "doing" });
  });

  it("leaves without asking: the words are kept as a draft (KIN-609)", async () => {
    const user = userEvent.setup();
    setup();
    await open();
    await edit(user, "mine");
    await user.click(screen.getByRole("link", { name: "Tasks" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("asks before leaving with words that are not kept: they look like a key (KIN-609)", async () => {
    const user = userEvent.setup();
    setup();
    await open();
    await edit(user, `ghp_${"a".repeat(30)}`);
    await user.click(screen.getByRole("link", { name: "Tasks" }));
    expect(await screen.findByRole("alertdialog", { name: "Discard unsaved changes?" })).toBeInTheDocument();
  });
});

describe("details", () => {
  it("KIN-635: offers to read the labels again after they could not be read", async () => {
    const user = userEvent.setup();
    setup();
    server.use(http.get("/api/projects/p1/labels", () => apiError(500, "internal"), { once: true }));
    await open();
    const details = await region("Details");
    expect(within(details).getByRole("button", { name: "Edit labels" })).toBeDisabled();
    await user.click(await within(details).findByRole("button", { name: "Try again" }));
    await waitFor(() => expect(within(details).getByRole("button", { name: "Edit labels" })).toBeEnabled());
    expect(within(details).queryByRole("alert")).not.toBeInTheDocument();
  });

  it("saves priority, assignee, labels and estimate on their own", async () => {
    const user = userEvent.setup();
    const { sent } = setup();
    await open();
    const details = await region("Details");
    await user.selectOptions(within(details).getByRole("combobox", { name: "Priority" }), "High");
    await waitFor(() => expect(sent.patches).toHaveLength(1));
    await user.selectOptions(within(details).getByRole("combobox", { name: "Assignee" }), "Agent");
    await waitFor(() => expect(sent.patches).toHaveLength(2));
    await user.click(within(details).getByRole("button", { name: "Edit labels" }));
    await user.click(within(details).getByRole("checkbox", { name: "api" }));
    await user.click(within(details).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent.patches).toHaveLength(3));
    const estimate = within(details).getByRole("textbox", { name: "Estimate" });
    await fill(user, estimate, "soon");
    await user.click(await within(details).findByRole("button", { name: "Save" }));
    expect(estimate).toHaveAccessibleDescription(/Write the estimate like 2h/);
    expect(estimate).toHaveValue("soon");
    await user.clear(estimate);
    await fill(user, estimate, "1d 4h");
    await user.click(within(details).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent.patches).toHaveLength(4));
    expect(sent.patches).toEqual([
      { version: 4, priority: "high" },
      { version: 5, assignee: "agent" },
      { version: 6, labelIds: ["l-api"] },
      { version: 7, estimateMinutes: 720 },
    ]);
    await waitFor(() => expect(estimate).toHaveValue("12h"));
  });

  it("two quick changes of one field are not a conflict with oneself", async () => {
    const user = userEvent.setup();
    const { now } = setup();
    await open();
    const priority = within(await region("Details")).getByRole("combobox", { name: "Priority" });
    await user.selectOptions(priority, "High");
    await user.selectOptions(priority, "Critical");
    await waitFor(() => expect(now().priority).toBe("critical"));
    expect(priority).not.toHaveAccessibleDescription();
  });

  it("a field someone else changed shows their value and keeps typed text", async () => {
    const user = userEvent.setup();
    const { change, now } = setup();
    await open();
    const details = await region("Details");
    const estimate = within(details).getByRole("textbox", { name: "Estimate" });
    await fill(user, estimate, "2h");
    change({ estimateMinutes: 60 });
    await user.click(within(details).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(estimate).toHaveAccessibleDescription(/It is now: 1h\. Your text is kept/));
    expect(estimate).toHaveValue("2h");
    await user.click(within(details).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(now().estimateMinutes).toBe(120));
  });

  it("moves the card from a menu and confirms cancelling the agent's task", async () => {
    const user = userEvent.setup();
    const { sent } = setup({ issue: { columnId: "doing", task: { id: "t1", state: "RUNNING" } } });
    await open();
    const details = await region("Details");
    await user.click(within(details).getByRole("button", { name: "Move DEMO-5 to another column" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to Shipped" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel the agent's task for DEMO-5?" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel task and move" }));
    await expectStatus("DEMO-5 moved to Shipped.");
    expect(sent.moves).toEqual([
      { columnId: "done", version: 4 },
      { columnId: "done", version: 4, cancelTask: true },
    ]);
  });
});

describe("comments", () => {
  it("adds a comment; an error keeps the text", async () => {
    const user = userEvent.setup();
    const { sent } = setup();
    await open();
    const box = screen.getByRole("textbox", { name: "Add a comment" });
    await user.click(screen.getByRole("button", { name: "Comment" }));
    expect(box).toHaveAccessibleDescription(/Write something first/);
    await fill(user, box, "Looks good");
    server.use(http.post("/api/issues/DEMO-5/comments", () => apiError(500, "internal"), { once: true }));
    await user.click(screen.getByRole("button", { name: "Comment" }));
    await waitFor(() => expect(box).toBeInvalid());
    expect(box).toHaveValue("Looks good");
    await user.click(screen.getByRole("button", { name: "Comment" }));
    expect(await screen.findByRole("listitem", { name: "Comment by owner" })).toHaveTextContent("Looks good");
    expect(sent.comments).toEqual(["Looks good"]);
    expect(box).toHaveValue("");
  });

  it("keeps the comments that were read when reading them again fails (KIN-635)", async () => {
    setup({ comments: [{ id: "m1", authorKind: "user", authorId: owner.id, authorName: "owner", body: "Still here", createdAt: at, deleted: false }] });
    const { client } = await open();
    const card = await region("Comments");
    expect(await within(card).findByText("Still here")).toBeInTheDocument();
    server.use(http.get("/api/issues/DEMO-5/comments", () => apiError(500, "internal")));
    await act(() => client.refetchQueries());
    expect(await screen.findByText(/may be out of date/i)).toBeInTheDocument(); // the app's one notice says it
    expect(within(card).getByText("Still here")).toBeInTheDocument();
    expect(within(card).queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
  });

  it("KIN-635: still says there are no comments when reading them again fails", async () => {
    setup();
    const { client } = await open();
    const card = await region("Comments");
    expect(await within(card).findByText("No comments yet.")).toBeInTheDocument();
    server.use(http.get("/api/issues/DEMO-5/comments", () => apiError(500, "internal")));
    await act(() => client.refetchQueries());
    expect(await screen.findByText(/may be out of date/i)).toBeInTheDocument();
    expect(within(card).getByText("No comments yet.")).toBeInTheDocument();
  });

  it("lets people edit and delete only their own comments", async () => {
    const user = userEvent.setup();
    const { sent } = setup({
      me: member,
      issue: { canManage: false, canRun: false },
      comments: [
        { id: "m1", authorKind: "user", authorId: "u2", authorName: "anna.k", body: "Mine", createdAt: at, deleted: false },
        { id: "m2", authorKind: "user", authorId: "u3", authorName: "ivan.p", body: "His", createdAt: at, deleted: false },
      ],
    });
    await open();
    const mine = await screen.findByRole("listitem", { name: "Comment by anna.k" });
    await user.click(within(mine).getByRole("button", { name: "Actions for the comment by anna.k" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    expect(screen.getByRole("alertdialog", { name: "Delete this comment by anna.k?" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Keep comment" }));
    await user.click(within(mine).getByRole("button", { name: "Actions for the comment by anna.k" }));
    await user.click(screen.getByRole("menuitem", { name: "Edit" }));
    const box = within(mine).getByRole("textbox", { name: "Edit your comment" });
    expect(box).toHaveFocus();
    await user.clear(box);
    await fill(user, box, "Mine, better");
    await user.click(within(mine).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mine).toHaveTextContent("Mine, better"));
    expect(sent.comments).toEqual([["m1", "Mine, better"]]);
    expect(within(screen.getByRole("listitem", { name: "Comment by ivan.p" })).queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^More actions/ })).not.toBeInTheDocument();
  });
});

describe("the head of the card (KIN-278)", () => {
  it("shows the agent task's state and that other cards hold it", async () => {
    setup({ issue: { task: { id: "t3", state: "RUNNING" }, links: [blocker], blockedBy: ["DEMO-9"] } });
    await open();
    const head = within(document.querySelector<HTMLElement>(".issue-page .page-head")!);
    expect(head.getByText("In progress")).toBeInTheDocument();
    expect(head.getByText("Waiting for other cards")).toBeInTheDocument();
  });

  it("leaves the context panel closed: what it would show is beside the description already", async () => {
    const restore = stubViewport(1440);
    try {
      setup();
      await open();
      expect(screen.getByRole("button", { name: "Side panel" })).toHaveAttribute("aria-expanded", "false");
    } finally {
      restore();
    }
  });
});

describe("links", () => {
  // KIN-687: a parent and its subtasks are links of the card like the others, read from its side.
  it("shows a parent and a subtask and takes them off by their kind", async () => {
    const user = userEvent.setup();
    const { sent } = setup({
      issue: {
        links: [
          { kind: "subtask", issue: { id: "i1", key: "DEMO-1", title: "Sign-in epic", done: false } },
          { kind: "parent", issue: { id: "i8", key: "DEMO-8", title: "Form", done: true } },
        ],
      },
    });
    await open();
    const links = await region("Links");
    // The kind is this card's own role: a "subtask" link leads to its parent, a "parent" link to a subtask (KIN-689).
    expect(within(links).getByRole("list", { name: "Parent" })).toHaveTextContent("DEMO-1 Sign-in epic");
    expect(within(links).getByRole("list", { name: "Subtasks" })).toHaveTextContent("DEMO-8 Form");
    await user.click(within(links).getByRole("button", { name: "Remove link to DEMO-1" }));
    await waitFor(() => expect(sent.links.at(-1)).toEqual(["delete", { kind: "subtask", issueKey: "DEMO-1" }]));
  });

  it("adds and removes links and explains a refused one", async () => {
    const user = userEvent.setup();
    const { sent } = setup();
    await open();
    const links = await region("Links");
    const other = within(links).getByRole("combobox", { name: "Other card" });
    const add = async (text: string) => {
      await user.clear(other);
      await fill(user, other, text);
      await user.click(within(links).getByRole("button", { name: "Add link" }));
    };
    await add("7");
    await waitFor(() => expect(other).toHaveAccessibleDescription(/DEMO-7 and DEMO-5 would wait for each other/));
    await add("71");
    await waitFor(() => expect(other).toHaveAccessibleDescription(/DEMO-71 and DEMO-5 would be above each other/));
    await add("72");
    await waitFor(() => expect(other).toHaveAccessibleDescription(/The subtask already has a parent card/));
    await add("demo-8");
    await waitFor(() => expect(other).toHaveAccessibleDescription("These cards are already linked this way."));
    await add("DEMO-99");
    await waitFor(() => expect(other).toHaveAccessibleDescription("This project has no card DEMO-99."));
    expect(other).toHaveValue("DEMO-99");
    await add("DEMO-9");
    expect(await within(links).findByRole("link", { name: "DEMO-9 Idempotency keys" })).toHaveAttribute("href", "/issues/DEMO-9");
    await user.click(within(links).getByRole("button", { name: "Remove link to DEMO-9" }));
    await waitFor(() => expect(within(links).getByText("No linked cards.")).toBeInTheDocument());
    expect(sent.links.at(-1)).toEqual(["delete", { kind: "blocked_by", issueKey: "DEMO-9" }]);
  });
});

describe("links and stages on the card (KIN-691)", () => {
  it("draws the links as a tree around the card, with the state in words", async () => {
    setup({
      issue: {
        links: [
          { kind: "blocked_by", issue: { id: "i9", key: "DEMO-9", title: "Idempotency keys", done: false } },
          { kind: "blocks", issue: { id: "i2", key: "DEMO-2", title: "Release", done: true } },
          { kind: "relates", issue: { id: "i3", key: "DEMO-3", title: "Docs", done: false } },
        ],
      },
    });
    const { container } = await open();
    const links = await region("Links");
    const tree = within(links).getByRole("list", { name: "Links of DEMO-5" });
    expect(tree).toHaveTextContent("This task: DEMO-5 Show refund status");
    expect(within(links).getByRole("list", { name: "Blocked by" })).toHaveTextContent("DEMO-9 Idempotency keysOpen");
    expect(within(links).getByRole("list", { name: "Blocks" })).toHaveTextContent("DEMO-2 ReleaseDone");
    expect(within(links).getByRole("list", { name: "Related" })).toHaveTextContent("DEMO-3 Docs");
    await expectAccessible(container);
  });

  it("offers no removal on an archived card", async () => {
    setup({ issue: { provider: "youtrack", youtrackProject: { key: "SHOP", href: "https://yt.example/issues/SHOP" }, links: [{ kind: "relates", issue: { id: "i3", key: "DEMO-3", title: "Docs", done: false } }] }, settings: { provider: "youtrack" } });
    await open();
    await region("This card is read-only");
    const links = await region("Links");
    expect(within(links).queryByRole("button", { name: /Remove link/ })).not.toBeInTheDocument();
  });

  it("shows where the agent's task is, under the card's name", async () => {
    setup({ issue: { task: { id: "t3", state: "VERIFYING" } } });
    await open();
    const stages = screen.getByRole("list", { name: "Stages" });
    expect(within(stages).getByRole("listitem", { current: "step" })).toHaveTextContent("Review");
    expect(within(stages).getAllByRole("listitem")).toHaveLength(5);
  });

  it("draws no stages for a card without a task or with a stage nobody knows", async () => {
    setup({ issue: { task: { id: "t3", state: "FAILED" } } });
    await open();
    expect(screen.queryByRole("list", { name: "Stages" })).not.toBeInTheDocument();
  });
});

describe("Run with agent", () => {
  it("asks first, starts and shows the running task", async () => {
    const user = userEvent.setup();
    const { sent } = setup();
    await open();
    const agent = await region("Agent");
    await user.click(within(agent).getByRole("button", { name: "Run with agent" }));
    const dialog = screen.getByRole("alertdialog", { name: "Run the agent on DEMO-5?" });
    expect(sent.runs).toHaveLength(0);
    await user.click(within(dialog).getByRole("button", { name: "Run with agent" }));
    expect(await within(agent).findByRole("link", { name: "Open agent task" })).toHaveAttribute("href", "/tasks/t9");
    expect(within(agent).queryByRole("button")).not.toBeInTheDocument();
    expect(sent.runs).toEqual([{ version: "rv1" }]); // KIN-385: the version the person saw
    await waitFor(() => expect(within(agent).getByRole("status")).toHaveFocus()); // the button it had is gone
  });

  it("is not available to members, and says why", async () => {
    setup({ me: member, issue: { canRun: false, canManage: false } });
    await open();
    const run = within(await region("Agent")).getByRole("button", { name: "Run with agent" });
    expect(run).toBeDisabled();
    expect(run).toHaveAccessibleDescription("The Owner and project admins can start the agent. The Owner can allow it to members too, on the project's Autonomy tab.");
  });

  it("a blocked card lists its open blockers; a project admin cannot override", async () => {
    setup({ me: member, issue: { links: [blocker, { kind: "blocked_by", issue: { id: "i3", key: "DEMO-3", title: "Docs", done: true } }], blockedBy: ["DEMO-9"] } });
    await open();
    const agent = await region("Agent");
    expect(within(agent).getByRole("button", { name: "Run with agent" })).toBeDisabled();
    expect(within(agent).getAllByRole("listitem")).toHaveLength(1); // the finished blocker does not count
    expect(within(agent).getByRole("link", { name: "DEMO-9 Idempotency keys" })).toBeInTheDocument();
    expect(within(agent).getByText("Only the Owner can start the agent before that.")).toBeInTheDocument();
    expect(within(agent).queryByRole("button", { name: "Run anyway" })).not.toBeInTheDocument();
  });

  // KIN-287: every blocker with who acts, what to do and where.
  const held = (b: Partial<Blocker>): Blocker => ({
    id: "b1", kind: "approval_plan", projectId: "p1", projectName: "Acme", title: "Show refund status", since: at, impact: 1, actionable: false, mine: false,
    who: { kind: "owner" }, action: "approve_plan", where: { href: "/tasks/t3" }, ...b,
  });

  it("says who settles each blocker, what to do and where, accessibly", async () => {
    const { container } = (setup({
      issue: { links: [blocker], blockedBy: ["DEMO-9"] },
      blockers: [
        held({ id: "b1", kind: "dependency", who: { kind: "user", id: "u2", label: "anna.k" }, action: "finish_issue", where: { href: "/issues/DEMO-9" }, blockedBy: { key: "DEMO-9", title: "Idempotency keys", href: "/issues/DEMO-9" } }),
        held({ id: "b2", kind: "manual", who: { kind: "issue", id: "DEMO-5" }, action: "unblock_issue", where: { href: "/issues/DEMO-5" }, detail: "<b>waits</b> for the bank" }),
        held({ id: "b3", actionable: true, where: { href: "/approvals/a1" } }),
      ],
    }), await open());
    const agent = await region("Agent");
    const items = await waitFor(() => {
      const all = within(agent).getAllByRole("listitem");
      expect(all).toHaveLength(3);
      return all;
    });
    expect(items[0]).toHaveTextContent(/DEMO-9 Idempotency keys.*Who acts: anna\.k/);
    expect(items[1]).toHaveTextContent("<b>waits</b> for the bank"); // untrusted: text
    expect(within(items[1]!).queryByRole("link")).not.toBeInTheDocument(); // it is settled on this page
    expect(items[2]).toHaveTextContent("Who acts: You");
    expect(within(items[2]!).getByRole("link", { name: "Review and decide" })).toHaveAttribute("href", "/approvals/a1");
    await expectAccessible(container);
  });

  it("shows what holds a running task, also in Russian", async () => {
    setup({ issue: { task: { id: "t3", state: "BLOCKED", blockReason: "runner" } }, blockers: [held({ kind: "no_runner", action: "add_runner", where: { href: "/runners" } })] });
    await open("ru");
    const agent = (await screen.findByRole("heading", { level: 3, name: "Что держит" })).parentElement!;
    expect(within(agent).getByRole("link", { name: "Открыть машины" })).toHaveAttribute("href", "/runners");
  });

  it("the Owner may run a blocked card after a confirmation that names the blockers", async () => {
    const user = userEvent.setup();
    const { sent } = setup({ issue: { links: [blocker], blockedBy: ["DEMO-9"] } });
    await open();
    await user.click(within(await region("Agent")).getByRole("button", { name: "Run anyway" }));
    const dialog = screen.getByRole("alertdialog", { name: "Run DEMO-5 before the cards it waits for are done?" });
    expect(dialog).toHaveAccessibleDescription(/DEMO-9 must be done first/);
    await user.click(within(dialog).getByRole("button", { name: "Run anyway" }));
    await waitFor(() => expect(sent.runs).toEqual([{ force: true, version: "rv1" }]));
  });

  it.each([
    [409, "blocked_by_open_issue", /a card that blocks this one is not done yet/],
    [409, "task_active", /already working on this card/],
    [409, "not_local_tracker", /from YouTrack/],
    [503, "planner_unavailable", /no planner is set up/],
    [403, "forbidden", /only the Owner can start a card that waits for others/],
    [404, "not_found", /the card was deleted/],
    [409, "conflict", /changed at the same moment/],
    [409, "card_changed", /changed after you opened it. Look at it again/],
    [422, "validation", /cannot use this card's title/],
    [500, "internal", /./],
  ])("explains %i %s in plain words", async (status, code, text) => {
    const user = userEvent.setup();
    setup();
    server.use(http.post("/api/issues/DEMO-5/run", () => apiError(status, code)));
    await open();
    const agent = await region("Agent");
    await user.click(within(agent).getByRole("button", { name: "Run with agent" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Run with agent" }));
    expect(await within(agent).findByRole("alert")).toHaveTextContent(text);
    expect(within(agent).getByRole("alert")).not.toHaveTextContent(code);
  });

  it("keeps earlier runs reachable after a new one took the card", async () => {
    setup({
      issue: { task: { id: "t2", state: "COMPLETED" } },
      runs: [
        { taskId: "t2", state: "COMPLETED", current: true, startedAt: at, startedByName: "owner" },
        { taskId: "t1", state: "CANCELLED", current: false, startedAt: "2026-11-01T09:00:00Z", startedByName: "anna.k" },
      ],
    });
    await open();
    const agent = await region("Agent");
    const previous = await within(agent).findByRole("link", { name: /^Open agent task .*2026/ });
    expect(previous).toHaveAttribute("href", "/tasks/t1");
    expect(within(agent).getByText(/started by anna\.k/)).toBeInTheDocument();
    expect(within(agent).getByRole("button", { name: "Run again" })).toBeEnabled();
  });

  it("offers a retry of a failed task", async () => {
    setup({ issue: { task: { id: "t1", state: "FAILED" } } });
    await open();
    expect(within(await region("Agent")).getByRole("button", { name: "Retry with agent" })).toBeEnabled();
  });
});

describe("a card of a YouTrack project (KIN-261)", () => {
  const archived: Partial<IssueDetail> = {
    provider: "youtrack", youtrackProject: { key: "SHOP", href: "https://yt.example/issues/SHOP" }, canRun: false, canManage: false,
    labelIds: ["l-ui"], assignee: "user:u2", assigneeName: "anna.k", estimateMinutes: 90, blockedNote: "Waits for the bank",
    links: [blocker], task: { id: "t1", state: "FAILED" },
  };
  const mine: IssueComment = { id: "m1", authorKind: "user", authorId: owner.id, authorName: owner.login, body: "Use the new badge", createdAt: at, deleted: false };

  it("stays readable, says why nothing can be changed and offers no change", async () => {
    setup({ issue: archived, settings: { provider: "youtrack" }, comments: [mine] });
    server.use(http.get("/api/issues/DEMO-5/attachments", () =>
      json({ attachments: [], canUpload: false, limits: { maxFileBytes: 1024, maxCardBytes: 4096, maxCardFiles: 10 } })));
    const { container } = await open();
    const note = await region("This card is read-only");
    expect(within(note).getByRole("link", { name: "Open SHOP in YouTrack" })).toHaveAttribute("href", "https://yt.example/issues/SHOP");
    expect(within(note).getByRole("link", { name: "Tracker settings" })).toHaveAttribute("href", "/projects/p1/tracker");
    const details = await region("Details");
    for (const text of ["To do", "Normal", "anna.k", "Waits for the bank", /1 hr,? 30 min|1h 30m/]) expect(within(details).getByText(text)).toBeInTheDocument();
    expect(await within(details).findByText("ui")).toBeInTheDocument();
    expect(await screen.findByText("Use the new badge")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /DEMO-9/ })).toBeInTheDocument();
    expect(within(await region("Agent")).getByText(/come from YouTrack/)).toBeInTheDocument();
    const main = within(screen.getByRole("main"));
    expect(main.queryAllByRole("button").map((b) => b.textContent)).toEqual([]);
    expect([...main.queryAllByRole("textbox"), ...main.queryAllByRole("combobox")]).toEqual([]);
    await expectAccessible(container);
  });

  it("keeps a comment being written when the project switches, and says why it is not sent", async () => {
    const user = userEvent.setup();
    const { change } = setup();
    server.use(http.post("/api/issues/DEMO-5/comments", () => {
      change(archived);
      return apiError(409, "not_local_tracker");
    }));
    await open();
    await fill(user, await screen.findByLabelText("Add a comment"), "A long thought");
    await user.click(screen.getByRole("button", { name: "Comment" }));
    expect(await screen.findByText(/switched to YouTrack/)).toBeInTheDocument();
    await region("This card is read-only");
    expect(screen.getByLabelText("Add a comment")).toHaveValue("A long thought");
  });

  it("keeps the draft of a field when the project switches", async () => {
    const user = userEvent.setup();
    const { change } = setup({ issue: { blockedNote: "Waits" } });
    server.use(http.patch("/api/issues/DEMO-5", () => {
      change({ ...archived, blockedNote: "Waits" });
      return apiError(409, "not_local_tracker");
    }));
    await open();
    const details = await region("Details");
    await fill(user, within(details).getByLabelText("Why it is blocked"), " for the bank");
    await user.click(within(details).getByRole("button", { name: "Save" }));
    await region("This card is read-only");
    expect(within(details).getByLabelText("Why it is blocked")).toHaveValue("Waits for the bank");
    expect(within(details).getByText(/switched to YouTrack/)).toBeInTheDocument();
    expect(within(details).queryByRole("combobox")).not.toBeInTheDocument();
  });
});

describe("deleting", () => {
  it("names the card, explains a running task, then deletes the version seen", async () => {
    const user = userEvent.setup();
    const { sent } = setup();
    server.use(http.delete("/api/issues/DEMO-5", () => apiError(409, "active_task"), { once: true }));
    await open();
    const more = screen.getByRole("button", { name: "More actions for DEMO-5" });
    await user.click(more);
    await user.click(screen.getByRole("menuitem", { name: "Delete card" }));
    const dialog = screen.getByRole("alertdialog", { name: "Delete DEMO-5?" });
    await user.click(within(dialog).getByRole("button", { name: "Delete card" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("The agent is still working on this card.");
    await user.click(within(dialog).getByRole("button", { name: "Delete card" }));
    await expectStatus("DEMO-5 deleted.");
    expect(sent.deletes).toEqual(["?version=4"]);
  });
});
