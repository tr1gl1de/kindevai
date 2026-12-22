// KIN-578: every page names itself in the browser tab: "<the thing> · <its section> · Kindevai" (WCAG 2.4.2).
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { apiError, json, owner, server } from "../test/msw";
import { renderApp } from "../test/render";
import { stubViewport } from "../test/viewport";
// oxlint-disable-next-line import/default -- Vite gives the file's text as the default export
import app from "./App.tsx?raw";
import { boundTitlePart } from "./documentTitle";

let restore = () => {};
beforeEach(() => {
  restore = stubViewport(1440);
  document.title = "Kindevai";
});
afterEach(() => {
  restore();
  localStorage.clear();
});


/** The signed-in Owner; every other read answers `status`. */
function signedIn(status = 500) {
  server.use(
    http.get("/api/auth/session", () => json({ authenticated: true, user: owner })),
    http.get("/api/setup/status", () => json({ setupRequired: false })),
    http.get("/api/*", () => apiError(status, status === 404 ? "not_found" : "internal")),
  );
}

const task = (title: string) =>
  http.get("/api/tasks/t1", () =>
    json({
      task: { id: "t1", projectId: "p1", title, state: "COMPLETED", planRevision: 0, createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:00:00Z" },
      revision: null, planning: null, execution: null, canManage: false,
      time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
    }),
  );

/** One address for every route of App.tsx: a route added without one fails the first test below. */
const samples: Record<string, string> = {
  "/": "/",
  "/projects": "/projects",
  "/projects/:id": "/projects/p1",
  "/projects/:id/:tab": "/projects/p1/settings",
  "/projects/:id/board": "/projects/p1/board",
  "/projects/:id/youtrack/:issue": "/projects/p1/youtrack/KIN-1",
  "/board": "/board",
  "/issues/:key": "/issues/KIN-1",
  "/tasks": "/tasks",
  "/tasks/:id": "/tasks/t1",
  "/tasks/:id/talk": "/tasks/t1/talk",
  "/tasks/:id/chat": "/tasks/t1/chat",
  "/tasks/:id/plan/revisions/:n": "/tasks/t1/plan/revisions/2",
  "/inbox": "/inbox",
  "/approvals": "/approvals",
  "/blockers": "/blockers",
  "/alerts": "/alerts",
  "/queues": "/queues",
  "/approvals/:id": "/approvals/a1",
  "/account/security": "/account/security",
  "/account/notifications": "/account/notifications",
  "/account/password": "/account/password",
  "/machines": "/machines",
  "/machines/add": "/machines/add",
  "/machines/:id": "/machines/r1",
  "/machines/:id/policy": "/machines/r1/policy",
  "/servers/*": "/servers",
  "/runners/*": "/runners",
  "/github-runners": "/github-runners",
  "/github-runners/new": "/github-runners/new",
  "/github-runners/:id": "/github-runners/g1",
  "/agents": "/agents",
  "/settings": "/settings",
  "/setup": "/setup",
  "/integrations/github?/callback?": "/integrations",
  "/settings/telegram": "/settings/telegram",
  "/users": "/users",
  "/network": "/network",
  "/infrastructure/storage": "/infrastructure/storage",
  "/settings/maintenance": "/settings/maintenance",
  "/audit": "/audit",
  "/audit/review": "/audit/review",
  "*": "/no-such-page",
};

describe("the tab title of every route", () => {
  it("has a sample address for every route", () => {
    const paths = [...app.matchAll(/<Route path="([^"]*)"/g)].map((m) => m[1]!);
    expect(paths.length).toBeGreaterThan(30);
    expect(Object.keys(samples)).toEqual(expect.arrayContaining(paths));
  });

  it.each(Object.entries(samples))("%s names the page when its data fails", async (_route, address) => {
    signedIn();
    await renderApp(address);
    await waitFor(() => {
      const h1 = document.querySelector("h1.page-heading");
      expect(h1).not.toBeNull();
      expect(document.title).toContain(h1!.textContent);
      expect(document.title).toMatch(/ · Kindevai$/);
    });
  });

  it.each([
    ["/tasks/t1", "Task not found · Tasks · Kindevai"],
    ["/machines/r1", "Machine not found · Machines · Kindevai"],
    ["/approvals/a1", "Approval not found · Waiting for you · Kindevai"],
    ["/no-such-page", "Page not found · Kindevai"],
  ])("%s says what was not found", async (address, title) => {
    signedIn(404);
    await renderApp(address);
    await waitFor(() => expect(document.title).toBe(title));
  });
});

describe("the tab title", () => {
  it("follows the navigation and the language", async () => {
    signedIn();
    await renderApp("/tasks");
    const user = userEvent.setup();
    await waitFor(() => expect(document.title).toBe("Tasks · Kindevai"));
    await user.click(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Projects" }));
    await waitFor(() => expect(document.title).toBe("Projects · Kindevai"));
    // The page takes the focus to its heading; only then does a menu opened by hand stay open.
    await waitFor(() => expect(screen.getByRole("heading", { level: 1, name: "Projects" })).toHaveFocus());
    await user.click(screen.getByRole("button", { name: "User menu: owner" }));
    await user.selectOptions(await screen.findByRole("combobox", { name: "Language" }), "ru");
    await waitFor(() => expect(document.title).toBe("Проекты · Kindevai"));
  });

  it("tells the pages of one menu item apart", async () => {
    signedIn();
    await renderApp("/approvals", "ru");
    await waitFor(() => expect(document.title).toBe("Решения · Ждут вас · Kindevai"));
  });

  it("names a section of Settings before Settings", async () => {
    signedIn();
    await renderApp("/users");
    await waitFor(() => expect(document.title).toBe("Users · Settings · Kindevai"));
  });

  it("says whose plan revision it is, once known", async () => {
    signedIn();
    server.use(
      http.get("/api/tasks/t1/revisions/2", () =>
        json({
          task: { id: "t1", title: "Add login", state: "READY", planRevision: 2 },
          revision: { number: 2, hash: "a".repeat(64), risk: "L1", createdBy: "chat", createdAt: "2026-11-24T10:00:00Z",
            plan: { summary: "Login", risk: "L1", maxParallel: 1, steps: [], tests: [], contracts: [], migrations: [], docs: [] } },
          previous: null,
          changes: [],
        }),
      ),
    );
    await renderApp("/tasks/t1/plan/revisions/2");
    await waitFor(() => expect(document.title).toBe("Plan revision 2 · Add login · Tasks · Kindevai"));
  });

  it("names the task once its data arrives", async () => {
    signedIn();
    server.use(task("Add login"));
    await renderApp("/tasks/t1");
    await waitFor(() => expect(document.title).toBe("Add login · Tasks · Kindevai"));
  });

  it("names the project", async () => {
    signedIn();
    server.use(http.get("/api/projects/p1", () => json({ id: "p1", name: "Billing", createdAt: "2026-11-24T10:00:00Z", canManage: true, members: [] })));
    await renderApp("/projects/p1");
    await waitFor(() => expect(document.title).toBe("Billing · Projects · Kindevai"));
  });

  it("puts the task's title in as bounded plain text", async () => {
    signedIn();
    server.use(task(`<b>Hi</b>\u202e\n\t${"x".repeat(200)}`));
    await renderApp("/tasks/t1");
    await waitFor(() => expect(document.title).toBe(`<b>Hi</b> ${"x".repeat(69)}… · Tasks · Kindevai`));
    expect(document.querySelector("title")!.children).toHaveLength(0);
  });

  it("keeps nothing of the page after the session ends", async () => {
    signedIn();
    server.use(task("Secret plan"));
    const { client } = await renderApp("/tasks/t1");
    await waitFor(() => expect(document.title).toBe("Secret plan · Tasks · Kindevai"));
    server.use(http.get("/api/auth/session", () => json({ authenticated: false })));
    await client.invalidateQueries({ queryKey: ["me"] });
    await waitFor(() => expect(document.title).toMatch(/^Sign in.* · Kindevai$/));
    expect(document.title).not.toContain("Secret");
    expect(document.title).not.toContain("Tasks");
  });

  it("is left alone in the Telegram Mini App", async () => {
    signedIn();
    await renderApp("/tasks", "en", { initData: "x", startParam: "", languageCode: "en" });
    await screen.findByRole("heading", { level: 1, name: "Tasks" });
    expect(document.title).toBe("Kindevai");
  });
});

describe("boundTitlePart", () => {
  it("is at most 80 characters and never splits a symbol", () => {
    expect([...boundTitlePart("🐝".repeat(100))]).toHaveLength(80);
    expect(boundTitlePart("🐝".repeat(100)).endsWith("🐝…")).toBe(true);
    expect(boundTitlePart("  a \u2066 b\u0007  ")).toBe("a b");
  });
});
