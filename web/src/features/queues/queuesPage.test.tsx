import { focusManager } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentQueues, Me, Project, QueueItem, Runner } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
const MIN = 60_000;
const since = new Date(Date.now() - 20 * MIN).toISOString();

const queued = (q: Partial<QueueItem> & Pick<QueueItem, "id" | "taskTitle">): QueueItem => ({
  kind: "step", canStop: false, canWork: false, taskId: q.id, projectId: "p1", status: "waiting", position: 0, eligibleRunners: [], since, elapsedMs: 0, eta: null, ...q,
});
const running = queued({
  id: "t1", taskTitle: "Add Apple Pay", status: "running", phase: "implement", stepTitle: "Apple Pay button", agent: "claude",
  runnerId: "runner-one", startedAt: since, elapsedMs: 20 * MIN + 12_000, eta: { estimate: true, startInMs: 0, finishInMs: 15 * MIN, medianMs: 35 * MIN, samples: 12 },
});
const overdue = queued({
  id: "t2", taskTitle: "Retry captures", status: "running", phase: "review", agent: "codex", runnerId: "runner-two", startedAt: since,
  elapsedMs: 90 * MIN, eta: { estimate: true, startInMs: 0, finishInMs: 0, medianMs: 30 * MIN, samples: 8 },
});
// The API's order: a low number first, whatever the kind or the age.
const first = queued({
  id: "t3", taskTitle: "3-D Secure challenge", kind: "task", position: 1, priority: "critical", issue: { provider: "local", key: "PAY-3" }, phase: "implement",
  agent: "claude", waitReason: "runners_busy", waitDetail: "every runner is at its limit", eligibleRunners: ["runner-one", "runner-two"],
  eta: { estimate: true, startInMs: 38 * MIN, finishInMs: 76 * MIN, medianMs: 38 * MIN, samples: 12 },
});
const second = queued({
  id: "t4", taskTitle: "Alert on lag", kind: "planning", position: 2, status: "next", phase: "plan", agent: "claude", runnerId: "runner-one",
  eligibleRunners: ["runner-one"], priority: "normal",
});
const third = queued({ id: "t5", taskTitle: "GPU benchmark", position: 3, phase: "implement", waitReason: "no_compatible_runner", waitDetail: "no runner has: gpu" });
const held = queued({ id: "t6", taskTitle: "Encrypt fingerprints", kind: "held", waitReason: "approval" });

const queues: AgentQueues = {
  generatedAt: since, paused: false, truncated: false,
  runners: [
    { id: "runner-one", name: "build-01", availability: "online", maxParallel: 2, busy: 1, running: [running], queued: [first, second] },
    { id: "runner-two", name: "gpu-lab", availability: "offline", maxParallel: 0, busy: 1, running: [overdue], queued: [first] },
  ],
  agents: [{ agent: "claude", running: [running], queued: [first, second] }, { agent: "codex", running: [overdue], queued: [] }],
  running: [running, overdue],
  queue: [first, second, third, held],
};

function serve(q: AgentQueues = queues, me: Me = owner) {
  const asked = { n: 0 };
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/agent-queues", () => {
      asked.n++;
      return json(q);
    }),
  );
  return asked;
}

const part = (name: RegExp) => screen.findByRole("region", { name });
const titles = (el: HTMLElement) => within(el).getAllByRole("article").map((a) => within(a).getByRole("link").textContent);

