// KIN-245: the kanban board page — columns and cards from the board API, keyboard and menu moves with the right
// neighbours, optimistic moves that go back on 409, filters in the URL, WIP warnings, quick create, ETag polling.
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { Board, Me, Member, MoveIssueRequest, Project, QueueItem } from "../../../api/types";
import { apiError, json, owner, server } from "../../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../../test/render";
import { stubMotion } from "../../../test/motion";
import { stubViewport } from "../../../test/viewport";
import { fetchBoard } from "./api";
import { boardFixture, card } from "./fixtures";
import { columnCards, moveTo } from "./model";

const project: Project = { id: "p1", slug: "demo", name: "Demo", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };
const members: Member[] = [{ userId: "u2", login: "anna.k", role: "member" }];

/** Where the server puts a moved card: after afterId, before beforeId, else at the end. */
function serverMove(b: Board, cardId: string, req: MoveIssueRequest): Board {
  const list = columnCards(b, req.columnId).filter((c) => c.id !== cardId);
  const i = req.afterId ? list.findIndex((c) => c.id === req.afterId) + 1 : req.beforeId ? list.findIndex((c) => c.id === req.beforeId) : list.length;
  const moved = moveTo(b, cardId, req.columnId, i);
  return { ...moved, version: b.version + 1, issues: moved.issues.map((c) => (c.id === cardId ? { ...c, version: c.version + 1 } : c)) };
}

function setup({ board: initial = boardFixture(), me = owner, proj = project, holdMoves }: { board?: Board; me?: Me; proj?: Project; holdMoves?: Promise<void> } = {}) {
  let board = initial;
  const queries: string[] = [];
  const moves: { key: string; body: MoveIssueRequest }[] = [];
  const creates: unknown[] = [];
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([proj])),
    http.get("/api/projects/p1", () => json(proj)),
    http.get("/api/projects/p1/members", () => json(members)),
    http.get("/api/projects/p1/board", ({ request }) => {
      queries.push(new URL(request.url).search);
      return json(board);
    }),
    http.post("/api/issues/:key/move", async ({ params, request }) => {
      const body = (await request.json()) as MoveIssueRequest;
      moves.push({ key: String(params.key), body });
      await holdMoves;
      const c = board.issues.find((x) => x.key === params.key)!;
      board = serverMove(board, c.id, body);
      return json({ ...c, columnId: body.columnId, version: c.version + 1, projectId: "p1", description: "", createdAt: c.updatedAt,
        links: [], canRun: true, canManage: true });
    }),
    http.post("/api/projects/p1/issues", async ({ request }) => {
      creates.push(await request.json());
      return json({ ...card({ id: "c5", columnId: "todo", title: "New one" }), projectId: "p1", description: "", createdAt: "2026-12-01T09:00:00Z",
        links: [], canRun: true, canManage: true }, 201);
    }),
  );
  return { queries, moves, creates };
}

const boardEl = () => document.querySelector<HTMLElement>(".board-grid")!;
const column = (name: string) => within(boardEl()).getByRole("region", { name });
const columnNames = () => within(boardEl()).getAllByRole("heading", { level: 2 }).map((h) => h.textContent);
const cardsOf = (name: string) =>
  within(within(column(name)).getByRole("list", { name })).queryAllByRole("listitem").filter((li) => li.classList.contains("board-card"));
const keysOf = (name: string) => cardsOf(name).map((li) => li.querySelector(".board-card-key")?.textContent);

