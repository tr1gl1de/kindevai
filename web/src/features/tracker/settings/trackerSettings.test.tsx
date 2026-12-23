// KIN-248: the project's Tracker tab — the source of tasks (built-in board or YouTrack) and its switch, the project
// key, the board's columns, the auto-run column and where cards go as the agent works; read-only for members.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { beforeEach, describe, expect, it } from "vitest";
import type { Me, Project, TaskList, TaskListItem, TrackerSettings, TrackerSettingsRequest } from "../../../api/types";
import type { Locale } from "../../../i18n";
import { primaryOverflow } from "../../../test/hierarchy";
import { apiError, json, owner, server } from "../../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../../test/render";

const web: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-12-01T10:00:00Z" };
const bob: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };

const defaults = (): TrackerSettings => ({
  projectId: "p1",
  provider: "local",
  key: "WEB",
  keyLocked: false,
  version: 11,
  stateMap: {},
  defaultStateMap: {
    CREATED: "todo", ANALYZING: "in_progress", READY: "in_progress", AWAITING_APPROVAL: "in_progress", RUNNING: "in_progress",
    VERIFYING: "review", BLOCKED: "blocked", FAILED: "blocked", COMPLETED: "done",
  },
  columns: [
    { id: "c1", name: "Backlog", position: 0, category: "backlog", count: 0 },
    { id: "c2", name: "To do", position: 1, category: "todo", count: 0 },
    { id: "c3", name: "In progress", position: 2, category: "in_progress", wipLimit: 2, count: 0 },
    { id: "c4", name: "Review", position: 3, category: "review", count: 0 },
    { id: "c5", name: "Blocked", position: 4, category: "blocked", count: 0 },
    { id: "c6", name: "Done", position: 5, category: "done", count: 0 },
  ],
});

const task = (id: string, title: string, state: TaskListItem["state"]): TaskListItem => ({
  id, projectId: "p1", title, state, planRevision: 1, createdAt: "2026-12-01T10:00:00Z", updatedAt: "2026-12-01T10:00:00Z",
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
});

/** A small tracker API: PUT checks the settings token and answers with the new settings, like the server. */
let current: TrackerSettings;
let tasks: TaskListItem[];
let puts: TrackerSettingsRequest[];
let binding: object | null;

beforeEach(() => {
  current = defaults();
  tasks = [];
  puts = [];
  binding = null;
});

function apply(req: TrackerSettingsRequest): TrackerSettings {
  let n = 0;
  return {
    ...current, provider: req.provider, key: req.key, version: current.version + 1, autoRunColumnId: req.autoRunColumnId,
    stateMap: req.stateMap ?? {},
    columns: req.columns.map((c, position) => ({
      id: c.id ?? `new${++n}`, name: c.name, category: c.category, position, wipLimit: c.wipLimit,
      count: current.columns.find((x) => x.id === c.id)?.count ?? 0,
    })),
  };
}

async function open({ me = owner, project = web, locale = "en", path = "/projects/p1/tracker" }: { me?: Me; project?: Project; locale?: Locale; path?: string } = {}) {
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/projects/p1", () => json(project)),
    http.get("/api/tasks", () => json<TaskList>({ tasks, total: { ms: 0, status: "none" } })),
    http.get("/api/projects/p1/youtrack", () =>
      json({ connected: true, binding, status: "ok", lastPolledAt: null, recent: [] })),
    http.get("/api/projects/p1/tracker", () => json(current)),
    http.put("/api/projects/p1/tracker", async ({ request }) => {
      const req = (await request.json()) as TrackerSettingsRequest;
      puts.push(req);
      if (req.version !== current.version) return apiError(409, "conflict");
      current = apply(req);
      return json(current);
    }),
  );
  const r = await renderApp(path, locale);
  await screen.findByRole("heading", { level: 2, name: locale === "ru" ? "Трекер задач" : "Task tracker" });
  return r;
}

/** The board settings are folded: their row is what one opens. */
const boardRow = async (name = "Board settings") => (await screen.findByRole("heading", { level: 3, name })).closest("summary")!;
async function columnsForm(name?: string) {
  await userEvent.click(await boardRow(name));
  return screen.findByRole("form", { name: name ?? "Board settings" });
}
const column = (name: string) => screen.getByRole("listitem", { name: new RegExp(`^Column \\d+: ${name}$`) });
const order = () => screen.getAllByRole("listitem", { name: /^Column \d+:/ }).map((li) => li.getAttribute("aria-label")?.replace(/^Column \d+: /, ""));
const save = () => screen.getByRole("button", { name: "Save board settings" });

