// KIN-271: nine menu items instead of nineteen. Every page keeps its address; a page without an item of its own is a
// filter of "Waiting for you", a tab of "Machines", or a section of "Settings".
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import type { Me } from "../api/types";
import { json, owner, server } from "../test/msw";
import { expectAccessible, renderApp } from "../test/render";
import { stubViewport } from "../test/viewport";
// oxlint-disable-next-line import/default -- Vite gives the file's text as the default export
import app from "./App.tsx?raw";
import { navPageOf } from "./navigation";

const member: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };
const as = (me: Me) => server.use(http.get("/api/auth/me", () => json(me)));
const menu = (name = "Main") => screen.getByRole("navigation", { name });
const group = (name: string, nav = "Main") =>
  within(within(menu(nav)).getByRole("list", { name }))
    .getAllByRole("link")
    .map((a) => [a.textContent, a.getAttribute("href")]);
const alert = {
  id: "a1", kind: "runner_offline", severity: "warning", subject: "r1", details: {}, state: "OPEN", occurrences: 1,
  firstSeenAt: "2026-11-26T10:00:00Z", lastSeenAt: "2026-11-26T10:00:00Z", ackedAt: null, closedAt: null, canManage: true,
};
const waits = () =>
  server.use(
    http.get("/api/alerts", () => json([alert])),
    http.get("/api/approvals", ({ request }) =>
      json(new URL(request.url).searchParams.get("state") === "pending" ? [
        { id: "ap1", taskId: "t1", taskTitle: "Add billing", scope: "execute", reason: "plan", risk: "L2", planRevision: 1, requestedAt: alert.firstSeenAt },
        { id: "ap2", taskId: "t2", taskTitle: "Drop the table", scope: "execute", reason: "plan", risk: "L3", planRevision: 1, requestedAt: alert.firstSeenAt },
      ] : []),
    ),
  );

let restore = () => {};
afterEach(() => {
  restore();
  restore = () => {};
  localStorage.clear();
});

