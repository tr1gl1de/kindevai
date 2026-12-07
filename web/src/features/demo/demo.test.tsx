// KIN-154: demo mode. The header says "Demo data" only when the Control Plane serves the demo dataset, and the mock
// planner controls are a secondary "Demo" action shown in demo mode (or a developer build), never in production.
import { screen, within } from "@testing-library/react";
import { http } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Health, Project, TaskDetail } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { devBuild } from "./build";

vi.mock("./build", () => ({ devBuild: vi.fn<() => boolean>(() => false) })); // a production bundle

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };
const created: TaskDetail = {
  task: { id: "t1", projectId: "p1", title: "Export disputes to CSV", state: "CREATED", planRevision: 0,
    createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:00:00Z" },
  revision: null, planning: null, execution: null, canManage: true, canMergeWithoutCI: false, pullRequests: [],
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
};

function signedIn(demo: boolean) {
  server.use(
    http.get("/api/health", () => json<Health>({ status: "ok", version: "test", ...(demo ? { demo: true } : {}) })),
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1", () => json(created)),
  );
}

describe("demo mode", () => {
  beforeEach(() => vi.mocked(devBuild).mockReturnValue(false));

  it("shows the Demo data badge in the header and the mock planner as a Demo action", async () => {
    signedIn(true);
    const { container } = await renderApp("/tasks/t1");
    expect(await within(await screen.findByRole("banner")).findByText("Demo data")).toBeInTheDocument();
    const demo = await screen.findByRole("form", { name: /Demo.*Live run with the mock planner/ });
    const plan = within(demo).getByRole("button", { name: "Plan with the mock planner" });
    expect(plan).not.toHaveClass("primary"); // a secondary action next to the real ones
    await expectAccessible(container);
  });

  it("says Демо-данные in Russian", async () => {
    signedIn(true);
    await renderApp("/tasks/t1", "ru");
    expect(await within(await screen.findByRole("banner")).findByText("Демо-данные")).toBeInTheDocument();
    expect(await screen.findByRole("form", { name: /Демо/ })).toBeInTheDocument();
  });

  it("hides the badge and the mock planner on a real installation in a production build", async () => {
    signedIn(false);
    await renderApp("/tasks/t1");
    expect(await screen.findByRole("heading", { level: 1, name: "Export disputes to CSV" })).toBeInTheDocument();
    expect(screen.queryByText("Demo data")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Plan with the mock planner" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Plan with AI" })).toBeInTheDocument();
  });

  it("keeps the mock planner for developers", async () => {
    vi.mocked(devBuild).mockReturnValue(true);
    signedIn(false);
    await renderApp("/tasks/t1");
    expect(await screen.findByRole("button", { name: "Plan with the mock planner" })).toBeInTheDocument();
    expect(screen.queryByText("Demo data")).not.toBeInTheDocument();
  });
});