describe("a new project's tracker (KIN-248)", () => {
  it("starts on the built-in board with the six default columns", async () => {
    const { container } = await open();
    const local = await screen.findByRole("region", { name: "Built-in board" });
    expect(within(local).getByText("In use")).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "YouTrack" })).getByRole("button", { name: "Switch to YouTrack" })).toBeEnabled();
    await columnsForm();
    expect(order()).toEqual(["Backlog", "To do", "In progress", "Review", "Blocked", "Done"]);
    expect(within(column("In progress")).getByLabelText("WIP limit")).toHaveValue("2");
    expect(screen.getByLabelText("Project key")).toHaveValue("WEB");
    expect(primaryOverflow(container)).toEqual([]);
    await expectAccessible(container);
  });

  it("is announced on the create form", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/projects");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Create project" })); // the empty state's action
    expect(await screen.findByText(/starts on the built-in board/)).toBeInTheDocument();
  });

  it("shows the default column names in Russian and stores them unchanged", async () => {
    const { container } = await open({ locale: "ru" });
    await columnsForm("Настройки доски");
    const names = screen.getAllByRole("listitem", { name: /^Колонка \d+:/ }).map((li) => li.getAttribute("aria-label"));
    expect(names).toEqual(["Колонка 1: Бэклог", "Колонка 2: К выполнению", "Колонка 3: В работе", "Колонка 4: Ревью", "Колонка 5: Заблокировано", "Колонка 6: Готово"]);
    await expectAccessible(container);
    const user = userEvent.setup();
    const key = screen.getByLabelText("Ключ проекта");
    await user.clear(key);
    await fill(user, key, "shop");
    await user.click(screen.getByRole("button", { name: "Сохранить настройки доски" }));
    await waitFor(() => expect(puts).toHaveLength(1));
    expect(puts[0]!.key).toBe("SHOP");
    expect(puts[0]!.columns.map((c) => c.name)).toEqual(["Backlog", "To do", "In progress", "Review", "Blocked", "Done"]);
  });
});