describe("the menu on a desktop", () => {
  beforeEach(() => {
    restore = stubViewport(1440);
  });

  it("shows the Owner nine items in three groups", async () => {
    as(owner);
    const { container } = await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    expect(group("Work")).toEqual([
      ["Overview", "/"], ["Waiting for you", "/inbox"], ["Board", "/board"], ["Tasks", "/tasks"], ["Projects", "/projects"],
    ]);
    expect(group("Infrastructure")).toEqual([["Machines", "/servers"], ["GitHub runners", "/github-runners"], ["Agents", "/agents"]]);
    expect(group("System")).toEqual([["Settings", "/settings"]]);
    expect(within(menu()).getAllByRole("link")).toHaveLength(9);
    for (const link of within(menu()).getAllByRole("link")) {
      const icons = link.querySelectorAll("svg.nav-icon");
      expect(icons).toHaveLength(1);
      expect(icons[0]).toHaveAttribute("aria-hidden", "true");
    }
    expect(screen.queryByRole("button", { name: "More" })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows a member five items", async () => {
    as(member);
    await renderApp("/", "ru");
    await screen.findByRole("heading", { level: 1, name: "Обзор" });
    expect(within(menu("Основное меню")).getAllByRole("link").map((a) => a.textContent)).toEqual([
      "Обзор", "Ждут вас", "Доска", "Задачи", "Проекты",
    ]);
  });

  it("counts what waits on Waiting for you", async () => {
    as(owner);
    waits();
    await renderApp("/");
    const link = await within(await screen.findByRole("navigation", { name: "Main" })).findByRole("link", { name: "Waiting for you 3 items" });
    expect(link.querySelector(".badge")).toHaveTextContent(/^3/);
  });

  it("keeps decisions, blockers and failures one click away as filters of one page", async () => {
    as(owner);
    waits();
    await renderApp("/inbox");
    const filters = await screen.findByRole("navigation", { name: "Show what waits" });
    await within(filters).findByRole("link", { name: "All 3 items" });
    expect(within(filters).getAllByRole("link").map((a) => a.getAttribute("href"))).toEqual(["/inbox", "/approvals", "/blockers", "/alerts"]);
    const heading = screen.getByRole("heading", { level: 1, name: "Waiting for you" });
    const failures = within(filters).getByRole("link", { name: "Failures 1 item" });
    await userEvent.setup().click(failures);
    expect(await screen.findByRole("table", { name: "Alerts" })).toBeInTheDocument();
    // The heading and the filters stay where they are, and so does the focus: only the list under them changes.
    expect(filters).toBeInTheDocument();
    expect(heading).toBeInTheDocument();
    expect(failures).toHaveAttribute("aria-current", "page");
    expect(failures).toHaveFocus();
    expect(within(menu()).getByRole("link", { name: /^Waiting for you/ })).toHaveAttribute("aria-current", "page");
  });

  it("keeps servers and runners one click away as tabs of Machines", async () => {
    as(owner);
    await renderApp("/servers");
    const tabs = await screen.findByRole("navigation", { name: "Machines" });
    expect(within(tabs).getByRole("link", { name: "Servers" })).toHaveAttribute("aria-current", "page");
    await userEvent.setup().click(within(tabs).getByRole("link", { name: "Runners" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Runners" })).toBeInTheDocument();
    expect(within(menu()).getByRole("link", { name: "Machines" })).toHaveAttribute("aria-current", "page");
  });
});

describe("settings", () => {
  beforeEach(() => {
    restore = stubViewport(1440);
  });
  const sections = ["/setup", "/integrations", "/settings/telegram", "/users", "/network", "/infrastructure/storage", "/settings/maintenance", "/audit"];

  it("lists every section with what it is for", async () => {
    as(owner);
    const { container } = await renderApp("/settings");
    expect(await screen.findByRole("heading", { level: 1, name: "Settings" })).toBeInTheDocument();
    const main = screen.getByRole("main");
    expect(within(main).getAllByRole("link").map((a) => a.getAttribute("href"))).toEqual(sections);
    expect(within(main).getByRole("link", { name: "Network" })).toHaveAccessibleDescription(/prox/i);
    await expectAccessible(container);
  });

  it("goes from section to section through its own navigation", async () => {
    as(owner);
    await renderApp("/users", "ru");
    const nav = await screen.findByRole("navigation", { name: "Настройки" });
    expect(within(nav).getAllByRole("link").map((a) => a.textContent)).toEqual([
      "Настройки", "Мастер настройки", "Интеграции", "Telegram", "Пользователи", "Сеть", "Хранилище", "Обслуживание", "Аудит",
    ]);
    expect(within(nav).getAllByRole("link").map((a) => a.getAttribute("href"))).toEqual(["/settings", ...sections]);
    expect(within(nav).getByRole("link", { name: "Пользователи" })).toHaveAttribute("aria-current", "page");
    expect(within(nav).getByRole("link", { name: "Настройки" })).not.toHaveAttribute("aria-current");
    await userEvent.setup().click(within(nav).getByRole("link", { name: "Аудит" }));
    const heading = await screen.findByRole("heading", { level: 1, name: "Журнал аудита" });
    await waitFor(() => expect(heading).toHaveFocus());
    expect(nav).toBeInTheDocument();
    expect(within(nav).getByRole("link", { name: "Аудит" })).toHaveAttribute("aria-current", "page");
  });

  it("does not exist for a member", async () => {
    as(member);
    await renderApp("/settings");
    expect(await screen.findByRole("heading", { level: 1, name: "Page not found" })).toBeInTheDocument();
  });
});

// Bookmarks, links in Telegram messages and in the documentation, GitHub's return address.
describe("old addresses", () => {
  beforeEach(() => {
    restore = stubViewport(1440);
  });

  it.each([
    ["/inbox", "Waiting for you", "Waiting for you"],
    ["/approvals", "Waiting for you", "Waiting for you"],
    ["/blockers", "Waiting for you", "Waiting for you"],
    ["/blockers?mine=1", "Waiting for you", "Waiting for you"],
    ["/queues?view=runners", "Agent queue", "Waiting for you"],
    ["/alerts", "Waiting for you", "Waiting for you"],
    ["/servers", "Servers", "Machines"],
    ["/servers/add", "Add server via SSH", "Machines"],
    ["/runners", "Runners", "Machines"],
    ["/github-runners", "GitHub runners", "GitHub runners"],
    ["/agents", "Agents", "Agents"],
    ["/network", "Network", "Settings"],
    ["/infrastructure/storage", "Storage", "Settings"],
    ["/users", "Users", "Settings"],
    ["/integrations", "Integrations", "Settings"],
    ["/integrations/github/callback", /GitHub/, "Settings"],
    ["/settings/telegram", "Telegram", "Settings"],
    ["/settings/maintenance", "Maintenance mode", "Settings"],
    ["/audit", "Audit log", "Settings"],
    ["/audit/review", /changes/i, "Settings"],
    ["/setup", /set ?up/i, "Settings"],
  ])("%s opens its page under its item", async (path, heading, item) => {
    as(owner);
    await renderApp(path);
    expect(await screen.findByRole("heading", { level: 1, name: heading })).toBeInTheDocument();
    const current = within(menu()).getAllByRole("link").filter((a) => a.getAttribute("aria-current") === "page");
    expect(current.map((a) => a.textContent)).toEqual([item]);
  });

  it("gives every route of the app a menu item (navigation.ts)", () => {
    const paths = [...app.matchAll(/ path="(\/[^"]*)"/g)].map((m) => m[1]!);
    expect(paths.length).toBeGreaterThan(30);
    // The account pages are in the user menu.
    expect(paths.filter((p) => !p.startsWith("/account/") && !navPageOf(p))).toEqual([]);
    expect(navPageOf("/projects/p1/board")).toBe("board");
    expect(navPageOf("/projects/p1/autonomy")).toBe("projects");
    expect(navPageOf("/issues/PAY-5")).toBe("board");
    expect(navPageOf("/no-such-page")).toBeUndefined();
    expect(navPageOf("/constructor")).toBeUndefined();
  });
});

describe("the tab bar on phones and in the Mini App", () => {
  const launch = { initData: "query_id=x&hash=abc", startParam: "", languageCode: "en" };

  it.each([["a phone", 390, null], ["the Mini App", 390, launch]])("has five tabs on %s; More opens the rest", async (_, width, telegram) => {
    restore = stubViewport(width);
    as(owner);
    waits();
    const { container } = await renderApp("/tasks", "en", telegram);
    await screen.findByRole("heading", { level: 1, name: "Tasks" });
    const bar = menu();
    expect([...bar.querySelectorAll("a, button")].map((el) => el.querySelector(".tab-text")?.textContent)).toEqual([
      "Overview", "Waiting", "Board", "Tasks", "More",
    ]);
    expect(await within(bar).findByRole("link", { name: "Waiting 3 items" })).toHaveAttribute("href", "/inbox");
    expect(within(bar).getByRole("link", { name: "Tasks" })).toHaveAttribute("aria-current", "page");
    await expectAccessible(container);

    const user = userEvent.setup();
    const more = within(bar).getByRole("button", { name: "More" });
    expect(more).toHaveAttribute("aria-haspopup", "dialog");
    await user.click(more);
    const sheet = await screen.findByRole("dialog", { name: "More" });
    expect(within(sheet).getAllByRole("link").map((a) => a.textContent)).toEqual(["Projects", "Machines", "GitHub runners", "Agents", "Settings"]);
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(more).toHaveFocus();

    await user.click(more);
    await user.click(within(await screen.findByRole("dialog", { name: "More" })).getByRole("link", { name: "Settings" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Settings" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    // The current page is behind More: the tab says so.
    expect(within(menu()).getByRole("button", { name: "More" })).toHaveAttribute("aria-current", "true");
  });

  it("leaves the place to the sidebar in a Mini App window as wide as a desktop", async () => {
    restore = stubViewport(1100);
    as(owner);
    await renderApp("/", "en", launch);
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    expect(within(menu()).getAllByRole("link")).toHaveLength(9);
    expect(screen.queryByRole("button", { name: "More" })).not.toBeInTheDocument();
  });

  it("closes the sheet on the page that is already open", async () => {
    restore = stubViewport(390);
    as(owner);
    await renderApp("/projects");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "More" }));
    const sheet = await screen.findByRole("dialog", { name: "More" });
    expect(within(sheet).getByRole("link", { name: "Projects" })).toHaveAttribute("aria-current", "page");
    await user.click(within(sheet).getByRole("link", { name: "Projects" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("gives a member Projects instead of a sheet with one page in it", async () => {
    restore = stubViewport(390);
    as(member);
    await renderApp("/", "ru");
    await screen.findByRole("heading", { level: 1, name: "Обзор" });
    const bar = menu("Основное меню");
    expect(within(bar).getAllByRole("link").map((a) => a.textContent)).toEqual(["Обзор", "Ждут вас", "Доска", "Задачи", "Проекты"]);
    expect(within(bar).queryByRole("button")).not.toBeInTheDocument();
  });
});
