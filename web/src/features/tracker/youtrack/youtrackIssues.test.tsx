// KIN-380: the issues of a project's YouTrack as a board, a list and a page, and the agent on them.
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { IssueLinkKind, Me, Project, YouTrackBoard, YouTrackIssuePage, YouTrackRunChoices } from "../../../api/types";
import { apiError, heldAnswer, json, owner, server } from "../../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../../test/render";
import { boardFixture } from "../board/fixtures";
import { issue, issuePage, status, youtrackBoard } from "./fixtures";
import { priorityLevel, readIssueFilters, refusalKind, toBoard, writeIssueFilters } from "./model";

const project: Project = { id: "p1", slug: "demo", name: "Demo", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };
const member: Me = { ...owner, id: "u2", login: "bob", role: "user" } as Me;
const choices: YouTrackRunChoices = { plans: true, agents: [{ agent: "claude", available: true }, { agent: "codex", available: false, reason: "not_installed" }] };

function setup({ me = owner, board = youtrackBoard(), page = issuePage() }: { me?: Me; board?: YouTrackBoard; page?: YouTrackIssuePage } = {}) {
  const asked: string[] = [];
  const sent: { what: string; body: unknown }[] = [];
  const now = { board, page };
  const own = me === owner;
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/projects/p1", () => json({ ...project, myRole: own ? "owner" : "member" })),
    http.get("/api/projects/p1/members", () => json([])),
    http.get("/api/projects/p1/repositories", () => json({ repositories: [{ name: "acme/api", main: true }, { name: "acme/web" }] })),
    http.get("/api/projects/p1/board", () => json(boardFixture({ provider: "youtrack" }))),
    http.get("/api/projects/p1/youtrack/board", ({ request }) => {
      asked.push(new URL(request.url).search);
      return json(now.board);
    }),
    http.get("/api/projects/p1/youtrack/issues", ({ request }) => {
      asked.push(`list${new URL(request.url).search}`);
      return json({ status: now.board.status, issues: now.board.issues, total: 133, pageSize: 50, facets: now.board.facets });
    }),
    http.get("/api/projects/p1/youtrack/issues/SHOP-1", () => json(now.page)),
    http.get("/api/projects/p1/youtrack/run-choices", () => json(choices)),
    http.post("/api/projects/p1/youtrack/issues/SHOP-1/run", async ({ request }) => {
      sent.push({ what: "run", body: await request.json() });
      now.page = { ...now.page, issue: { ...now.page.issue, task: { id: "t1", state: "ANALYZING" } } };
      return json({ taskId: "t1", created: true, planned: true, active: false, waits: false });
    }),
    http.put("/api/projects/p1/youtrack/board/access", async ({ request }) => {
      const body = (await request.json()) as { access: "owner" | "members" };
      sent.push({ what: "access", body });
      now.board = { ...now.board, status: { ...now.board.status, access: body.access } };
      return json(body);
    }),
    http.post("/api/projects/p1/youtrack/board/refresh", () => {
      sent.push({ what: "refresh", body: null });
      return new Response(null, { status: 202 });
    }),
    http.get("/api/tasks/t1", () => json({ task: { id: "t1", state: "ANALYZING" },
      pullRequests: [{ repository: "acme/web", branch: "b", headSha: "abc", state: "open", number: 7, url: "https://github.com/acme/web/pull/7", ci: "pending" }] })),
    http.get("/api/blockers", () => json({ generatedAt: "", blockers: [], summary: { total: 0, mine: 0, byKind: {}, byWho: {} }, truncated: false })),
  );
  return { asked, sent, now };
}

const grid = () => document.querySelector<HTMLElement>(".board-grid")!;

