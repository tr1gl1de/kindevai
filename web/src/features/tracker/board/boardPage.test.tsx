// KIN-245: the kanban board page — columns and cards from the board API, keyboard and menu moves with the right
// neighbours, optimistic moves that go back on 409, filters in the URL, WIP warnings, quick create, ETag polling.
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { Board, Me, Member, MoveIssueRequest, Project } from "../../../api/types";
import { apiError, json, owner, server } from "../../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../../test/render";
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
    expect(within(login).getByText("ui")).toBeInTheDocument();
    expect(within(login).getByText(/Estimate 2 hr/)).toBeInTheDocument();
    expect(within(login).getByText("Assigned to the agent")).toBeInTheDocument();
    expect(within(cardsOf("To do")[2]!).getByText("Blocked by DEMO-4")).toBeInTheDocument();
    expect(within(cardsOf("To do")[2]!).getByText("Assigned to anna.k")).toBeInTheDocument();
    expect(within(cardsOf("In progress")[0]!).getByText("Running")).toBeInTheDocument();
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
    const { container } = await renderApp("/projects/p1/board");
    const note = await screen.findByRole("region", { name: "This board is read-only" });
    expect(within(note).getByRole("link", { name: "Open SHOP in YouTrack" })).toHaveAttribute("href", "https://yt.example/issues/SHOP");
    expect(within(note).getByRole("link", { name: "Tracker settings" })).toHaveAttribute("href", "/projects/p1/tracker");
    expect(keysOf("To do")).toEqual(["DEMO-1", "DEMO-2", "DEMO-3"]);
    expect(screen.getByRole("link", { name: "Set up CI" })).toHaveAttribute("href", "/issues/DEMO-1");
    expect(within(boardEl()).queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByText(/Drag a card|can move and create cards/)).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("explains the archive in Russian, also without a linked YouTrack project", async () => {
    setup({ board: boardFixture({ provider: "youtrack" }) });
    await renderApp("/projects/p1/board", "ru");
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
    await fill(user, screen.getByLabelText("Card title"), "Late");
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

  it("explains an empty filtered board and offers to clear the filters", async () => {
    setup({ board: boardFixture({ issues: [] }) });
    await renderApp("/projects/p1/board?q=nothing");
    expect(await screen.findByRole("heading", { name: "No cards match these filters" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Clear filters" }).length).toBeGreaterThan(0);
  });

  it("creates a card inline in a column", async () => {
    const { creates } = setup();
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await user.click(await screen.findByRole("button", { name: "Add card to To do" }));
    await user.click(screen.getByRole("button", { name: "Create card" }));
    expect(await screen.findByText("Enter a title for the card.")).toBeInTheDocument();
    await fill(user, screen.getByLabelText("Card title"), "New one");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(creates).toEqual([{ title: "New one", columnId: "todo" }]));
    await expectStatus("DEMO-5 created in To do.");
    // KIN-270: the message leads to the new card; the form stays open for the next one until then.
    await user.click(screen.getByRole("button", { name: "Open" }));
    await waitFor(() => expect(screen.queryByLabelText("Card title")).not.toBeInTheDocument());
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
    expect(screen.getByRole("link", { name: "Projects" })).not.toHaveAttribute("aria-current");
  });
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
