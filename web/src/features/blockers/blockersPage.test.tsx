import { focusManager } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Blocker, BlockerList, Me, Project } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
const ago = (h: number) => new Date(Date.now() - h * 3_600_000).toISOString();

const blocker = (b: Partial<Blocker> & Pick<Blocker, "id" | "kind" | "title" | "who" | "action" | "where">): Blocker => ({
  projectId: "p1", projectName: "Alpha", since: ago(2), impact: 1, actionable: false, mine: false, ...b,
});
const approval = blocker({
  id: "a", kind: "approval_plan", title: "Encrypt card fingerprints", taskId: "t1", taskState: "AWAITING_APPROVAL", who: { kind: "owner" },
  action: "approve_plan", where: { href: "/approvals/ap1" }, actionable: true, mine: true, issue: { provider: "youtrack", key: "ACME-1" },
});
const limit = blocker({
  id: "l", kind: "cli_limit", title: "Haptic feedback", taskId: "t2", taskState: "BLOCKED", who: { kind: "system" }, action: "wait",
  where: { href: "/agents" }, agent: "claude", retryAt: new Date(Date.now() + 2.5 * 3_600_000).toISOString(),
});
const chained = blocker({
  id: "d", kind: "dependency", title: "Charge saved cards", issue: { provider: "local", key: "PAY-4", href: "/issues/PAY-4" },
  priority: "high", who: { kind: "agent" }, action: "finish_issue", where: { href: "/issues/PAY-9" }, impact: 3,
  blockedBy: { key: "PAY-9", title: "Idempotency keys", href: "/issues/PAY-9" }, chain: ["PAY-9", "PAY-8"], chainLength: 2,
  root: { key: "PAY-8", title: "Upgrade the SDK", href: "/issues/PAY-8", who: { kind: "user", id: "u3", label: "ivan.p" }, kind: "manual" },
});
const note = blocker({
  id: "m", kind: "manual", title: "Wallet pay", issue: { provider: "local", key: "PAY-10", href: "/issues/PAY-10" }, mine: true,
  who: { kind: "user", id: "u3", label: "ivan.p" }, action: "unblock_issue", where: { href: "/issues/PAY-10" }, detail: "<b>Waiting</b> for the provider",
});

const list = (blockers: Blocker[], more: Partial<BlockerList> = {}): BlockerList => ({
  generatedAt: ago(0), blockers, truncated: false,
  summary: { total: 4, mine: 2, byKind: { approval_plan: 1, cli_limit: 1, dependency: 1, manual: 1 }, byWho: { owner: 1, system: 1, agent: 1, user: 1 } },
  ...more,
});

/** The menu's own request for its counter (KIN-274). */
const COUNTER = "?mine=1";

/** Signs in and answers the blockers with blockers; returns the query strings the page asked for. */
function serve(blockers: Blocker[], me: Me = owner, more: Partial<BlockerList> = {}) {
  const asked: string[] = [];
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/blockers", ({ request }) => {
      const { search } = new URL(request.url);
      if (search !== COUNTER) asked.push(search);
      return json(list(blockers, more));
    }),
  );
  return asked;
}

const item = (title: string) => screen.findByRole("article", { name: title });

