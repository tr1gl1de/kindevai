// KIN-160: the project page as a header with counters and tabs (Overview, Members, Repositories & YouTrack, Risk
// policy, AI agents) with deep links, one Save per form that turns primary only with unsaved changes, and a guard
// that asks before unsaved changes are thrown away.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import type { Me, Member, Project, RiskPolicy, TaskList, TaskListItem } from "../../api/types";
import { primaryOverflow } from "../../test/hierarchy";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const web: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };
const bob: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
const members: Member[] = [
  { userId: "u2", login: "bob", role: "member" },
  { userId: "u3", login: "alice", role: "project_admin" },
];
const time = { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false } as const;
const task = (id: string, title: string, state: TaskListItem["state"], updatedAt: string): TaskListItem => ({
  id, projectId: "p1", title, state, planRevision: 1, createdAt: "2026-12-01T10:00:00Z", updatedAt, time: { ...time },
});
const tasks: TaskList = {
  tasks: [
    task("t1", "Fix VAT rounding", "RUNNING", "2026-12-05T10:00:00Z"),
    task("t2", "Add audit export", "AWAITING_APPROVAL", "2026-12-04T10:00:00Z"),
    task("t3", "Bump Go", "COMPLETED", "2026-12-03T10:00:00Z"),
    task("t4", "Flaky test", "FAILED", "2026-12-02T10:00:00Z"),
  ],
  total: { ms: 5_400_000, status: "complete" },
};
const policy: RiskPolicy = {
  custom: false,
  rules: [
    { category: "paths", risk: "L2", patterns: ["**/auth/**"] },
    { category: "migrations", risk: "L2", patterns: [] },
  ],
};

function setup(me: Me = owner, project: Project = web) {
  let queried = "";
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/projects/p1", () => json(project)),
    http.get("/api/projects/p1/members", () => json(members)),
    http.get("/api/tasks", ({ request }) => {
      queried = new URL(request.url).search;
      return json(tasks);
    }),
    http.get("/api/projects/p1/integrations", () =>
      json({ projectId: "p1", youtrackProject: "KIN", repositories: [
        { id: "r1", owner: "acme", name: "web", fullName: "acme/web", integrationBranch: "dev", protectedBranches: ["main", "master"],
          createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:00:00Z" },
      ] }),
    ),
    http.get("/api/projects/p1/risk-policy", () => json(policy)),
    http.put("/api/projects/p1/risk-policy", async ({ request }) => json({ custom: true, ...((await request.json()) as object) })),
    http.get("/api/projects/p1/agents", () => json({ agents: [], bindings: [] })),
  );
  return { queried: () => queried };
}

/** The value next to a label in the header's "at a glance" list. */
function stat(label: string, group = "Project at a glance"): string {
  const list = screen.getByRole("region", { name: group });
  const dt = within(list).getByText(label);
  return dt.closest(".details-row")?.querySelector("dd")?.textContent ?? "";
}

const tabNames = () => screen.getAllByRole("tab").map((x) => x.textContent);

