// KIN-162: every page-level empty list greets with Kibi, says why in one line and offers the next action; nested
// small lists stay without Kibi; error states never show it.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Me, Project, TaskList } from "../api/types";
import { primaryOverflow } from "./hierarchy";
import { apiError, json, owner, server } from "./msw";
import { expectAccessible, renderApp } from "./render";

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
const member: Me = { ...owner, id: "u2", login: "bob", role: "user" };
const noTasks: TaskList = { tasks: [], total: { ms: 0, status: "none" } };

const signedIn = (me: Me = owner) => server.use(http.get("/api/auth/me", () => json(me)));

/** The page's empty state: a region named by its heading, with Kibi in the given mood (or none). */
async function emptyState(title: string | RegExp, mood: "idle" | "success" | "none" = "idle") {
  const region = await screen.findByRole("region", { name: title });
  const moods = [...region.querySelectorAll("svg.kibi")].map((k) => k.getAttribute("data-mood"));
  expect(moods).toEqual(mood === "none" ? [] : [mood]);
  return region;
}

describe("page-level empty states", () => {
  it("projects: the Owner creates the first project from the empty state", async () => {
    signedIn();
    const { container } = await renderApp("/projects");
    const region = await emptyState("No projects yet");
    expect(within(region).getByText(/groups its repositories, people and tasks/)).toBeInTheDocument();
    // The empty state carries the one primary action; the heading button would repeat it.
    expect(screen.queryByRole("button", { name: "New project" })).not.toBeInTheDocument();
    await userEvent.setup().click(within(region).getByRole("button", { name: "Create project" }));
    expect(await screen.findByLabelText("Name")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "No projects yet" })).not.toBeInTheDocument();
    expect(primaryOverflow(container)).toEqual([]);
  });

  it("projects: a member is told whom to ask, without an action", async () => {
    signedIn(member);
    await renderApp("/projects");
    const region = await emptyState("No projects yet");
    expect(within(region).getByText(/Ask the Owner to add you/)).toBeInTheDocument();
    expect(within(region).queryByRole("button")).not.toBeInTheDocument();
  });

  it("tasks: New task moves to the create form, Connect YouTrack links to integrations", async () => {
    signedIn();
    server.use(
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks", () => json(noTasks)),
    );
    const { container } = await renderApp("/tasks");
    const region = await emptyState("No tasks yet");
    expect(within(region).getByRole("link", { name: "Connect YouTrack" })).toHaveAttribute("href", "/integrations");
    await userEvent.setup().click(within(region).getByRole("button", { name: "New task" }));
    expect(await screen.findByLabelText("Title")).toHaveFocus();
    expect(primaryOverflow(container)).toEqual([]);
    await expectAccessible(container);
  });

  it("tasks: without a project the Owner is sent to create one first", async () => {
    signedIn();
    server.use(http.get("/api/tasks", () => json(noTasks)));
    await renderApp("/tasks");
    const region = await emptyState("No tasks yet");
    expect(within(region).getByText("Tasks live in a project. Create one first.")).toBeInTheDocument();
    expect(within(region).getByRole("link", { name: "Create project" })).toHaveAttribute("href", "/projects");
    expect(within(region).queryByRole("button", { name: "New task" })).not.toBeInTheDocument();
  });

  it("machines: Add machine issues a token and shows the install command", async () => {
    signedIn();
    server.use(
      http.get("/api/runners/enrollment-tokens", () => json([])),
      http.post("/api/runners/enrollment-tokens", () =>
        json({ enrollmentToken: { id: "t1", state: "pending", createdAt: "2026-12-07T10:00:00Z", expiresAt: "2026-12-07T11:00:00Z" }, token: "secret-token", install: { server: "", version: "", ciWorkloads: false } }, 201),
      ),
    );
    const { container } = await renderApp("/machines");
    const region = await emptyState("No machines yet");
    expect(within(region).getByText(/machine is where the AI CLIs run/)).toBeInTheDocument();
    // KIN-188: one term for adding a runner; with no runner it is offered once, in the empty state.
    expect(screen.getAllByRole("button", { name: "Add machine" })).toHaveLength(1);
    expect(primaryOverflow(container)).toEqual([]);
    await userEvent.setup().click(within(region).getByRole("button", { name: "Add machine" }));
    expect(await screen.findByText("secret-token")).toBeInTheDocument();
    expect(screen.getByText(/install\.sh \| sh -s -- runner --server/)).toBeInTheDocument();
  });

  // KIN-284: one thing to do, not a "Continue" that leads nowhere.
  it("GitHub runner deployment: without a machine the only button adds one", async () => {
    signedIn();
    const { container } = await renderApp("/github-runners/new");
    const region = await emptyState("No machines yet");
    expect(within(region).getByRole("link", { name: "Add a machine" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Continue" })).not.toBeInTheDocument();
    expect(primaryOverflow(container)).toEqual([]);
  });

  // KIN-284: the Owner was told to ask the Owner.
  it("board: without a project the Owner creates one", async () => {
    signedIn();
    await renderApp("/board");
    const region = await emptyState("No projects yet");
    expect(within(region).getByRole("link", { name: "Create project" })).toHaveAttribute("href", "/projects");
    expect(within(region).queryByText(/Ask the Owner/)).not.toBeInTheDocument();
  });

  it("approvals: nothing waiting is a success, with why", async () => {
    signedIn();
    server.use(http.get("/api/approvals", () => json([])));
    await renderApp("/approvals");
    const region = await emptyState("Nothing waits for a decision.", "success");
    expect(within(region).getByText(/needs your decision, it shows up here/)).toBeInTheDocument();
  });

  it("alerts: no active alert is a success, with why", async () => {
    signedIn();
    await renderApp("/alerts");
    const region = await emptyState("No active alerts.", "success");
    expect(within(region).getByText(/Kindevai watches machines, integrations and CI/)).toBeInTheDocument();
  });

  it("audit: an empty log greets with Kibi", async () => {
    signedIn();
    server.use(
      http.get("/api/audit", () => json({ events: [], nextCursor: null })),
      http.get("/api/audit/kinds", () => json([])),
    );
    await renderApp("/audit");
    const region = await emptyState("No events");
    expect(within(region).getByText("Nothing has been recorded yet.")).toBeInTheDocument();
  });

  it("users: only the Owner so far — Invite opens the invitation form", async () => {
    signedIn();
    server.use(
      http.get("/api/users", () => json([owner])),
      http.get("/api/projects", () => json([alpha])),
    );
    const { container } = await renderApp("/users");
    const region = await emptyState("Just you so far");
    await userEvent.setup().click(within(region).getByRole("button", { name: "Invite a person" }));
    expect(within(screen.getByRole("dialog", { name: "Invite a person" })).getByLabelText("Project")).toBeInTheDocument();
    // The invitation list below is a nested small list: no second Kibi.
    expect(container.querySelectorAll("svg.kibi")).toHaveLength(1);
    await expectAccessible(container);
  });

  it("users: without a project, Invite says what comes first", async () => {
    signedIn();
    server.use(http.get("/api/users", () => json([owner])));
    await renderApp("/users");
    const region = await emptyState("Just you so far");
    await userEvent.setup().click(within(region).getByRole("button", { name: "Invite a person" }));
    expect(within(screen.getByRole("dialog", { name: "Invite a person" })).getByRole("link", { name: "Go to projects" })).toBeInTheDocument();
  });

  it("errors never show Kibi", async () => {
    signedIn();
    server.use(http.get("/api/projects", () => apiError(500, "internal")));
    const { container } = await renderApp("/projects");
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(container.querySelectorAll("svg.kibi")).toHaveLength(0);
  });

  it("is in Russian too", async () => {
    signedIn();
    server.use(http.get("/api/tasks", () => json(noTasks)));
    await renderApp("/projects", "ru");
    const region = await emptyState("Проектов пока нет");
    expect(within(region).getByRole("button", { name: "Создать проект" })).toBeInTheDocument();
  });
});

describe("nested empty lists", () => {
  it("project members and repositories stay without Kibi and say what to do", async () => {
    signedIn();
    server.use(
      http.get("/api/projects/p1", () => json(alpha)),
      http.get("/api/projects/p1/members", () => json([])),
      http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: [] })),
    );
    // KIN-160: members and repositories are separate tabs of the project page.
    const members = await renderApp("/projects/p1/members");
    await emptyState("No members yet", "none");
    expect(members.container.querySelectorAll("svg.kibi")).toHaveLength(0);
    members.unmount();
    const { container } = await renderApp("/projects/p1/repositories");
    await emptyState("No repositories yet", "none");
    expect(container.querySelectorAll("svg.kibi")).toHaveLength(0);
  });
});