describe("board page", () => {
  it("shows the columns in order with translated default names, counts and the cards' fields", async () => {
    setup();
    const { container } = await renderApp("/projects/p1/board");
    expect(await screen.findByRole("heading", { level: 1, name: "Demo board" })).toBeInTheDocument();
    await screen.findByRole("region", { name: "To do" });
    expect(columnNames()).toEqual(["Backlog", "To do", "In progress"]);
    expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-2", "DEMO-3"]);
    const login = cardsOf("To do")[1]!;
    expect(within(login).getByText("High")).toBeInTheDocument();
    // KIN-685: labels and the estimate are on the card's own page.
    expect(within(login).queryByText("ui")).not.toBeInTheDocument();
    expect(within(login).queryByText(/Estimate/)).not.toBeInTheDocument();
    expect(within(login).getByText("Assigned to the agent")).toBeInTheDocument();
    expect(within(cardsOf("To do")[2]!).getByText("Blocked by DEMO-4")).toBeInTheDocument();
    expect(within(cardsOf("To do")[2]!).getByText("Assigned to anna.k")).toBeInTheDocument();
    expect(within(cardsOf("In progress")[0]!).getByText("In progress")).toBeInTheDocument();
    expect(within(column("Backlog")).getByText("No cards here yet.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("renames nothing a project renamed and translates default column names in Russian", async () => {
    const b = boardFixture();
    b.columns[0] = { ...b.columns[0]!, name: "Ideas" };
    setup({ board: b });
    await renderApp("/projects/p1/board", "ru");
    expect(await screen.findByRole("heading", { level: 2, name: "К выполнению" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "Ideas" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "В работе" })).toBeInTheDocument();
  });

  it("warns about a column over its WIP limit without blocking a move into it", async () => {
    const b = boardFixture();
    b.columns[2] = { ...b.columns[2]!, count: 2 };
    b.issues.push(card({ id: "c6", columnId: "doing", rank: "b" }));
    const { moves } = setup({ board: b });
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    const doing = await screen.findByRole("region", { name: "In progress" });
    expect(within(doing).getByText(/Over WIP limit/)).toBeInTheDocument();
    expect(within(doing).getByText("2 cards, WIP limit 1")).toBeInTheDocument();
    await user.click(within(cardsOf("To do")[0]!).getByRole("button", { name: "Actions for DEMO-1" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to In progress" }));
    await waitFor(() => expect(moves).toEqual([{ key: "DEMO-1", body: { columnId: "doing", afterId: "c6", version: 1 } }]));
    await expectStatus("DEMO-1 moved to In progress.");
  });

  it("is a read-only archive in a YouTrack project: cards to read, where the tasks are, nothing to change", async () => {
    setup({ board: boardFixture({ provider: "youtrack", youtrackProject: { key: "SHOP", href: "https://yt.example/issues/SHOP" } }) });
    const { container } = await renderApp("/projects/p1/board?archive=1");
    const note = await screen.findByRole("region", { name: "This board is read-only" });
    expect(within(note).getByRole("link", { name: "Open SHOP in YouTrack" })).toHaveAttribute("href", "https://yt.example/issues/SHOP");
    expect(within(note).getByRole("link", { name: "Tracker settings" })).toHaveAttribute("href", "/projects/p1/tracker");
    await screen.findByRole("region", { name: "To do" });
    expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-2", "DEMO-3"]);
    expect(screen.getByRole("link", { name: "Set up CI" })).toHaveAttribute("href", "/issues/DEMO-1");
    expect(within(boardEl()).queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByText(/Drag a card|can move and create cards/)).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows the archive's note together with its cards, so nothing moves while the page loads (KIN-278)", async () => {
    setup({ board: boardFixture({ provider: "youtrack" }) });
    let answer = () => {};
    const held = new Promise<void>((r) => (answer = r));
    let asked = false;
    server.use(http.get("/api/agent-queues", () => {
      asked = true;
      return held.then(() => apiError(500, "internal"));
    }));
    await renderApp("/projects/p1/board?archive=1");
    await waitFor(() => expect(asked).toBe(true));
    expect(screen.queryByRole("region", { name: "This board is read-only" })).not.toBeInTheDocument();
    answer();
    expect(await screen.findByRole("region", { name: "To do" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "This board is read-only" })).toBeInTheDocument();
  });

  it("explains the archive in Russian, also without a linked YouTrack project", async () => {
    setup({ board: boardFixture({ provider: "youtrack" }) });
    await renderApp("/projects/p1/board?archive=1", "ru");
    const note = await screen.findByRole("region", { name: "Доска только для чтения" });
    expect(within(note).getAllByRole("link")).toHaveLength(1);
    expect(within(note).getByRole("link", { name: "Настройки трекера" })).toBeInTheDocument();
  });

  it("says why a card is not created when the project has just switched to YouTrack", async () => {
    setup();
    server.use(http.post("/api/projects/p1/issues", () => apiError(409, "not_local_tracker")));
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await user.click(await screen.findByRole("button", { name: "Add card to To do" }));
    await fill(user, await screen.findByLabelText("Title"), "Late");
    await user.click(screen.getByRole("button", { name: "Create card" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/switched to YouTrack/);
  });

  it("moves a card with the keyboard: Space picks it up, arrows move it, Space drops it with the right neighbours", async () => {
    const { moves } = setup();
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    const handle = await screen.findByRole("button", { name: "Move DEMO-3" });
    handle.focus();
    await user.keyboard(" ");
    expect(handle).toHaveAttribute("aria-pressed", "true");
    await waitFor(() => expect(screen.getByText(/Picked up DEMO-3\. To do, position 3 of 3/)).toBeInTheDocument());
    await user.keyboard("{ArrowUp}");
    expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-3", "DEMO-2"]);
    expect(screen.getByRole("button", { name: "Move DEMO-3" })).toHaveFocus();
    await user.keyboard(" ");
    await waitFor(() => expect(moves).toEqual([{ key: "DEMO-3", body: { columnId: "todo", afterId: "c1", beforeId: "c2", version: 1 } }]));
    expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-3", "DEMO-2"]);
  });

  it("moves a card to the next column with the arrow keys and cancels with Escape", async () => {
    const { moves } = setup();
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    const handle = await screen.findByRole("button", { name: "Move DEMO-1" });
    handle.focus();
    await user.keyboard(" {ArrowRight}");
    expect(keysOf("In progress")).toEqual(["DEMO-1", "DEMO-4"]);
    await user.keyboard("{Escape}");
    expect(keysOf("In progress")).toEqual(["DEMO-4"]);
    expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-2", "DEMO-3"]);
    await waitFor(() => expect(screen.getByText(/Move cancelled\. DEMO-1 is back in To do/)).toBeInTheDocument());

    screen.getByRole("button", { name: "Move DEMO-1" }).focus();
    await user.keyboard(" {ArrowRight}{ArrowDown} ");
    await waitFor(() => expect(moves).toEqual([{ key: "DEMO-1", body: { columnId: "doing", afterId: "c4", version: 1 } }]));
    expect(keysOf("In progress")).toEqual(["DEMO-4", "DEMO-1"]);
  });

  it("puts the card back and says why when the move conflicts (409)", async () => {
    setup();
    server.use(http.post("/api/issues/:key/move", () => apiError(409, "conflict")));
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await user.click(await screen.findByRole("button", { name: "Actions for DEMO-1" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to Backlog" }));
    await expectStatus(/DEMO-1 was changed by someone else, so it went back/);
    expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-2", "DEMO-3"]);
    expect(keysOf("Backlog")).toEqual([]);
  });

  it("asks before cancelling the agent's task when the move needs it (409 active_task), then resends with cancelTask", async () => {
    const { moves } = setup();
    let first = true;
    server.use(
      http.post("/api/issues/:key/move", async ({ request }) => {
        const body = (await request.json()) as MoveIssueRequest;
        moves.push({ key: "DEMO-4", body });
        if (first) {
          first = false;
          return apiError(409, "active_task");
        }
        return json({ ...boardFixture().issues[3]!, columnId: body.columnId, version: 2 });
      }),
    );
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await user.click(await screen.findByRole("button", { name: "Actions for DEMO-4" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to To do" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel the agent's task for DEMO-4?" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel task and move" }));
    await waitFor(() => expect(moves).toHaveLength(2));
    expect(moves[1]!.body).toEqual({ columnId: "todo", afterId: "c3", version: 1, cancelTask: true });
  });

  it("sends quick moves of one card in order, each with the version the last one returned", async () => {
    let release = () => {};
    const { moves } = setup({ holdMoves: new Promise<void>((r) => (release = r)) });
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    const choose = async (item: string) => {
      await user.click(await screen.findByRole("button", { name: "Actions for DEMO-1" }));
      await user.click(screen.getByRole("menuitem", { name: item }));
    };
    await choose("Move to In progress");
    await choose("Move to Backlog");
    expect(keysOf("Backlog")).toEqual(["DEMO-1"]); // shown at once, while the first move is still on its way
    await waitFor(() => expect(moves).toHaveLength(1));
    release();
    await waitFor(() => expect(moves).toHaveLength(2));
    expect(moves.map((m) => [m.body.columnId, m.body.version])).toEqual([["doing", 1], ["backlog", 2]]);
    await waitFor(() => expect(keysOf("Backlog")).toEqual(["DEMO-1"]));
  });

  it("keeps the focus on the card after a drop in another column, a cancelled move and a refused one", async () => {
    setup();
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    const handle = () => screen.getByRole("button", { name: "Move DEMO-1" });
    (await screen.findByRole("button", { name: "Move DEMO-1" })).focus();
    await user.keyboard(" {ArrowRight}{Escape}");
    expect(handle()).toHaveFocus();
    await user.keyboard(" {ArrowRight} ");
    expect(keysOf("In progress")).toEqual(["DEMO-1", "DEMO-4"]); // no jump back before the server answers
    expect(handle()).toHaveFocus();
    await expectStatus("DEMO-1 moved to In progress.");
    expect(handle()).toHaveFocus();
    server.use(http.post("/api/issues/:key/move", () => apiError(409, "conflict")));
    await user.keyboard(" {ArrowLeft} ");
    await expectStatus(/DEMO-1 was changed by someone else/);
    await waitFor(() => expect(keysOf("In progress")).toEqual(["DEMO-1", "DEMO-4"]));
    expect(handle()).toHaveFocus();
  });

  it("puts back only the refused card when another move is waiting", async () => {
    setup();
    let release = () => {};
    const held = new Promise<void>((r) => (release = r));
    let releaseSecond = () => {};
    const second = new Promise<void>((r) => (releaseSecond = r));
    server.use(
      http.post("/api/issues/:key/move", async ({ params }) => {
        await (params.key === "DEMO-1" ? held : second);
        return apiError(409, "conflict");
      }),
    );
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    for (const key of ["DEMO-1", "DEMO-2"]) {
      await user.click(await screen.findByRole("button", { name: `Actions for ${key}` }));
      await user.click(screen.getByRole("menuitem", { name: "Move to Backlog" }));
    }
    await waitFor(() => expect(keysOf("Backlog")).toEqual(["DEMO-1", "DEMO-2"]));
    release();
    await waitFor(() => expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-3"]));
    expect(keysOf("Backlog")).toEqual(["DEMO-2"]);
    releaseSecond();
    await waitFor(() => expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-2", "DEMO-3"]));
    await waitFor(() => expect(screen.getAllByText(/^Not moved/)).toHaveLength(2)); // each says so (KIN-278)
  });

  it("picks a card up when assistive technology activates the move button as a click", async () => {
    setup();
    await renderApp("/projects/p1/board");
    const handle = await screen.findByRole("button", { name: "Move DEMO-2" });
    fireEvent.click(handle, { detail: 0 });
    expect(screen.getByRole("button", { name: "Move DEMO-2" })).toHaveAttribute("aria-pressed", "true");
  });

  it("offers no menu move that would change nothing", async () => {
    setup();
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await user.click(await screen.findByRole("button", { name: "Actions for DEMO-1" }));
    expect(screen.getByRole("menuitem", { name: "Move to top" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("menuitem", { name: "Move to bottom" })).not.toHaveAttribute("aria-disabled", "true");
  });

  it("keeps the filters in the URL and sends them to the board API", async () => {
    const { queries } = setup();
    const user = userEvent.setup();
    await renderApp("/projects/p1/board?priority=high&blocked=true");
    expect(await screen.findByLabelText("Priority")).toHaveValue("high");
    expect(screen.getByLabelText("Blocked only")).toBeChecked();
    await waitFor(() => expect(queries[0]).toBe("?priority=high&blocked=true"));
    await user.selectOptions(screen.getByLabelText("Assignee"), "Agent");
    await waitFor(() => expect(queries.at(-1)).toBe("?assignee=agent&priority=high&blocked=true"));
    await fill(user, screen.getByLabelText("Search"), "login");
    await waitFor(() => expect(queries.at(-1)).toBe("?assignee=agent&priority=high&blocked=true&q=login"));
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    await waitFor(() => expect(queries.at(-1)).toBe(""));
    expect(screen.getByLabelText("Search")).toHaveValue("");
  });

  // KIN-685: cards carry no labels, so the board says which one it is filtered by (the select may sit in a sheet).
  it("names the label the board is filtered by above the board", async () => {
    setup();
    await renderApp("/projects/p1/board?label=l-ui");
    await screen.findByRole("region", { name: "To do" });
    expect(screen.getByText("Label: ui")).toBeInTheDocument();
  });

  it("explains an empty filtered board and offers to clear the filters", async () => {
    setup({ board: boardFixture({ issues: [] }) });
    await renderApp("/projects/p1/board?q=nothing");
    expect(await screen.findByRole("heading", { name: "No cards match these filters" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Clear filters" }).length).toBeGreaterThan(0);
  });

  it("creates a card in a column", async () => {
    const { creates } = setup();
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await user.click(await screen.findByRole("button", { name: "Add card to To do" }));
    await user.click(await screen.findByRole("button", { name: "Create card" }));
    expect(await screen.findByText("Enter a title.")).toBeInTheDocument();
    await fill(user, await screen.findByLabelText("Title"), "New one");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(creates).toEqual([{ title: "New one", columnId: "todo", requestKey: expect.stringMatching(/^[0-9a-f]{32}$/) }]));
    await expectStatus("DEMO-5 created in To do.");
    // The form is gone, the focus is back for the next card, and the message leads to the new one (KIN-270).
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add card to To do" })).toHaveFocus();
    expect(screen.getByRole("button", { name: "Open" })).toBeInTheDocument();
  });

  it("shows one column at a time on a phone, with a column switcher", async () => {
    const restore = stubViewport(390);
    try {
      setup();
      const user = userEvent.setup();
      await renderApp("/projects/p1/board");
      expect(await screen.findByRole("group", { name: "Column" })).toBeInTheDocument();
      expect(columnNames()).toEqual(["Backlog"]);
      await user.click(screen.getByRole("radio", { name: /To do/ }));
      expect(columnNames()).toEqual(["To do"]);
    } finally {
      restore();
    }
  });

  it("keeps the form of a new card open while the board turns to one column and back (KIN-458)", async () => {
    // A window narrowed (a tablet turned, Chrome's full-page screenshot) hides every column but one: the form for a
    // hidden column used to go with it.
    const viewport = stubViewport(1440);
    try {
      setup();
      // The server makes the card in the column it is asked for, and the board read again shows it.
      const creates: unknown[] = [];
      const made = card({ id: "c5", key: "DEMO-5", columnId: "doing", rank: "b", title: "Kept" });
      let withCard = false;
      server.use(
        http.post("/api/projects/p1/issues", async ({ request }) => {
          creates.push(await request.json());
          withCard = true;
          return json({ ...made, projectId: "p1", description: "", createdAt: "2026-12-01T09:00:00Z", links: [], canRun: true, canManage: true }, 201);
        }),
        http.get("/api/projects/p1/board", () => {
          const b = boardFixture();
          return json(withCard ? { ...b, issues: [...b.issues, made] } : b);
        }),
      );
      const user = userEvent.setup();
      await renderApp("/projects/p1/board");
      await user.click(await screen.findByRole("button", { name: "Add card to In progress" }));
      const title = await screen.findByLabelText("Title");
      await fill(user, title, "Kept");
      act(() => viewport.resize(390));
      expect(columnNames()).toEqual(["Backlog"]);
      expect(screen.getByRole("dialog", { name: "New card in “In progress”" })).toBeInTheDocument();
      act(() => viewport.resize(1440));
      expect(screen.getByRole("dialog", { name: "New card in “In progress”" })).toBeInTheDocument();
      expect(screen.getByLabelText("Title")).toHaveValue("Kept");
      // It still makes the card in its own column, says so, and gives the focus back to the column's new button.
      await user.click(screen.getByRole("button", { name: "Create card" }));
      await waitFor(() => expect(creates).toEqual([{ title: "Kept", columnId: "doing", requestKey: expect.stringMatching(/^[0-9a-f]{32}$/) }]));
      await expectStatus("DEMO-5 created in In progress.");
      expect(await within(column("In progress")).findByText("Kept")).toBeInTheDocument();
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Add card to In progress" })).toHaveFocus();
    } finally {
      viewport();
    }
  });

  // KIN-686: the browser takes a card with a strip in view for visible and does not scroll to it (WCAG 2.4.11).
  it("brings the whole column of what the keyboard focuses into view, and moves nothing under a pointer", async () => {
    setup();
    await renderApp("/projects/p1/board");
    await screen.findByRole("region", { name: "In progress" });
    const box = (left: number, right: number) => () => ({ left, right, top: 0, bottom: 100, width: right - left, height: 100, x: left, y: 0 }) as DOMRect;
    boardEl().getBoundingClientRect = box(400, 1000);
    column("To do").getBoundingClientRect = box(990, 1190);
    column("Backlog").getBoundingClientRect = box(300, 500);
    const add = (name: string) => within(column(name)).getByRole("button", { name: /Add card/ });
    const visible = vi.spyOn(Element.prototype, "matches");
    try {
      const keyboard = (on: boolean) => visible.mockImplementation(function (this: Element, s: string) {
        return s === ":focus-visible" ? on : !!this.parentElement && [...this.parentElement.querySelectorAll(s)].includes(this);
      });
      keyboard(false);
      act(() => add("To do").focus());
      expect(boardEl().scrollLeft).toBe(0);
      act(() => add("To do").blur());
      keyboard(true);
      act(() => add("To do").focus());
      expect(boardEl().scrollLeft).toBe(190);
      act(() => add("Backlog").focus());
      expect(boardEl().scrollLeft).toBe(90);
    } finally {
      visible.mockRestore();
    }
  });

  it("opens a card's page from its title (KIN-246)", async () => {
    setup();
    await renderApp("/projects/p1/board");
    expect(await screen.findByRole("link", { name: "Payment retries" })).toHaveAttribute("href", "/issues/DEMO-4");
  });

  it("opens the last board from the navigation", async () => {
    setup();
    const user = userEvent.setup();
    await renderApp("/projects");
    await user.click(await screen.findByRole("link", { name: "Board" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Demo board" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Board" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Tasks" })).not.toHaveAttribute("aria-current");
  });
});

/** KIN-278: the agents' queue as GET /api/agent-queues lists it. */
const work = (over: Partial<QueueItem> & { taskId: string }): QueueItem => ({
  id: over.taskId, canStop: false, canWork: false, kind: "step", taskTitle: "", projectId: "p1", status: "waiting", position: 1, eligibleRunners: [],
  since: "2026-12-01T09:00:00Z", elapsedMs: 0, eta: null, ...over,
});
const queue = (running: QueueItem[], queued: QueueItem[]) =>
  server.use(http.get("/api/agent-queues", () =>
    json({ generatedAt: "2026-12-01T09:00:00Z", paused: false, runners: [], agents: [], running, queue: queued, truncated: false })));

describe("what a card says about agents and blockers (KIN-278)", () => {
  const busy = () => {
    const b = boardFixture();
    b.issues[0] = { ...b.issues[0]!, task: { id: "t1", state: "READY" } };
    b.issues[1] = { ...b.issues[1]!, task: { id: "t2", state: "READY" } };
    b.issues[2] = { ...b.issues[2]!, blockedBy: undefined, task: { id: "t3", state: "AWAITING_APPROVAL" } };
    b.issues[3] = { ...b.issues[3]!, blocks: ["DEMO-3", "DEMO-7", "DEMO-8", "DEMO-9"], relations: { blocks: 4 } };
    return b;
  };
  const queued = [
    work({ taskId: "t1", position: 1, agent: "codex" }),
    work({ taskId: "t2", position: 4 }),
    work({ taskId: "t3", position: 0, agent: "claude", waitReason: "approval" }),
  ];

  it("names the agent that works on a card and the card's place in the queue", async () => {
    setup({ board: busy() });
    queue([work({ taskId: "t9", status: "running", position: 0, agent: "claude", phase: "implement" })], queued);
    await renderApp("/projects/p1/board");
    await screen.findByRole("region", { name: "To do" });
    expect(within(cardsOf("In progress")[0]!).getByText("Claude Code · Coding")).toBeInTheDocument();
    const [first, second, third] = cardsOf("To do");
    expect(within(first!).getByText("Codex · Next in the queue")).toBeInTheDocument();
    expect(within(second!).getByText("No. 4 in the queue")).toBeInTheDocument();
    expect(within(third!).getByText("Claude Code · Waits for an approval")).toBeInTheDocument();
  });

  it("says it in Russian, and what the card holds up", async () => {
    setup({ board: busy() });
    queue([], queued);
    await renderApp("/projects/p1/board", "ru");
    await screen.findByRole("region", { name: "К выполнению" });
    expect(within(cardsOf("К выполнению")[1]!).getByText("№ 4 в очереди")).toBeInTheDocument();
    expect(cardsOf("В работе")[0]!).toHaveTextContent("Связи: блокирует задач: 4");
  });

  it("counts the cards that wait for this one", async () => {
    setup({ board: busy() });
    await renderApp("/projects/p1/board");
    await screen.findByRole("region", { name: "In progress" });
    expect(cardsOf("In progress")[0]!).toHaveTextContent("Links: blocks 4");
  });

  it("shows the board with the task's state alone when the queue cannot be read", async () => {
    setup({ board: busy() });
    server.use(http.get("/api/agent-queues", () => apiError(500, "internal")));
    await renderApp("/projects/p1/board");
    await screen.findByRole("region", { name: "In progress" });
    expect(within(cardsOf("In progress")[0]!).getByText("In progress")).toBeInTheDocument();
  });

  it("does not ask for the queue when no card has an agent at work", async () => {
    const b = boardFixture();
    delete b.issues[3]!.task;
    setup({ board: b });
    let asked = 0;
    server.use(http.get("/api/agent-queues", () => {
      asked++;
      return apiError(500, "internal");
    }));
    await renderApp("/projects/p1/board");
    await screen.findByRole("region", { name: "In progress" });
    expect(asked).toBe(0);
  });
});

describe("a refused move (KIN-278)", () => {
  it("says on the card itself why it is back, until the next move", async () => {
    setup();
    server.use(http.post("/api/issues/:key/move", () => apiError(409, "conflict"), { once: true }));
    const user = userEvent.setup();
    const { container } = await renderApp("/projects/p1/board");
    const move = async (key: string) => {
      await user.click(await screen.findByRole("button", { name: `Actions for ${key}` }));
      await user.click(screen.getByRole("menuitem", { name: "Move to Backlog" }));
    };
    await move("DEMO-1");
    expect(await within(column("To do")).findByText("Not moved: someone else changed the card first.")).toBeInTheDocument();
    expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-2", "DEMO-3"]);
    await expectAccessible(container);
    await move("DEMO-2");
    expect(screen.queryByText(/^Not moved/)).not.toBeInTheDocument();
  });

  it("brings a phone back to the column the card returned to, with the focus on it", async () => {
    const restore = stubViewport(390);
    try {
      setup();
      let refuse = () => {};
      const answer = new Promise<void>((r) => (refuse = r));
      server.use(http.post("/api/issues/:key/move", () => answer.then(() => apiError(500, "internal"))));
      const user = userEvent.setup();
      await renderApp("/projects/p1/board");
      await user.click(await screen.findByRole("radio", { name: /To do/ }));
      screen.getByRole("button", { name: "Move DEMO-1" }).focus();
      await user.keyboard(" {ArrowRight} ");
      expect(columnNames()).toEqual(["In progress"]);
      refuse();
      await waitFor(() => expect(columnNames()).toEqual(["To do"]));
      expect(screen.getByText(/^Not moved/)).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Move DEMO-1" })).toHaveFocus();
    } finally {
      restore();
    }
  });
});

describe("a column with many cards (KIN-278)", () => {
  const long = (n: number) =>
    boardFixture({
      columns: boardFixture().columns.map((c) => (c.id === "todo" ? { ...c, count: n } : c)),
      issues: [
        ...Array.from({ length: n }, (_, i) => card({ id: `x${i + 1}`, columnId: "todo", rank: String(i).padStart(4, "0") })),
        card({ id: "c900", columnId: "doing" }),
      ],
    });

  it("shows 50 cards and the next 50 on request, with the focus on the first new one", async () => {
    setup({ board: long(120) });
    const user = userEvent.setup();
    const { container } = await renderApp("/projects/p1/board");
    await screen.findByRole("region", { name: "To do" });
    expect(cardsOf("To do")).toHaveLength(50);
    expect(within(column("To do")).getByText("Showing 50 of 120 cards.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Show 50 more cards in To do" }));
    expect(cardsOf("To do")).toHaveLength(100);
    expect(screen.getByRole("link", { name: "Card x51" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Show 20 more cards in To do" }));
    expect(cardsOf("To do")).toHaveLength(120);
    expect(screen.queryByRole("button", { name: /more cards/ })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("keeps a card moved with the keyboard in view past the last one shown, with its real neighbours", async () => {
    const { moves } = setup({ board: long(60) });
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    (await screen.findByRole("button", { name: "Move DEMO-50" })).focus();
    await user.keyboard(" {ArrowDown} ");
    await waitFor(() => expect(moves).toEqual([{ key: "DEMO-50", body: { columnId: "todo", afterId: "x51", beforeId: "x52", version: 1 } }]));
    expect(keysOf("To do").slice(-2)).toEqual(["DEMO-51", "DEMO-50"]);
    expect(screen.getByRole("button", { name: "Move DEMO-50" })).toHaveFocus();
  });
});

describe("the focus after a move from the menu (KIN-278)", () => {
  const choose = async (user: ReturnType<typeof userEvent.setup>, key: string, item: string) => {
    await user.click(await screen.findByRole("button", { name: `Actions for ${key}` }));
    await user.click(screen.getByRole("menuitem", { name: item }));
  };

  it("goes with the card to its new column", async () => {
    setup();
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await choose(user, "DEMO-1", "Move to Backlog");
    expect(keysOf("Backlog")).toEqual(["DEMO-1"]);
    expect(screen.getByRole("button", { name: "Actions for DEMO-1" })).toHaveFocus();
  });

  it("goes to the button that shows the rest when the card is past the cards shown", async () => {
    const cards = Array.from({ length: 60 }, (_, i) => card({ id: `x${i + 1}`, columnId: "todo", rank: String(i).padStart(4, "0") }));
    setup({ board: boardFixture({ issues: cards }) });
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await choose(user, "DEMO-1", "Move to bottom");
    expect(keysOf("To do")).not.toContain("DEMO-1");
    expect(screen.getByRole("button", { name: "Show 10 more cards in To do" })).toHaveFocus();
  });

  it("goes to the column switcher on a phone", async () => {
    const restore = stubViewport(390);
    try {
      setup();
      const user = userEvent.setup();
      await renderApp("/projects/p1/board");
      await user.click(await screen.findByRole("radio", { name: /To do/ }));
      await choose(user, "DEMO-1", "Move to Backlog");
      expect(keysOf("To do")).toEqual(["DEMO-2", "DEMO-3"]);
      expect(screen.getByRole("radio", { name: /To do/ })).toHaveFocus();
    } finally {
      restore();
    }
  });
});

describe("motion on the board (KIN-278)", () => {
  /** jsdom lays nothing out: a card's place is its column and its index there. */
  const layOut = () =>
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const col = this.closest(".board-column");
      const x = col ? [...col.parentElement!.children].indexOf(col) * 100 : 0;
      const y = this.matches("li.board-card") ? [...this.parentElement!.children].indexOf(this) * 10 : 0;
      return new DOMRect(x, y, 90, 9);
    });
  const run = async (reduced: boolean, body: (motion: ReturnType<typeof stubMotion>) => Promise<void>) => {
    const motion = stubMotion({ reduced });
    const rects = layOut();
    try {
      await body(motion);
    } finally {
      rects.mockRestore();
      motion.restore();
    }
  };
  const slides = (m: ReturnType<typeof stubMotion>) =>
    m.played.filter((p) => p.el.matches(".board-card")).map((p) => [p.el.querySelector(".board-card-key")?.textContent, p.from.transform]);
  const toBacklog = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(await screen.findByRole("button", { name: "Actions for DEMO-1" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to Backlog" }));
  };

  it("slides a card the user moved to its place, and back when the server refuses", () =>
    run(false, async (motion) => {
      setup();
      server.use(http.post("/api/issues/:key/move", () => apiError(409, "conflict")));
      const user = userEvent.setup();
      await renderApp("/projects/p1/board");
      await toBacklog(user);
      await waitFor(() => expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-2", "DEMO-3"]));
      await waitFor(() => expect(slides(motion).filter(([key]) => key === "DEMO-1")).toEqual([
        ["DEMO-1", "translate(100px, 0px)"],
        ["DEMO-1", "translate(-100px, 0px)"],
      ]));
    }));

  it("moves nothing with reduced motion", () =>
    run(true, async (motion) => {
      setup();
      const user = userEvent.setup();
      await renderApp("/projects/p1/board");
      await toBacklog(user);
      await expectStatus("DEMO-1 moved to Backlog.");
      expect(slides(motion)).toEqual([]);
    }));

  it("lets a card the user created appear, without the highlight of other people's changes", () =>
    run(false, async (motion) => {
      setup();
      const user = userEvent.setup();
      await renderApp("/projects/p1/board");
      await user.click(await screen.findByRole("button", { name: "Add card to To do" }));
      const b = boardFixture();
      server.use(http.get("/api/projects/p1/board", () => json({ ...b, version: 8, issues: [...b.issues, card({ id: "c5", columnId: "todo", title: "New one" })] })));
      await fill(user, await screen.findByLabelText("Title"), "New one");
      await user.keyboard("{Enter}");
      await waitFor(() => expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-2", "DEMO-3", "DEMO-5"]));
      const li = cardsOf("To do").at(-1)!;
      expect(motion.played.filter((p) => p.el.matches(".board-card")).map((p) => [p.el, p.from.opacity])).toEqual([[li, 0]]);
      expect(li).not.toHaveAttribute("data-fresh");
    }));

  it("only highlights what someone else changed: nothing slides, and the user's own move is not highlighted", () =>
    run(false, async (motion) => {
      setup();
      const user = userEvent.setup();
      await renderApp("/projects/p1/board");
      await toBacklog(user);
      await expectStatus("DEMO-1 moved to Backlog.");
      const played = motion.played.length;
      let b = boardFixture();
      b = moveTo(b, "c1", "backlog", 0);
      b = moveTo(b, "c4", "todo", 0);
      b = { ...b, version: 9, issues: b.issues.map((c) => (c.id === "c1" || c.id === "c4" ? { ...c, version: 2 } : c)) };
      server.use(http.get("/api/projects/p1/board", () => json(b)));
      await waitFor(() => expect(keysOf("To do")).toEqual(["DEMO-4", "DEMO-2", "DEMO-3"]), { timeout: 12_000 });
      const fresh = [...document.querySelectorAll('.board-card[data-fresh="true"]')].map((li) => li.querySelector(".board-card-key")?.textContent);
      expect(fresh).toEqual(["DEMO-4"]);
      expect(motion.played.slice(played).filter((p) => p.el.matches(".board-card"))).toEqual([]);
    }));
});

describe("fetchBoard", () => {
  it("sends the last ETag and keeps the board on 304", async () => {
    const seen: (string | null)[] = [];
    server.use(
      http.get("/api/projects/etag/board", ({ request }) => {
        seen.push(request.headers.get("If-None-Match"));
        if (request.headers.get("If-None-Match") === '"b7-x"') return new HttpResponse(null, { status: 304, headers: { ETag: '"b7-x"' } });
        return HttpResponse.json(boardFixture(), { headers: { ETag: '"b7-x"' } });
      }),
    );
    const first = await fetchBoard("/api/projects/etag/board");
    const second = await fetchBoard("/api/projects/etag/board");
    expect(seen).toEqual([null, '"b7-x"']);
    expect(second).toBe(first);
  });
});