describe("project page (KIN-160)", () => {
  it("shows the header with the slug, my role and the project's counters", async () => {
    const api = setup();
    const { container } = await renderApp("/projects/p1");
    expect(await screen.findByRole("heading", { level: 1, name: "Web" })).toBeInTheDocument();
    expect(screen.getByText("web")).toBeInTheDocument();
    await waitFor(() => expect(stat("Active tasks")).toBe("2"));
    expect(stat("Completed")).toBe("1");
    expect(await waitFor(() => stat("Members"))).toBe("2");
    await waitFor(() => expect(stat("Repositories")).toBe("1"));
    expect(api.queried()).toContain("projectId=p1");
    // KIN-145's switch stays on the page.
    expect(screen.getByRole("switch", { name: "Mute notifications for this project" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("offers every section as a tab to the Owner and the reading ones to a member", async () => {
    setup();
    const first = await renderApp("/projects/p1");
    expect(await screen.findByRole("tablist", { name: "Project sections" })).toBeInTheDocument();
    expect(tabNames()).toEqual(["Overview", "Members", "Repositories & YouTrack", "Tracker", "Autonomy", "Risk policy", "AI agents"]);
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    first.unmount();

    setup(bob, { ...web, myRole: "member" });
    await renderApp("/projects/p1");
    await screen.findByRole("tablist", { name: "Project sections" });
    expect(tabNames()).toEqual(["Overview", "Members", "Repositories & YouTrack", "Tracker"]);
    // Without access to the repository registry the counter is left out rather than shown as zero.
    await waitFor(() => expect(stat("Members")).toBe("2"));
    expect(screen.queryByText("Repositories", { selector: "dt" })).not.toBeInTheDocument();
  });

  it("opens a tab from a deep link, links each tab and moves focus to the section heading", async () => {
    setup();
    await renderApp("/projects/p1/risk-policy");
    expect(await screen.findByRole("tab", { name: "Risk policy" })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByRole("region", { name: "Risk policy" })).toBeInTheDocument();

    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "Members" }));
    expect(screen.getByRole("tab", { name: "Members" })).toHaveAttribute("aria-selected", "true");
    await waitFor(() => expect(screen.getByRole("heading", { level: 2, name: "Members" })).toHaveFocus());

    // Arrow keys follow WAI-ARIA tabs: the selection moves and focus stays on the tab.
    screen.getByRole("tab", { name: "Members" }).focus();
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "Repositories & YouTrack" })).toHaveFocus();
    expect(screen.getByRole("tab", { name: "Repositories & YouTrack" })).toHaveAttribute("aria-selected", "true");
  });

  it("falls back to the overview for an unknown or forbidden tab", async () => {
    setup(bob, { ...web, myRole: "member" });
    await renderApp("/projects/p1/risk-policy");
    expect(await screen.findByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    expect(screen.queryByRole("region", { name: "Risk policy" })).not.toBeInTheDocument();
  });

  it("shows the project's KPIs and recent tasks on the overview", async () => {
    setup();
    const { container } = await renderApp("/projects/p1");
    const overview = await screen.findByRole("region", { name: "Overview" });
    expect(await within(overview).findByRole("link", { name: "Fix VAT rounding" })).toHaveAttribute("href", "/tasks/t1");
    expect(within(overview).getByText("Awaiting approval", { selector: "dt" })).toBeInTheDocument();
    expect(within(overview).getByText("Failed", { selector: "dt" })).toBeInTheDocument();
    expect(within(overview).getByText("1 hr 30 min")).toBeInTheDocument();
    expect(within(overview).getByRole("link", { name: "All tasks of this project" })).toHaveAttribute("href", "/tasks?projectId=p1");
    await expectAccessible(container);
  });

  it("keeps YouTrack in one place, next to the repositories", async () => {
    setup();
    const { container } = await renderApp("/projects/p1/repositories");
    const youtrack = await screen.findByRole("region", { name: "YouTrack" });
    expect(await within(youtrack).findByLabelText("YouTrack project")).toHaveValue("KIN");
    expect(await screen.findByRole("region", { name: "Repositories" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Integrations" })).not.toBeInTheDocument();
    expect(screen.getAllByLabelText("YouTrack project")).toHaveLength(1);
    expect(primaryOverflow(container)).toEqual([]);
    await expectAccessible(container);
  });

  it("makes Save primary only with unsaved changes and keeps it in a sticky footer", async () => {
    setup();
    const { container } = await renderApp("/projects/p1/risk-policy");
    const section = await screen.findByRole("region", { name: "Risk policy" });
    const save = await within(section).findByRole("button", { name: "Save risk policy" });
    expect(save).not.toHaveClass("primary");
    expect(save.closest(".form-footer")).toHaveClass("sticky");
    expect(within(section).queryByText("Unsaved changes")).not.toBeInTheDocument();

    const user = userEvent.setup();
    await fill(user, within(section).getByLabelText("Paths: patterns"), "\nbilling/**");
    expect(within(section).getByText("Unsaved changes")).toBeInTheDocument();
    expect(save).toHaveClass("primary");
    expect(primaryOverflow(container)).toEqual([]);

    await user.click(save);
    await expectStatus("Risk policy saved.");
    await waitFor(() => expect(within(section).queryByText("Unsaved changes")).not.toBeInTheDocument());
  });

  it("asks before unsaved changes are lost on a tab change or a link", async () => {
    setup();
    await renderApp("/projects/p1/risk-policy");
    const section = await screen.findByRole("region", { name: "Risk policy" });
    const user = userEvent.setup();
    const paths = await within(section).findByLabelText("Paths: patterns");
    await fill(user, paths, "\nbilling/**");

    await user.click(screen.getByRole("tab", { name: "Members" }));
    let dialog = screen.getByRole("alertdialog", { name: "Discard unsaved changes?" });
    await user.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    expect(screen.getByRole("tab", { name: "Risk policy" })).toHaveAttribute("aria-selected", "true");
    expect(within(section).getByLabelText("Paths: patterns")).toHaveValue("**/auth/**\nbilling/**");

    // The arrow keys ask too; until the change is confirmed focus does not move to a tab that is not selected.
    screen.getByRole("tab", { name: "Risk policy" }).focus();
    await user.keyboard("{ArrowRight}");
    dialog = screen.getByRole("alertdialog", { name: "Discard unsaved changes?" });
    await user.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    expect(screen.getByRole("tab", { name: "AI agents" })).not.toHaveFocus();
    expect(screen.getByRole("tab", { name: "Risk policy" })).toHaveAttribute("aria-selected", "true");

    // A link elsewhere in the app (the sidebar) is held back the same way.
    await user.click(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Tasks" }));
    dialog = screen.getByRole("alertdialog", { name: "Discard unsaved changes?" });
    await user.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    expect(screen.getByRole("heading", { level: 1, name: "Web" })).toBeInTheDocument();

    await user.click(screen.getByRole("tab", { name: "Members" }));
    dialog = screen.getByRole("alertdialog", { name: "Discard unsaved changes?" });
    await user.click(within(dialog).getByRole("button", { name: "Discard changes" }));
    expect(screen.getByRole("tab", { name: "Members" })).toHaveAttribute("aria-selected", "true");

    // Clean again: switching tabs asks nothing.
    await user.click(screen.getByRole("tab", { name: "Risk policy" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("has one primary action at most on every tab", async () => {
    setup();
    for (const tab of ["", "/members", "/repositories", "/autonomy", "/risk-policy", "/agents"]) {
      const { container, unmount } = await renderApp(`/projects/p1${tab}`);
      await screen.findByRole("tablist", { name: "Project sections" });
      await waitFor(() => expect(screen.queryByText("Loading…")).not.toBeInTheDocument());
      expect(primaryOverflow(container)).toEqual([]);
      unmount();
    }
  });

  it("gives the page's text links a touch target of at least 44 px", async () => {
    setup();
    await renderApp("/projects/p1");
    const links = [
      await screen.findByRole("link", { name: "Back to projects" }),
      await screen.findByRole("link", { name: "All tasks of this project" }),
    ];
    for (const link of links) expect(link).toHaveClass("tap-link");
    const css = readFileSync(join(process.cwd(), "src/styles.css"), "utf8");
    expect(css).toMatch(/\.tap-link \{[^}]*min-height: var\(--tap\);/);
  });

  it("is translated into Russian", async () => {
    setup();
    const { container } = await renderApp("/projects/p1", "ru");
    expect(await screen.findByRole("tablist", { name: "Разделы проекта" })).toBeInTheDocument();
    expect(tabNames()).toEqual(["Обзор", "Участники", "Репозитории и YouTrack", "Трекер", "Самостоятельность", "Политика риска", "ИИ-агенты"]);
    await waitFor(() => expect(stat("Активные задачи", "Проект кратко")).toBe("2"));
    expect(await screen.findByRole("link", { name: "Все задачи проекта" })).toBeInTheDocument();
    await expectAccessible(container);
  });
});