describe("blockers page", () => {
  // KIN-405: a step waits for a tool no machine has: the blocker names it, the machines without it and fixed commands.
  const tool = blocker({
    id: "n", kind: "no_runner", title: "Build the web app", taskId: "t9", taskState: "BLOCKED", who: { kind: "owner" },
    action: "install_tool", where: { href: "/runners/r7" }, actionable: true, mine: true, missingTools: ["node", "go"],
    lackingRunners: [{ id: "r7", name: "build-box", missing: ["node"], os: "linux", wsl: true }, { id: "r8", missing: ["node", "go"] }],
  });

  it.each([
    ["en", "The agent asked a question", "Answer the agent's question in the task.", "Question:"],
    ["ru", "Агент задал вопрос", "Ответьте на вопрос агента в задаче.", "Вопрос:"],
  ] as const)("shows an agent's question, who answers it and where, as text in %s (KIN-568)", async (lng, kind, action, label) => {
    serve([blocker({ id: "q", kind: "decision", title: "Move invoices", taskId: "t4", taskState: "BLOCKED", who: { kind: "owner" },
      action: "answer_decision", where: { href: "/tasks/t4" }, actionable: true, mine: true, detail: "<b>Какую</b> базу взять?" })]);
    await renderApp("/blockers", lng);
    const card = await item("Move invoices");
    expect(within(card).getByText(kind)).toBeInTheDocument();
    expect(within(card).getByText(action)).toBeInTheDocument();
    expect(within(card).getByText(label, { exact: false })).toBeInTheDocument();
    const question = within(card).getByText("<b>Какую</b> базу взять?");
    expect(question.closest("[lang]:not(html)")).toBeNull(); // the agent writes in whatever language it was asked in
  });

  it("says which tool to install, on which machines and how (KIN-405)", async () => {
    serve([tool]);
    const { container } = await renderApp("/blockers");
    const card = await item("Build the web app");
    expect(card.closest("li")?.parentElement).toHaveClass("card-list", "card-rows"); // rows in compact density (KIN-466)
    expect(within(card).getByText("No machine can do this work")).toBeInTheDocument();
    expect(within(card).getByText("Install node, go on a machine of this project, then restart the Kindevai program there.")).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "build-box" })).toHaveAttribute("href", "/runners/r7");
    expect(within(card).getByText("r8")).toBeInTheDocument();
    const commands = [...card.querySelectorAll(".cli-command code")].map((c) => c.textContent);
    expect(commands).toEqual(["sudo apt-get install -y nodejs npm golang-go", "systemctl --user restart kindevai-runner",
      "sudo systemctl restart kindevai-runner"]);
    expect(within(card).getByText(/^On Debian or Ubuntu with apt, WSL2 included/)).toBeInTheDocument();
    expect(within(card).getByText(/without systemd \(common in WSL2\)/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("gives a macOS machine Homebrew and launchd commands (KIN-405 review)", async () => {
    serve([{ ...tool, missingTools: ["node", "docker"], where: { href: "/runners/m1" },
      lackingRunners: [{ id: "m1", name: "mac-mini", missing: ["node", "docker"], os: "darwin" }] }]);
    await renderApp("/blockers");
    const card = await item("Build the web app");
    const commands = [...card.querySelectorAll(".cli-command code")].map((c) => c.textContent);
    expect(commands).toEqual(["brew install node", "launchctl kickstart -k gui/$(id -u)/io.kindevai.runner"]);
    expect(within(card).getByText("Docker: install Docker Desktop.")).toBeInTheDocument();
    expect(within(card).queryByText(/apt/)).not.toBeInTheDocument();
  });

  it("says it in Russian too (KIN-405)", async () => {
    serve([tool]);
    await renderApp("/blockers", "ru");
    const card = await item("Build the web app");
    expect(within(card).getByText("Установите node, go на машину этого проекта и перезапустите на ней программу Kindevai.")).toBeInTheDocument();
    expect(within(card).getByText("Машины без него")).toBeInTheDocument();
  });

  it("shows no install command for a tool it does not know (KIN-405)", async () => {
    serve([{ ...tool, missingTools: ["rm -rf /"], lackingRunners: [] }]);
    await renderApp("/blockers");
    const card = await item("Build the web app");
    expect(card.querySelectorAll(".cli-command")).toHaveLength(0);
  });

  it("keeps both filters changed one right after the other (KIN-300)", async () => {
    const asked = serve([chained]);
    await renderApp("/blockers?mine=1");
    const all = await screen.findByRole("radio", { name: /^All/ });
    const kind = await screen.findByLabelText("What holds it");
    await item("Charge saved cards");
    act(() => {
      fireEvent.click(all);
      fireEvent.change(kind, { target: { value: "dependency" } }); // before the page is drawn with the first change
    });
    await waitFor(() => expect(asked).toContain("?kind=dependency"));
    expect(asked).not.toContain("?kind=dependency&mine=1");
    expect(all).toBeChecked();
    expect(kind).toHaveValue("dependency");
  });

  it("says what holds each task, who acts, what to do and where; mine first", async () => {
    serve([limit, chained, note, approval]);
    const { container } = await renderApp("/blockers");
    const card = await item("Encrypt card fingerprints");
    expect([...container.querySelectorAll(".blockers-page h2")].map((h) => h.textContent)).toEqual([
      "Waiting for you 1", "Your cards, waiting for others 1", "Waiting for others 1", "Continues by itself 1",
    ]);
    expect(within(card).getByText("The plan waits for approval")).toBeInTheDocument();
    expect(within(card).getByText("Read the plan, then approve or reject it.")).toBeInTheDocument();
    expect(within(card).getByText("You")).toBeInTheDocument();
    expect(within(card).getByText("2 hr ago")).toBeInTheDocument();
    expect(within(card).queryByText("1 task")).not.toBeInTheDocument(); // KIN-351: it holds up only itself
    expect(within(card).getByRole("link", { name: "Review and decide for Encrypt card fingerprints" })).toHaveAttribute("href", "/approvals/ap1");
    expect(within(card).getByRole("link", { name: "Encrypt card fingerprints" })).toHaveAttribute("href", "/tasks/t1");

    const waits = await item("Haptic feedback");
    expect(within(waits).getByText("Nothing: it continues by itself.")).toBeInTheDocument();
    expect(within(waits).getByText("in 2 hr")).toBeInTheDocument();
    expect(within(waits).getByText("Claude Code")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows the chain of a blocked-by card and who starts at its root", async () => {
    serve([chained]);
    await renderApp("/blockers");
    const card = await item("Charge saved cards");
    expect(within(card).getByText("The agent")).toBeInTheDocument();
    expect(within(card).getByText("3 tasks")).toBeInTheDocument();
    expect(within(card).getByText("High", { exact: false })).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Open card PAY-9 for Charge saved cards" })).toHaveAttribute("href", "/issues/PAY-9");
    expect(within(card).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["PAY-4", "PAY-9", "PAY-8"]);
    const root = within(card).getByText("Start with").nextElementSibling;
    expect(root).toHaveTextContent("PAY-8 Upgrade the SDK · ivan.p · held by: Someone marked the card as blocked");
  });

  it("shows a card's note as plain text", async () => {
    serve([note]);
    await renderApp("/blockers");
    expect(within(await item("Wallet pay")).getByText("<b>Waiting</b> for the provider")).toBeInTheDocument();
  });

  it("keeps the filters and the order in the URL and asks the API with them", async () => {
    const asked = serve([approval]);
    const user = userEvent.setup();
    await renderApp("/blockers?who=owner&kind=nonsense");
    await item("Encrypt card fingerprints");
    expect(asked[0]).toBe("?who=owner");
    expect(screen.getByLabelText("Who acts")).toHaveValue("owner");
    await user.selectOptions(screen.getByLabelText("What holds it"), "The plan waits for approval (1)");
    await user.selectOptions(screen.getByLabelText("Project"), "Alpha");
    await user.selectOptions(screen.getByLabelText("Sort by"), "Most tasks held up");
    await user.click(screen.getByRole("radio", { name: "For me (2)" }));
    await waitFor(() => expect(asked.at(-1)).toBe("?projectId=p1&kind=approval_plan&who=owner&mine=1&sort=impact"));
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    await waitFor(() => expect(asked.at(-1)).toBe("?sort=impact")); // the order is not a filter
    expect(screen.getByRole("radio", { name: "All (4)" })).toBeChecked();
  });

  it("is good news when nothing is blocked, and offers the rest when nothing waits for me", async () => {
    serve([]);
    const { container, unmount } = await renderApp("/blockers");
    const empty = await screen.findByRole("region", { name: "Nothing is held up" });
    expect(empty.querySelector("svg.kibi")).toHaveAttribute("data-mood", "success");
    await expectAccessible(container);
    unmount();

    await renderApp("/blockers?mine=1");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Show all blockers" }));
    expect(await screen.findByRole("region", { name: "Nothing is held up" })).toBeInTheDocument();
  });

  it("offers to clear filters that match nothing or name a project the user does not see", async () => {
    serve([]);
    server.use(http.get("/api/blockers", ({ request }) => (new URL(request.url).searchParams.has("projectId") ? apiError(404, "not_found") : json(list([approval])))));
    await renderApp("/blockers?projectId=gone");
    await userEvent.setup().click(within(await screen.findByRole("region", { name: "No blockers match these filters" })).getByRole("button", { name: "Clear filters" }));
    expect(await item("Encrypt card fingerprints")).toBeInTheDocument();
  });

  it("shows an error with a retry", async () => {
    serve([]);
    server.use(http.get("/api/blockers", () => apiError(500, "internal")));
    await renderApp("/blockers");
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("reads in Russian", async () => {
    serve([approval, chained]);
    await renderApp("/blockers", "ru");
    const card = await item("Encrypt card fingerprints");
    expect(within(card).getByText("План ждёт одобрения")).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Посмотреть и решить для «Encrypt card fingerprints»" })).toBeInTheDocument();
    expect(within(await item("Charge saved cards")).getByText("3 задачи")).toBeInTheDocument();
  });

  it("is a filter of Waiting for you, and the agents' queue is one click away", async () => {
    serve([approval]);
    const user = userEvent.setup();
    await renderApp("/blockers");
    await item("Encrypt card fingerprints");
    const views = screen.getByRole("navigation", { name: "Show what waits" });
    expect(within(views).getByRole("link", { name: /^Blockers/ })).toHaveAttribute("aria-current", "page");
    await user.click(screen.getByRole("link", { name: "Agent queue" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Agent queue" })).toHaveFocus();
    const menu = screen.getByRole("navigation", { name: "Main" });
    expect(within(menu).getByRole("link", { name: /^Waiting/ })).toHaveAttribute("aria-current", "page");
    expect(within(screen.getByRole("main")).getByRole("link", { name: "Waiting for you" })).toHaveAttribute("href", "/inbox");
  });
});

describe("blockers polling", () => {
  afterEach(() => {
    focusManager.setFocused(undefined);
    vi.useRealTimers();
  });

  it("asks every 5 s while the page is visible and pauses in a hidden tab", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = serve([approval]);
    await renderApp("/blockers");
    await item("Encrypt card fingerprints");
    const first = asked.length;
    await act(() => vi.advanceTimersByTimeAsync(5_100));
    await waitFor(() => expect(asked.length).toBeGreaterThan(first));
    act(() => focusManager.setFocused(false));
    const hidden = asked.length;
    await act(() => vi.advanceTimersByTimeAsync(30_000));
    expect(asked.length).toBe(hidden);
  });
});