describe("switching the provider (KIN-248)", () => {
  it("says before confirming that no data is moved, then switches", async () => {
    current.columns[0]!.count = 3;
    await open();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Switch to YouTrack" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Switch to YouTrack?" });
    expect(dialog).toHaveTextContent(/No data is transferred/);
    expect(dialog).toHaveTextContent(/3 cards stay on the built-in board/);
    expect(dialog).toHaveTextContent(/No YouTrack project is linked yet/);
    expect(puts).toHaveLength(0);
    await user.click(within(dialog).getByRole("button", { name: "Switch to YouTrack" }));
    await expectStatus("The project now takes its tasks from YouTrack.");
    expect(puts[0]).toMatchObject({ version: 11, provider: "youtrack", key: "WEB" });
    expect(within(screen.getByRole("region", { name: "YouTrack" })).getByText("In use")).toBeInTheDocument();
    expect(screen.getByText(/No YouTrack project is linked yet, so no tasks arrive/)).toBeInTheDocument();
  });

  it("warns that a linked YouTrack project is not used and offers the switch", async () => {
    binding = { shortName: "KIN", triggerTag: "kindevai", autoPlan: false, states: {} };
    const first = await open();
    const notice = await screen.findByRole("region", { name: "YouTrack is linked but not used" });
    expect(notice).toHaveTextContent(/nothing is written to YouTrack until you switch/);
    const user = userEvent.setup();
    await user.click(within(notice).getByRole("button", { name: "Switch to YouTrack" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Switch to YouTrack" }));
    await expectStatus("The project now takes its tasks from YouTrack.");
    expect(screen.queryByRole("region", { name: "YouTrack is linked but not used" })).not.toBeInTheDocument();
    first.unmount();

    current = defaults();
    await open({ me: bob, project: { ...web, myRole: "member" }, locale: "ru" });
    const ru = await screen.findByRole("region", { name: "YouTrack привязан, но не используется" });
    expect(within(ru).queryByRole("button")).not.toBeInTheDocument();
  });

  it("shows the board settings as text while the project uses YouTrack (KIN-261)", async () => {
    current.provider = "youtrack";
    await open();
    expect(await screen.findByRole("button", { name: "Switch to the built-in board" })).toBeEnabled();
    expect(screen.getByText(/read-only until the project returns to it/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save board settings" })).not.toBeInTheDocument();
    expect(screen.queryByText("Only the Owner and project admins change these settings.")).not.toBeInTheDocument();
    expect(screen.getByRole("table")).toBeInTheDocument();
  });

  it("cancels without a request", async () => {
    current.provider = "youtrack";
    binding = { shortName: "KIN", triggerTag: "kindevai", autoPlan: false, states: {} };
    await open();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Switch to the built-in board" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Switch to the built-in board?" });
    expect(dialog).toHaveTextContent(/No data is transferred/);
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(puts).toHaveLength(0);
  });

  it("lists the active tasks that prevent the switch and does not switch", async () => {
    tasks = [task("t1", "Fix VAT rounding", "RUNNING"), task("t2", "Add export", "AWAITING_APPROVAL"), task("t3", "Old one", "COMPLETED")];
    const { container } = await open();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Switch to YouTrack" }));
    const blocked = await screen.findByRole("region", { name: "2 active tasks prevent the switch" });
    expect(within(blocked).getByRole("link", { name: "Fix VAT rounding" })).toHaveAttribute("href", "/tasks/t1");
    expect(within(blocked).getByRole("link", { name: "Add export" })).toBeInTheDocument();
    expect(within(blocked).queryByText("Old one")).not.toBeInTheDocument();
    expect(within(blocked).getByRole("heading")).toHaveFocus();
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(puts).toHaveLength(0);
    await expectAccessible(container);
  });

  it("says that a task whose machine is off waits for a person (KIN-590)", async () => {
    tasks = [{ ...task("t1", "Fix VAT rounding", "BLOCKED"), blockReason: "runner" }];
    server.use(http.get("/api/blockers", () => json({ generatedAt: "2026-12-15T10:00:00Z", truncated: false, summary: { total: 1, mine: 1, byKind: {}, byWho: {} },
      blockers: [{ id: "b1", kind: "runner_offline", projectId: "p1", projectName: "Web", taskId: "t1", taskState: "BLOCKED", title: "x", who: { kind: "owner" }, action: "open_runner", where: { href: "/tasks/t1" }, impact: 1, actionable: true, since: "2026-12-15T09:00:00Z" }] })));
    await open();
    await userEvent.setup().click(await screen.findByRole("button", { name: "Switch to YouTrack" }));
    const blocked = await screen.findByRole("region", { name: "1 active task prevents the switch" });
    expect(await within(blocked).findByText("Waiting for you")).toBeInTheDocument();
  });

  it("shows the tasks when one started between the question and the confirmation (409)", async () => {
    await open();
    server.use(http.put("/api/projects/p1/tracker", () => apiError(409, "active_tasks")));
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Switch to YouTrack" }));
    const dialog = await screen.findByRole("alertdialog");
    tasks = [task("t9", "Just started", "ANALYZING")];
    await user.click(within(dialog).getByRole("button", { name: "Switch to YouTrack" }));
    const blocked = await screen.findByRole("region", { name: "1 active task prevents the switch" });
    expect(await within(blocked).findByRole("link", { name: "Just started" })).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Built-in board" })).getByText("In use")).toBeInTheDocument();
  });

  it("waits for unsaved board settings", async () => {
    await open();
    const user = userEvent.setup();
    await columnsForm();
    await fill(user, screen.getByLabelText("Project key"), "X");
    expect(screen.getByRole("button", { name: "Switch to YouTrack" })).toBeDisabled();
    expect(screen.getByText("Save or discard the changes below before switching.")).toBeInTheDocument();
  });
});

describe("the board settings (KIN-248)", () => {
  it("adds, renames, reorders and deletes columns, and saves them with the settings token", async () => {
    const { container } = await open();
    const user = userEvent.setup();
    await columnsForm();

    await user.click(within(column("Review")).getByRole("button", { name: "Move Review up" }));
    expect(order()).toEqual(["Backlog", "To do", "Review", "In progress", "Blocked", "Done"]);
    expect(within(column("Review")).getByRole("button", { name: "Move Review up" })).toHaveFocus();
    expect(screen.getByText("Review is now column 3 of 6.")).toBeInTheDocument();
    expect(within(column("Backlog")).getByRole("button", { name: "Move Backlog up" })).toBeDisabled();
    expect(within(column("Done")).getByRole("button", { name: "Move Done down" })).toBeDisabled();

    const name = within(column("In progress")).getByLabelText("Name");
    await user.clear(name);
    await fill(user, name, "Doing");
    await user.click(within(column("Backlog")).getByRole("button", { name: "Delete Backlog" }));
    expect(order()).toEqual(["To do", "Review", "Doing", "Blocked", "Done"]);
    expect(column("To do").querySelector("summary")).toHaveFocus();

    await user.click(screen.getByRole("button", { name: "Add column" }));
    const added = screen.getAllByRole("listitem", { name: /^Column \d+:/ }).at(-1)!;
    expect(within(added).getByLabelText("Name")).toHaveFocus();
    await user.paste("QA");
    await user.selectOptions(within(added).getByLabelText("Category"), "review");
    await fill(user, within(added).getByLabelText("WIP limit"), "4");
    await expectAccessible(container);
    expect(primaryOverflow(container)).toEqual([]);

    await user.click(save());
    await expectStatus("Board settings saved.");
    expect(puts).toHaveLength(1);
    expect(puts[0]).toEqual({
      version: 11, provider: "local", key: "WEB", stateMap: {},
      columns: [
        { id: "c2", name: "To do", category: "todo" },
        { id: "c4", name: "Review", category: "review" },
        { id: "c3", name: "Doing", category: "in_progress", wipLimit: 2 },
        { id: "c5", name: "Blocked", category: "blocked" },
        { id: "c6", name: "Done", category: "done" },
        { name: "QA", category: "review", wipLimit: 4 },
      ],
    });
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
  });

  it("is folded to a summary, with a row for each column, and shows unsaved input and errors (KIN-589)", async () => {
    current.columns[2]!.count = 3;
    const { container } = await open();
    const user = userEvent.setup();
    const row = await boardRow();
    expect(row).toHaveTextContent("6 columns, key WEB");
    expect(row.closest("details")).not.toHaveAttribute("open");
    await expectAccessible(container);
    await columnsForm();
    const progress = column("In progress").querySelector("details")!;
    expect(progress).not.toHaveAttribute("open");
    expect(progress.querySelector("summary")).toHaveTextContent("In progress3 cards, limit 2");
    await user.click(progress.querySelector("summary")!);
    const wip = within(progress).getByLabelText("WIP limit");
    await user.clear(wip);
    await fill(user, wip, "0");
    // Folded again, the rows still say what waits; a refused save opens the field that is wrong.
    await user.click(progress.querySelector("summary")!);
    await user.click(row);
    expect(progress).not.toHaveAttribute("open");
    expect(row).toHaveTextContent("Unsaved changes");
    await user.click(row);
    await user.click(save());
    expect(progress).toHaveAttribute("open");
    expect(wip).toHaveFocus();
    expect(puts).toHaveLength(0);
  });

  it("keeps a column with cards and the last Done column", async () => {
    current.columns[0]!.count = 2;
    await open();
    const user = userEvent.setup();
    await columnsForm();
    expect(within(column("Backlog")).getByRole("button", { name: "Delete Backlog" })).toBeDisabled();
    expect(within(column("Backlog")).getByText("2 cards")).toBeInTheDocument();

    await user.click(within(column("Done")).getByRole("button", { name: "Delete Done" }));
    await user.click(save());
    expect(await screen.findByText("Keep at least one column of the Done category: finished work goes there.")).toBeInTheDocument();
    expect(puts).toHaveLength(0);
  });

  it("explains a column that got cards meanwhile (409)", async () => {
    await open();
    const user = userEvent.setup();
    await columnsForm();
    await user.click(within(column("Backlog")).getByRole("button", { name: "Delete Backlog" }));
    server.use(http.put("/api/projects/p1/tracker", () => apiError(409, "column_not_empty")));
    await user.click(save());
    expect(await screen.findByText(/A column you deleted has cards now/)).toBeInTheDocument();
  });

  it("validates the key, names and WIP limits before sending, and focuses the first error", async () => {
    await open();
    const user = userEvent.setup();
    await columnsForm();
    const key = screen.getByLabelText("Project key");
    await user.clear(key);
    await fill(user, key, "1");
    await user.clear(within(column("To do")).getByLabelText("Name"));
    await fill(user, within(column("Review")).getByLabelText("WIP limit"), "0");
    await user.click(save());
    expect(await screen.findByText("Use 2–10 characters: A–Z and digits, starting with a letter.")).toBeInTheDocument();
    expect(screen.getByText("Use 1–40 characters.")).toBeInTheDocument();
    expect(screen.getByText("Enter a whole number from 1 to 9999, or leave it empty.")).toBeInTheDocument();
    expect(key).toHaveFocus();
    expect(puts).toHaveLength(0);
  });

  it("shows a taken key at its field and locks the key once there are cards", async () => {
    const first = await open();
    const user = userEvent.setup();
    await columnsForm();
    server.use(http.put("/api/projects/p1/tracker", () => apiError(409, "key_taken")));
    const key = screen.getByLabelText("Project key");
    await fill(user, key, "X");
    await user.click(save());
    expect(await screen.findByText("Another project already uses this key.")).toBeInTheDocument();
    expect(key).toHaveFocus();
    first.unmount();

    current.keyLocked = true;
    await open();
    await columnsForm();
    expect(screen.getByLabelText("Project key")).toBeDisabled();
    expect(screen.getByText(/The key is fixed/)).toBeInTheDocument();
  });

  it("drops an edited key when the first card fixes it meanwhile", async () => {
    await open();
    const user = userEvent.setup();
    await columnsForm();
    await fill(user, screen.getByLabelText("Project key"), "X");
    server.use(http.put("/api/projects/p1/tracker", () => {
      current = { ...current, keyLocked: true };
      return apiError(409, "key_locked");
    }));
    await user.click(save());
    expect(await screen.findByRole("alert")).toHaveTextContent(/The key is fixed/);
    await waitFor(() => expect(screen.getByLabelText("Project key")).toBeDisabled());
    expect(screen.getByLabelText("Project key")).toHaveValue("WEB");
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
  });

  it("keeps the edits on a conflict and loads the current settings on request", async () => {
    await open();
    const user = userEvent.setup();
    await columnsForm();
    const name = within(column("Review")).getByLabelText("Name");
    await user.clear(name);
    await fill(user, name, "Mine");
    current = { ...current, version: 99, columns: current.columns.map((c) => (c.id === "c4" ? { ...c, name: "Theirs" } : c)) };
    await user.click(save());
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(/Someone else changed these settings/);
    expect(column("Mine")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Load the current settings" }));
    expect(column("Theirs")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
  });

  it("maps task states to categories, showing the column a card goes to", async () => {
    current.columns[3]!.name = "QA";
    await open();
    const user = userEvent.setup();
    await columnsForm();
    const verifying = screen.getByLabelText("The changes are checked and merged");
    expect(verifying).toHaveDisplayValue("Review → QA");
    expect(screen.getByLabelText("Cancelled")).toHaveDisplayValue("Leave the card where it is");
    await user.selectOptions(verifying, "in_progress");
    await user.selectOptions(screen.getByLabelText("Cancelled"), "backlog");
    await user.click(save());
    await waitFor(() => expect(puts[0]?.stateMap).toEqual({ VERIFYING: "in_progress", CANCELLED: "backlog" }));
    // Back to the default: the override is dropped, not stored.
    await expectStatus("Board settings saved.");
    await user.selectOptions(screen.getByLabelText("The changes are checked and merged"), "review");
    await user.click(save());
    await waitFor(() => expect(puts[1]?.stateMap).toEqual({ CANCELLED: "backlog" }));
  });

  it("chooses the auto-run column and clears it when that column is deleted", async () => {
    await open();
    const user = userEvent.setup();
    await columnsForm();
    const auto = screen.getByLabelText("Start the agent from a column");
    expect(auto).toHaveDisplayValue("Off: start agents by hand");
    await user.selectOptions(auto, "To do");
    await user.click(save());
    await waitFor(() => expect(puts[0]?.autoRunColumnId).toBe("c2"));
    await expectStatus("Board settings saved.");
    await user.click(within(column("To do")).getByRole("button", { name: "Delete To do" }));
    expect(auto).toHaveDisplayValue("Off: start agents by hand");
    await user.click(save());
    await waitFor(() => expect(puts).toHaveLength(2));
    expect(puts[1]!.autoRunColumnId).toBeUndefined();
  });
});

describe("the tracker for a member (KIN-248)", () => {
  it("shows everything read-only", async () => {
    current.autoRunColumnId = "c2";
    const { container } = await open({ me: bob, project: { ...web, myRole: "member" } });
    expect(await screen.findByText("Only the Owner and project admins change these settings.")).toBeInTheDocument();
    expect(screen.getByRole("table", { name: "Board columns" })).toBeInTheDocument();
    expect(screen.getByText("WEB")).toBeInTheDocument();
    const panel = screen.getByRole("tabpanel");
    expect(within(panel).queryByRole("textbox")).not.toBeInTheDocument();
    expect(within(panel).queryByRole("combobox")).not.toBeInTheDocument();
    expect(within(panel).queryByRole("button", { name: /Switch|Save|Delete|Move|Add/ })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("offers a retry when the settings do not load", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/projects/p1", () => json(web)),
      http.get("/api/projects/p1/tracker", () => apiError(500, "internal")));
    await renderApp("/projects/p1/tracker");
    expect(await screen.findByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});