describe("agent queue page", () => {
  it("lists what runs, what starts next in the API's order with the reason and an estimate, and what is on hold", async () => {
    serve();
    const { container } = await renderApp("/queues");
    const now = await part(/^Running now/);
    const pay = within(now).getByRole("article", { name: "Add Apple Pay" });
    await waitFor(() => expect(pay).toHaveTextContent("Alpha"));
    expect(pay).toHaveTextContent("Coding: Apple Pay button");
    expect(pay).toHaveTextContent("build-01");
    expect(pay).toHaveTextContent("Working for 20 min");
    expect(pay).toHaveTextContent("Estimate: done in about 15 min");
    expect(within(now).getByRole("article", { name: "Retry captures" })).toHaveTextContent("Estimate: longer than usual");

    const next = await part(/^Up next/);
    expect(titles(next)).toEqual(["3-D Secure challenge", "Alert on lag", "GPU benchmark"]);
    const [a, b, c] = within(next).getAllByRole("article");
    expect(a).toHaveTextContent("Number 1 in the start order");
    expect(a).toHaveTextContent("Priority: Critical");
    expect(a).toHaveTextContent("PAY-3");
    expect(a).toHaveTextContent("All suitable machines are busy");
    expect(a).not.toHaveTextContent("every runner is at its limit"); // the reason already says it
    expect(a).toHaveTextContent("Estimate: starts in about 38 min, done in about 1 hr 16 min");
    expect(b).toHaveTextContent("Starts next");
    expect(b).not.toHaveTextContent("Priority"); // normal has no badge
    expect(b).toHaveTextContent("No estimate");
    expect(c).toHaveTextContent("No machine can do this work");
    expect(c).toHaveTextContent("no runner has: gpu");

    const onHold = await part(/^Waiting/);
    expect(titles(onHold)).toEqual(["Encrypt fingerprints"]);
    expect(onHold).toHaveTextContent("Waits for an approval");
    expect(onHold).not.toHaveTextContent("stimate");
    expect(screen.getByText(/are estimates from earlier runs, not promises/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("groups by runner and keeps work no runner can take in sight", async () => {
    serve();
    const { container } = await renderApp("/queues");
    await userEvent.setup().click(await screen.findByRole("radio", { name: "Machine" }));
    const build = await part(/^build-01/);
    expect(build).toHaveTextContent("Online");
    expect(build).toHaveTextContent("1 of 2 slots busy");
    expect(titles(build)).toEqual(["Add Apple Pay", "3-D Secure challenge", "Alert on lag"]);
    expect(await part(/^gpu-lab/)).toHaveTextContent("1 running, no limit");
    expect(titles(await part(/^No machine yet/))).toEqual(["GPU benchmark"]);
    expect(titles(await part(/^Waiting/))).toEqual(["Encrypt fingerprints"]);
    await expectAccessible(container);
  });

  it("groups by AI CLI, from the URL", async () => {
    serve();
    await renderApp("/queues?view=agents");
    expect(titles(await part(/^Claude Code/))).toEqual(["Add Apple Pay", "3-D Secure challenge", "Alert on lag"]);
    expect(await part(/^Codex/)).toHaveTextContent("Nothing is waiting for it.");
    expect(titles(await part(/^No program yet/))).toEqual(["GPU benchmark"]);
  });

  it("gives a member no host names", async () => {
    serve({ ...queues, runners: queues.runners.map((r) => ({ ...r, name: "" })) }, { ...owner, id: "u2", login: "bob", role: "user" });
    const { container } = await renderApp("/queues?view=runners");
    expect((await screen.findAllByRole("region", { name: /^Machine runner/ })).length).toBe(2);
    expect(container).not.toHaveTextContent("build-01");
  });

  it("says that the agents are free, and that maintenance holds everything", async () => {
    serve({ ...queues, paused: true, runners: [], agents: [], running: [], queue: [] });
    await renderApp("/queues");
    const empty = await screen.findByRole("region", { name: "The agents are free" });
    expect(empty.querySelector("svg.kibi")).not.toBeNull();
    expect(within(empty).getByRole("link", { name: "Open tasks" })).toHaveAttribute("href", "/tasks");
    expect(screen.getByText(/Maintenance mode is on: running work finishes/)).toBeInTheDocument();
  });

  it("shows an error with a retry", async () => {
    serve();
    server.use(http.get("/api/agent-queues", () => apiError(500, "internal")));
    await renderApp("/queues");
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("reads in Russian", async () => {
    serve();
    await renderApp("/queues", "ru");
    const next = await part(/^Следующие/);
    expect(within(next).getAllByRole("article")[0]).toHaveTextContent("Оценка: начало примерно через 38 мин, окончание через 1 ч 16 мин");
    expect(next).toHaveTextContent("Все подходящие машины заняты");
  });
});

describe("the machine page's Work tab", () => {
  it("shows what the machine does and what waits for it", async () => {
    serve();
    server.use(http.get("/api/runners/:id", () =>
      json<Runner>({ id: "runner-one", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64",
        version: "0.1.0", enrolledAt: since, approvedAt: since, disabledAt: null, revokedAt: null, lastSeenAt: since, projects: [],
        availability: "online", lastHeartbeatAt: since, capabilities: null })));
    await renderApp("/machines/runner-one?tab=work");
    const work = await screen.findByRole("region", { name: "Work" });
    expect(await within(work).findByText("1 of 2 slots busy")).toBeInTheDocument();
    expect(titles(work)).toEqual(["Add Apple Pay", "3-D Secure challenge", "Alert on lag"]);
    expect(within(work).getByRole("link", { name: "Open the whole queue" })).toHaveAttribute("href", "/queues?view=runners");
  });

  // KIN-686: a project's name is in every row and its role says which buttons a row has: rows drawn before it grew under the reader.
  it("waits for the projects before it draws the rows", async () => {
    serve();
    let answer = () => {};
    const projectsHeld = new Promise<void>((done) => (answer = done));
    server.use(
      http.get("/api/projects", async () => {
        await projectsHeld;
        return json([alpha]);
      }),
      http.get("/api/runners/:id", () =>
        json<Runner>({ id: "runner-one", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64",
          version: "0.1.0", enrolledAt: since, approvedAt: since, disabledAt: null, revokedAt: null, lastSeenAt: since, projects: [],
          availability: "online", lastHeartbeatAt: since, capabilities: null })),
    );
    const { client } = await renderApp("/machines/runner-one?tab=work");
    await screen.findByRole("tab", { name: "Work", selected: true });
    await waitFor(() => expect(client.isFetching()).toBe(1)); // only the projects are out
    expect(screen.queryByText("Add Apple Pay")).toBeNull();
    answer();
    const work = await screen.findByRole("region", { name: "Work" });
    expect(within(work).getAllByText("Alpha").length).toBeGreaterThan(0);
  });
});

describe("queue polling", () => {
  afterEach(() => {
    focusManager.setFocused(undefined);
    vi.useRealTimers();
  });

  it("asks every 5 s while the page is visible and pauses in a hidden tab", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = serve();
    await renderApp("/queues");
    await part(/^Running now/);
    const seen = asked.n;
    await act(() => vi.advanceTimersByTimeAsync(5_100));
    await waitFor(() => expect(asked.n).toBeGreaterThan(seen));
    act(() => focusManager.setFocused(false));
    const hidden = asked.n;
    await act(() => vi.advanceTimersByTimeAsync(30_000));
    expect(asked.n).toBe(hidden);
  });
});