describe("the board of a project on YouTrack", () => {
  it("shows YouTrack's columns and cards with the agent's work, and how old they are", async () => {
    setup();
    const { container } = await renderApp("/projects/p1/board");
    const open = await screen.findByRole("region", { name: "Open" });
    // "Done" and "In progress" are YouTrack's own words: never our default names.
    expect(within(grid()).getAllByRole("region").map((c) => c.getAttribute("data-column"))).toEqual(["c0", "c1", "c2"]);
    const card = within(open).getByRole("link", { name: "Pay by card" });
    expect(card).toHaveAttribute("href", "/projects/p1/youtrack/SHOP-1");
    expect(within(open).getByText("Show-stopper")).toBeInTheDocument();
    expect(within(open).queryByText("checkout")).not.toBeInTheDocument(); // KIN-685: tags are on the issue's page
    expect(within(screen.getByRole("region", { name: "In progress" })).getByText(/Owner/)).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Done" })).getByText(/The 1 most recently changed of 130/)).toBeInTheDocument();
    expect(within(grid()).queryByRole("button", { name: /Add card/ })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Open SHOP in YouTrack/ })).toHaveAttribute("href", "https://yt.example/issues/SHOP");
    await expectAccessible(container);
  });

  it("keeps YouTrack's column names in Russian too", async () => {
    setup();
    await renderApp("/projects/p1/board", "ru");
    expect(await screen.findByRole("region", { name: "Done" })).toBeInTheDocument();
    expect(screen.getByText(/Эти задачи видят владелец и участники/)).toBeInTheDocument();
  });

  it("filters and searches through the address, as a list too", async () => {
    const { asked } = setup();
    const user = userEvent.setup();
    await renderApp("/projects/p1/board?tag=checkout");
    await screen.findByRole("region", { name: "Open" });
    expect(asked[0]).toBe("?tag=checkout");
    expect(await screen.findByText("Tag: checkout")).toBeInTheDocument(); // KIN-685: the cards do not show it
    await fill(user, screen.getByRole("searchbox"), "card");
    await waitFor(() => expect(asked.at(-1)).toBe("?tag=checkout&q=card"));
    await user.click(screen.getByRole("radio", { name: "List" }));
    const table = await screen.findByRole("table", { name: "YouTrack issues" });
    expect(within(table).getByRole("link", { name: /Pay by card/ })).toHaveAttribute("href", "/projects/p1/youtrack/SHOP-1");
    expect(asked.at(-1)).toBe("list?tag=checkout&q=card");
    expect(screen.getByText("1–4 of 133")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Older" }));
    await waitFor(() => expect(asked.at(-1)).toContain("offset=50"));
  });

  it("tells the Owner who sees the issues before anybody else does, and lets them decide", async () => {
    const { sent } = setup({ board: youtrackBoard({ status: status({ access: "owner" }) }) });
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    expect(await screen.findByText(/may be more than a project member may see/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Show them to the project's members" }));
    expect(await screen.findByText("The Owner and the project's members see these issues.")).toBeInTheDocument();
    expect(sent).toEqual([{ what: "access", body: { access: "members" } }]);
  });

  it("KIN-635: the switch of who sees the issues keeps the focus, and the new state is announced", async () => {
    const { now } = setup({ board: youtrackBoard({ status: status({ access: "owner" }) }) });
    // Held back: the switch is disabled while it saves, and a disabled button lets the focus fall.
    const saved = heldAnswer();
    server.use(http.put("/api/projects/p1/youtrack/board/access", async ({ request }) => {
      const { access } = (await request.json()) as { access: "owner" | "members" };
      await saved.opened();
      now.board = { ...now.board, status: { ...now.board.status, access } };
      return json({ access });
    }));
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await user.click(await screen.findByRole("button", { name: "Show them to the project's members" }));
    await waitFor(() => expect(screen.getByRole("button", { name: /Saving/ })).toBeDisabled());
    saved.open();
    const hide = await screen.findByRole("button", { name: /^Hide them/ });
    await waitFor(() => expect(hide).toHaveFocus());
    expect(screen.getByText("The Owner and the project's members see these issues.").closest("output")).not.toBeNull();
    await user.click(hide);
    const show = await screen.findByRole("button", { name: "Show them to the project's members" });
    await waitFor(() => expect(show).toHaveFocus());
    expect(screen.getByText(/may be more than a project member may see/).closest("output")).not.toBeNull();
  });

  it("says what is wrong with the reading and who can act, and keeps the issues", async () => {
    const { now } = setup({ me: member, board: youtrackBoard({ status: status({ problem: "unauthorized" }) }) });
    const first = await renderApp("/projects/p1/board");
    expect(await screen.findByText("YouTrack refused the token.")).toBeInTheDocument();
    expect(screen.getByText(/The Owner can fix the connection/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Pay by card" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /members/ })).not.toBeInTheDocument();
    first.unmount();
    now.board = youtrackBoard({ status: status({ problem: "rate_limited", retryAt: "2026-12-01T09:30:00Z" }) });
    await renderApp("/projects/p1/board");
    expect(await screen.findByText(/asked to send fewer requests/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Refresh" })).toBeDisabled();
  });

  it.each([
    ["board_closed", 403, "The Owner has not opened these issues yet"],
    ["not_bound", 409, "The project is not linked to YouTrack"],
  ])("explains %s instead of an empty board", async (code, httpStatus, title) => {
    setup({ me: member });
    server.use(http.get("/api/projects/p1/youtrack/board", () => apiError(httpStatus, code)));
    await renderApp("/projects/p1/board");
    expect(await screen.findByRole("region", { name: title })).toBeInTheDocument();
  });

  it("takes the issues off the screen when the Owner closes them, and says when they are out of date", async () => {
    setup({ me: member });
    await renderApp("/projects/p1/board");
    expect(await screen.findByRole("link", { name: "Pay by card" })).toBeInTheDocument();
    server.use(http.get("/api/projects/p1/youtrack/board", () => apiError(500, "internal")));
    expect(await screen.findByText(/may be out of date/, undefined, { timeout: 12_000 })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Pay by card" })).toBeInTheDocument();
    server.use(http.get("/api/projects/p1/youtrack/board", () => apiError(403, "board_closed")));
    expect(await screen.findByRole("region", { name: "The Owner has not opened these issues yet" }, { timeout: 12_000 })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Pay by card" })).not.toBeInTheDocument();
  });

  it("leads back from a page the list no longer has", async () => {
    setup();
    server.use(http.get("/api/projects/p1/youtrack/issues", ({ request }) =>
      json({ status: status(), issues: new URL(request.url).searchParams.has("offset") ? [] : [issue(1)], total: 1, pageSize: 50, facets: youtrackBoard().facets })));
    const user = userEvent.setup();
    await renderApp("/projects/p1/board?view=list&offset=500");
    await user.click(await screen.findByRole("button", { name: "To the first page" }));
    expect(await screen.findByRole("link", { name: /Issue 1/ })).toBeInTheDocument();
  });

  it("says how far the first reading is", async () => {
    setup({ board: youtrackBoard({ issues: [], columns: [], status: status({ reading: true, read: 1200, syncedAt: null, columns: "" }) }) });
    await renderApp("/projects/p1/board");
    expect(await screen.findByText(/Reading the issues from YouTrack: 1200 so far/)).toBeInTheDocument();
    expect(screen.queryByText(/has no issues yet/)).not.toBeInTheDocument();
  });
});

describe("moving a card of YouTrack", () => {
  const moved = (b: YouTrackBoard, move?: { to: string; refused?: string; detail?: string }): YouTrackBoard => ({
    ...b,
    issues: b.issues.map((i) => (i.id !== "SHOP-2" ? i : move && !move.refused ? { ...i, columnId: "c1", state: "In progress", move } : { ...i, move })),
  });

  it("sends the state, shows the card there at once, and brings it back with YouTrack's reason", async () => {
    const { now } = setup();
    const sent: unknown[] = [];
    server.use(http.post("/api/projects/p1/youtrack/issues/SHOP-2/move", async ({ request }) => {
      sent.push(await request.json());
      now.board = moved(now.board, { to: "In progress" });
      return new Response(null, { status: 202 });
    }));
    const user = userEvent.setup();
    const { container } = await renderApp("/projects/p1/board");
    await user.click(await screen.findByRole("button", { name: "Actions for SHOP-2" }));
    const items = screen.getAllByRole("menuitem").map((m) => m.textContent);
    expect(items).toEqual(["Move to In progress", "Move to Done"]); // YouTrack decides the order inside a column
    await user.click(screen.getByRole("menuitem", { name: "Move to In progress" }));
    await expectStatus("SHOP-2 goes to In progress: waiting for YouTrack.");
    expect(sent).toEqual([{ state: "In progress" }]);
    expect(await within(screen.getByRole("region", { name: "In progress" })).findByText("Waiting for YouTrack to take the move")).toBeInTheDocument();
    now.board = moved(youtrackBoard(), { to: "In progress", refused: "http_400", detail: "Set the Fix version first" });
    expect(await within(screen.getByRole("region", { name: "Open" })).findByText("Not moved to In progress: YouTrack did not allow it.", undefined, { timeout: 12_000 })).toBeInTheDocument();
    // YouTrack's own words are folded away under it.
    expect(screen.getByText("Set the Fix version first")).not.toBeVisible();
    await user.click(screen.getByText("Technical details"));
    expect(screen.getByText("Set the Fix version first")).toBeVisible();
    await expectAccessible(container);
  });

  it("tells a move that could not be sent apart from a refusal, and lets the note be closed", async () => {
    const { now } = setup();
    now.board = moved(youtrackBoard(), { to: "Done", refused: "unsent", detail: "the issue has no field Stage" });
    const dismissed: string[] = [];
    server.use(http.delete("/api/projects/p1/youtrack/issues/SHOP-2/move", () => {
      dismissed.push("SHOP-2");
      now.board = youtrackBoard();
      return new Response(null, { status: 204 });
    }));
    const user = userEvent.setup();
    const { container } = await renderApp("/projects/p1/board");
    const note = "Could not send the move to Done: this YouTrack field does not take it.";
    expect(await screen.findByText(note)).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(screen.getByRole("button", { name: "Close the note on SHOP-2" }));
    expect(screen.queryByText(note)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Move SHOP-2" })).toHaveFocus();
    await waitFor(() => expect(dismissed).toEqual(["SHOP-2"]));
  });

  it("brings the note back and says so when it could not be closed", async () => {
    const { now } = setup();
    now.board = moved(youtrackBoard(), { to: "Done", refused: "http_400" });
    server.use(http.delete("/api/projects/p1/youtrack/issues/SHOP-2/move", () => apiError(403, "forbidden")));
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    const note = "Not moved to Done: YouTrack did not allow it.";
    await user.click(await screen.findByRole("button", { name: "Close the note on SHOP-2" }));
    await expectStatus(/^The note on SHOP-2 was not closed\./);
    expect(screen.getByText(note)).toBeInTheDocument();
  });

  it("goes back at once when the panel refuses", async () => {
    setup();
    server.use(http.post("/api/projects/p1/youtrack/issues/SHOP-2/move", () => apiError(403, "forbidden")));
    const user = userEvent.setup();
    await renderApp("/projects/p1/board");
    await user.click(await screen.findByRole("button", { name: "Actions for SHOP-2" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to Done" }));
    expect(await within(screen.getByRole("region", { name: "Open" })).findByText(/^Not moved:/)).toBeInTheDocument();
  });

  it("names every kind of failure", () => {
    expect(["http_400", "http_403", "unauthorized", "not_found", "unavailable", "http_503", "dead", "unsent"].map(refusalKind)).toEqual(["rule", "rule", "rights", "gone", "away", "away", "away", "unsent"]);
  });
});

describe("the page of a YouTrack issue", () => {
  it("shows the issue as YouTrack has it, and runs no markup of it", async () => {
    const page = issuePage();
    page.detail!.description = '<img src="https://evil.example/x.png" onerror="alert(1)"> ![pic](https://evil.example/y.png) [go](javascript:alert(1))';
    setup({ page });
    const { container } = await renderApp("/projects/p1/youtrack/SHOP-1");
    expect(await screen.findByRole("heading", { level: 1, name: /SHOP-1\s+Pay by card/ })).toBeInTheDocument();
    expect(container.querySelector(".issue-text img")).toBeNull();
    expect(container.querySelector('a[href^="javascript"]')).toBeNull();
    expect(screen.getByText("Visa first.")).toBeInTheDocument();
    // KIN-643: what is only listed is folded, with how much there is in its row.
    for (const name of ["Files", "Links"]) {
      const toggle = screen.getByRole("button", { name });
      expect(toggle).toHaveAttribute("aria-expanded", "false");
      expect(toggle).toHaveAccessibleDescription(/^Total: \d+$/);
      await userEvent.click(toggle);
    }
    expect(screen.getByText("mock-up.png")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /SHOP-2 Issue 2/ })).toHaveAttribute("href", "/projects/p1/youtrack/SHOP-2");
    expect(screen.getByRole("link", { name: /OPS-9/ })).toHaveAttribute("href", "https://yt.example/issue/OPS-9");
    expect(screen.getAllByRole("link", { name: /Open in YouTrack/ })[0]).toHaveAttribute("href", "https://yt.example/issue/SHOP-1");
    await expectAccessible(container);
  });

  it("shows what it knows at once and the rest when YouTrack has answered", async () => {
    const { now } = setup({ page: issuePage({ detail: null, readAt: null, loading: true }) });
    await renderApp("/projects/p1/youtrack/SHOP-1");
    expect(await screen.findByText(/Reading the description and the comments/)).toBeInTheDocument();
    expect(screen.getByText("Anna K")).toBeInTheDocument();
    now.page = issuePage();
    expect(await screen.findByText("Visa first.")).toBeInTheDocument();
  });

  it("says why the texts were not read, and that a deleted issue is gone", async () => {
    setup({ page: issuePage({ detail: null, readAt: null, problem: "unreachable" }) });
    const first = await renderApp("/projects/p1/youtrack/SHOP-1");
    expect(await screen.findByRole("alert")).toHaveTextContent("YouTrack does not answer.");
    expect(screen.getByRole("button", { name: "Run the agent" })).toBeEnabled();
    first.unmount();
    server.use(http.get("/api/projects/p1/youtrack/issues/SHOP-1", () => apiError(404, "issue_not_found")));
    await renderApp("/projects/p1/youtrack/SHOP-1");
    expect(await screen.findByRole("region", { name: "SHOP-1 is not here" })).toBeInTheDocument();
  });

  it("KIN-635: says that reading again runs, and why it failed", async () => {
    const page = issuePage({ detail: null, readAt: null, problem: "unreachable" });
    setup({ page });
    await renderApp("/projects/p1/youtrack/SHOP-1");
    await screen.findByRole("alert");
    let answer: (() => void) | undefined;
    server.use(
      http.get("/api/projects/p1/youtrack/issues/SHOP-1", async () => {
        await new Promise<void>((resolve) => (answer = resolve));
        return apiError(500, "internal");
      }),
    );
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    const busy = await screen.findByRole("button", { name: "Refreshing…" });
    expect(busy).toHaveAttribute("aria-busy", "true");
    await waitFor(() => expect(answer).toBeDefined());
    answer!();
    await waitFor(() => expect(screen.getAllByRole("alert")).toHaveLength(2));
  });

  it("runs the agent with a repository and a tool, says why another tool cannot be chosen, and shows the work", async () => {
    const { sent } = setup();
    const user = userEvent.setup();
    const { container } = await renderApp("/projects/p1/youtrack/SHOP-1");
    await user.click(await screen.findByRole("button", { name: "Run the agent" }));
    const dialog = await screen.findByRole("dialog", { name: "Run the agent on SHOP-1" });
    const codex = await within(dialog).findByRole("radio", { name: "Codex" });
    expect(codex).toBeDisabled();
    expect(codex).toHaveAccessibleDescription(/Not installed on the project's machines/);
    expect(within(dialog).getByRole("radio", { name: "As the project is set up" })).toBeChecked();
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("radio", { name: "Claude Code" }));
    await user.selectOptions(await within(dialog).findByRole("combobox"), "acme/web");
    await user.click(within(dialog).getByRole("button", { name: "Run the agent" }));
    await expectStatus("The agent plans SHOP-1.");
    expect(sent).toEqual([{ what: "run", body: { repository: "acme/web", agent: "claude", requestKey: expect.stringMatching(/^[0-9a-f]{32}$/) } }]);
    expect(await screen.findByRole("link", { name: "Open agent task" })).toHaveAttribute("href", "/tasks/t1");
    expect(await screen.findByRole("link", { name: /acme\/web/ })).toHaveAttribute("href", "https://github.com/acme/web/pull/7");
    expect(screen.queryByRole("button", { name: "Run the agent" })).not.toBeInTheDocument();
  });

  it("runs again with the same key after a lost answer, so the first try's task is the one (KIN-397)", async () => {
    const { sent } = setup();
    const lost: { requestKey?: string }[] = [];
    server.use(http.post("/api/projects/p1/youtrack/issues/SHOP-1/run", async ({ request }) => {
      lost.push((await request.json()) as { requestKey?: string });
      return HttpResponse.error();
    }, { once: true }));
    const user = userEvent.setup();
    await renderApp("/projects/p1/youtrack/SHOP-1");
    await user.click(await screen.findByRole("button", { name: "Run the agent" }));
    const dialog = await screen.findByRole("dialog", { name: "Run the agent on SHOP-1" });
    await user.click(within(dialog).getByRole("button", { name: "Run the agent" }));
    expect(await within(dialog).findByRole("alert")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Run the agent" }));
    await expectStatus("The agent plans SHOP-1.");
    expect(lost[0]?.requestKey).toMatch(/^[0-9a-f]{32}$/);
    expect(sent).toEqual([{ what: "run", body: expect.objectContaining({ requestKey: lost[0]?.requestKey }) }]);
  });

  it("keeps the form open and says which choice is gone", async () => {
    setup();
    server.use(http.post("/api/projects/p1/youtrack/issues/SHOP-1/run", () => json({ error: "validation", message: "agent_limit", field: "agent" }, 422)));
    const user = userEvent.setup();
    await renderApp("/projects/p1/youtrack/SHOP-1");
    await user.click(await screen.findByRole("button", { name: "Run the agent" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(await within(dialog).findByRole("radio", { name: "Claude Code" }));
    await user.click(within(dialog).getByRole("button", { name: "Run the agent" }));
    // The count in the form's alert, the reason on the group, and the focus on its option (ux.md: WAI forms).
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Please fix 1 field.");
    const group = within(dialog).getByRole("radiogroup", { name: "Tool" });
    expect(group).toHaveAccessibleDescription(/This tool has become unavailable/);
    expect(group).toContainElement(document.activeElement as HTMLElement);
  });
});

describe("links and stages of a YouTrack issue (KIN-691)", () => {
  it("counts links quietly on a card and in the list, only what the server sent", async () => {
    const board = youtrackBoard();
    board.issues[0] = { ...board.issues[0]!, relations: { blocks: 2, parent: true } };
    setup({ board });
    await renderApp("/projects/p1/board");
    await screen.findByRole("region", { name: "Open" });
    expect(grid().querySelectorAll(".relation-count")).toHaveLength(1);
    expect(grid()).toHaveTextContent("Links: has a parent, blocks 2");
    await userEvent.click(screen.getByRole("radio", { name: "List" }));
    const list = await screen.findByRole("table", { name: "YouTrack issues" });
    expect(list).toHaveTextContent("Links: has a parent, blocks 2");
    expect(list.querySelectorAll(".relation-count")).toHaveLength(1);
  });

  it("draws the issue's links as a tree and keeps the word of a relation nobody has a kind for", async () => {
    const page = issuePage();
    page.issue = { ...page.issue, task: { id: "t1", state: "VERIFYING" } };
    const link = (kind: IssueLinkKind, n: number, summary: string, relation: string) =>
      ({ kind, relation, issueId: `SHOP-${n}`, summary, resolved: false, href: `https://yt.example/issue/SHOP-${n}`, here: true });
    page.detail!.links = [
      ...page.detail!.links,
      link("relates", 5, "Old one", "duplicates"),
      link("parent", 6, "A step of it", "parent for"),
      link("subtask", 7, "The epic", "subtask of"),
      link("blocks", 8, "Waits for it", "is required for"),
    ];
    setup({ page });
    await renderApp("/projects/p1/youtrack/SHOP-1");
    const stages = await screen.findByRole("list", { name: "Stages" });
    expect(within(stages).getByRole("listitem", { current: "step" })).toHaveTextContent("Review");
    const fold = screen.getByRole("button", { name: "Links" });
    if (fold.getAttribute("aria-expanded") === "false") await userEvent.click(fold);
    expect(screen.getByRole("list", { name: "Blocked by" })).toHaveTextContent("SHOP-2 Issue 2Resolved");
    const related = screen.getByRole("list", { name: "Related" });
    expect(related).toHaveTextContent("OPS-9");
    // YouTrack's word leads, so a cut title does not lose it (in whatever language YouTrack says it).
    expect(related).toHaveTextContent("SHOP-5 duplicates · Old one");
    // The kind is this issue's own role: the other one is what the tree names.
    expect(screen.getByRole("list", { name: "Subtasks" })).toHaveTextContent("SHOP-6 A step of it");
    expect(screen.getByRole("list", { name: "Parent" })).toHaveTextContent("SHOP-7 The epic");
    expect(screen.getByRole("list", { name: "Blocks" })).toHaveTextContent("SHOP-8 Waits for it");
  });
});

describe("the model", () => {
  it("keeps the filters in the address and other parameters as they are", () => {
    const sp = writeIssueFilters({ assignee: "none", priority: "", tag: "a b", state: "", agent: true, q: " x " }, new URLSearchParams("view=list&priority=old"));
    expect(sp.toString()).toBe("view=list&assignee=none&tag=a+b&agent=true&q=x");
    expect(readIssueFilters(sp)).toEqual({ assignee: "none", priority: "", tag: "a b", state: "", agent: true, q: "x" });
  });

  it("ranks YouTrack's priorities in either language and leaves unknown ones plain", () => {
    expect(["Show-stopper", "Major", "Minor", "Критический", "Whatever", ""].map(priorityLevel)).toEqual(["critical", "high", "low", "critical", "normal", "normal"]);
  });

  it("marks a restricted issue and names the column of states that have none", () => {
    const b = toBoard("p1", youtrackBoard({ columns: [{ id: "other", name: "", states: [""], resolved: false, count: 1, shown: 1 }], issues: [issue(1, { columnId: "other", restricted: true, tags: ["a"] })] }),
      { other: "Other states", noState: "No state", restricted: "Limited", moving: "Waiting", refused: (c) => c });
    expect(b.columns[0]?.name).toBe("Other states");
    expect(b.issues[0]?.labelIds.map((id) => b.labels.find((l) => l.id === id)?.name)).toEqual(["Limited", "a"]);
  });
});

describe("the run form when its choices are read again (KIN-574)", () => {
  const open = async () => {
    setup();
    let answer = 200;
    server.use(http.get("/api/projects/p1/youtrack/run-choices", () => (answer === 200 ? json(choices) : apiError(answer, answer === 500 ? "internal" : "forbidden"))));
    const { client } = await renderApp("/projects/p1/youtrack/SHOP-1");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Run the agent" }));
    const dialog = await screen.findByRole("dialog", { name: "Run the agent on SHOP-1" });
    await within(dialog).findByRole("radio", { name: "Claude Code" });
    return async (next: number) => {
      answer = next;
      await act(() => client.refetchQueries({ type: "active" }));
      return dialog;
    };
  };

  it("keeps the choices and says they may be out of date when the server fails", async () => {
    const dialog = await (await open())(500);
    expect(await within(dialog).findByText("This may be out of date")).toBeInTheDocument();
    expect(within(dialog).getByRole("radio", { name: "Claude Code" })).toBeInTheDocument();
  });

  it("takes the choices away and says why when the server refuses them", async () => {
    const dialog = await (await open())(403);
    await waitFor(() => expect(within(dialog).queryByRole("radio", { name: "Claude Code" })).not.toBeInTheDocument());
    expect(within(dialog).getByRole("alert")).toBeInTheDocument();
  });
});
