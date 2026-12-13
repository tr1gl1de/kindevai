// KIN-156: at most one primary (Honey) button per view or section on the surfaces migrated to the shared components;
// the page heading area counts as the view's own scope.
import { screen } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Project, Runner, TaskList } from "../api/types";
import { primaryOverflow } from "./hierarchy";
import { json, owner, server } from "./msw";
import { renderApp } from "./render";

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
const pending: Runner = {
  id: "r1", status: "pending", fingerprint: "SHA256:x", publicKey: "k", hostname: "wsl-box", os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: "2026-11-24T10:00:00Z", approvedAt: null, disabledAt: null, revokedAt: null, lastSeenAt: null,
  projects: [], availability: "never_connected", lastHeartbeatAt: null, capabilities: null,
};

describe("one primary action per section", () => {
  it.each([
    ["/", "Overview", null],
    ["/tasks", "Tasks", "New task"],
    ["/machines", "Machines", "Add machine"],
    ["/machines/r1", "wsl-box", "Approve machine"],
    ["/inbox", "Waiting for you", null],
    ["/approvals", "Waiting for you", null],
    ["/alerts", "Waiting for you", null],
    ["/users", "Users", "Invite a person"],
  ])("%s", async (route, heading, primary) => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks", () => json<TaskList>({ tasks: [], total: { ms: 0, status: "none" } })),
      http.get("/api/runners", () => json([pending])),
      http.get("/api/runners/r1", () => json(pending)),
      http.get("/api/runners/enrollment-tokens", () => json([])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/users", () => json([owner])),
    );
    const { container } = await renderApp(route);
    expect(await screen.findByRole("heading", { level: 1, name: heading })).toBeInTheDocument();
    // Wait for the page's own primary action, so the check runs on the loaded page.
    if (primary) await screen.findByRole("button", { name: primary });
    expect(primaryOverflow(container)).toEqual([]);
  });
});
