// KIN-686: the rows' actions are a chunk of their own. A page waits for it with its data, so no row grows after it is shown.
import { act, screen, waitFor } from "@testing-library/react";
import { http } from "msw";
import { expect, it, vi } from "vitest";
import type { AgentQueues, Project, QueueItem } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { renderApp } from "../../test/render";

const chunk = vi.hoisted(() => {
  let arrive = () => {};
  const here = new Promise<void>((done) => (arrive = done));
  return { here, arrive: () => arrive() };
});
vi.mock("./QueueActions", async (real) => {
  await chunk.here;
  return real();
});

const at = "2026-12-01T09:00:00Z";
const project: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: at, myRole: "owner" };
const item: QueueItem = { id: "t1", taskId: "t1", taskTitle: "Add Apple Pay", kind: "step", canStop: true, canWork: true, projectId: "p1", status: "running",
  position: 0, eligibleRunners: [], since: at, startedAt: at, elapsedMs: 60_000, eta: null };
const queues: AgentQueues = { generatedAt: at, paused: false, truncated: false, agents: [], runners: [], running: [item], queue: [] };

it("shows a row together with its actions, never before them", async () => {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/agent-queues", () => json(queues)),
  );
  const { client } = await renderApp("/queues");
  await screen.findByRole("heading", { level: 1, name: "Agent queue" });
  await waitFor(() => expect(client.getQueryData(["agent-queues"])).toBeDefined());
  await waitFor(() => expect(client.isFetching()).toBe(0));
  const main = screen.getByRole("main");
  expect(main).not.toHaveTextContent("Add Apple Pay");
  await act(async () => chunk.arrive());
  await waitFor(() => expect(main).toHaveTextContent("Add Apple Pay"));
  expect(screen.getByRole("group", { name: /Add Apple Pay/ })).toBeInTheDocument();
});
