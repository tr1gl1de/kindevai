// KIN-686: the chunk of the rows' actions that never answers. A file of its own: the page remembers a chunk once it is here.
import { screen } from "@testing-library/react";
import { http } from "msw";
import { expect, it, vi } from "vitest";
import type { AgentQueues, Project, QueueItem, Runner } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { renderApp } from "../../test/render";
import { FIRST_READ_WAIT_MS } from "../../ui/useCappedWait";

vi.mock("./QueueActions", () => new Promise<never>(() => {}));

const at = "2026-12-01T09:00:00Z";
const project: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: at, myRole: "owner" };
const item: QueueItem = { id: "t1", taskId: "t1", taskTitle: "Add Apple Pay", kind: "step", canStop: true, canWork: true, projectId: "p1", status: "running",
  position: 0, eligibleRunners: [], since: at, startedAt: at, elapsedMs: 60_000, eta: null };
const queues: AgentQueues = { generatedAt: at, paused: false, truncated: false, agents: [], runners: [], running: [item], queue: [] };

const runner: Runner = { id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: at, approvedAt: at, disabledAt: null, revokedAt: null, lastSeenAt: at, projects: [],
  availability: "online", lastHeartbeatAt: at, capabilities: null };

it.each(["/queues", "/machines/r1?tab=work"])("%s shows the rows without their buttons when the code does not come", async (path) => {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/agent-queues", () => json({ ...queues, running: [{ ...item, runnerId: "r1" }], runners: [{ id: "r1", name: "build-01", availability: "online", maxParallel: 1, busy: 1, running: [{ ...item, runnerId: "r1" }], queued: [] }] } satisfies AgentQueues)),
    http.get("/api/runners/:id", () => json(runner)),
    http.get("/api/runners/:id/metrics", () => apiError(404, "not_found")),
  );
  await renderApp(path);
  expect(await screen.findByText("Add Apple Pay", { selector: "main *" }, { timeout: FIRST_READ_WAIT_MS * 4 })).toBeInTheDocument();
  expect(screen.getByRole("main").querySelector(".skeleton")).toBeNull();
  expect(screen.queryByRole("group", { name: /Add Apple Pay/ })).toBeNull();
});
