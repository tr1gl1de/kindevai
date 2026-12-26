import { focusManager } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { AgentQueues, Me, Project, QueueItem, Runner } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";
import { rowActions } from "./rowActions";

// KIN-544: the queue page's controls: raise, pin, pause, resume, interrupt, and a runner's slots.

const since = new Date(Date.now() - 20 * 60_000).toISOString();
const project = (over: Partial<Project> = {}): Project => ({ id: "p1", slug: "alpha", name: "Alpha", createdAt: since, myRole: "owner", ...over });
const item = (q: Partial<QueueItem> & Pick<QueueItem, "id" | "taskTitle">): QueueItem => ({
  kind: "step", canStop: true, canWork: true, taskId: q.id, projectId: "p1", status: "waiting", position: 0, eligibleRunners: [], since, elapsedMs: 0, eta: null, ...q,
});
const running = item({ id: "t1", taskTitle: "Add Apple Pay", status: "running", runnerId: "r1", startedAt: since, elapsedMs: 60_000, phase: "implement" });
const side = item({ id: "t2", taskTitle: "Retry captures", status: "running", runnerId: "r1", startedAt: since, elapsedMs: 60_000, phase: "review" });
const first = item({ id: "t3", taskTitle: "First in line", position: 1, status: "next", runnerId: "r1" });
const second = item({ id: "t4", taskTitle: "Second in line", position: 2, waitReason: "runners_busy" });

function queues(over: Partial<AgentQueues> = {}, items: { run?: QueueItem[]; wait?: QueueItem[] } = {}): AgentQueues {
  const run = items.run ?? [running, side];
  const wait = items.wait ?? [first, second];
  return {
    generatedAt: since, paused: false, truncated: false,
    runners: [{ id: "r1", name: "build-01", availability: "online", maxParallel: 3, busy: run.length, running: run, queued: wait }],
    agents: [], running: run, queue: wait, ...over,
  };
}

const runner: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64", version: "0.1.0",
  enrolledAt: since, approvedAt: since, disabledAt: null, revokedAt: null, lastSeenAt: since, projects: [], availability: "online",
  lastHeartbeatAt: since, capabilities: null, maxParallelSteps: 3, effectiveMaxParallelSteps: 3, parallelStepsCeiling: 6,
};

function serve(q: () => AgentQueues, p: Project = project(), me: Me = owner) {
  const posts: { path: string; body: unknown }[] = [];
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([p])),
    http.get("/api/agent-queues", () => json(q())),
    http.get("/api/runners", () => json([runner])),
    http.get("/api/tasks/:id/notes", () => json({ notes: [], canWrite: true, maxMessageChars: 1000 })),
    http.post("/api/tasks/:id/:action", async ({ params, request }) => {
      posts.push({ path: `${params.id}/${params.action}`, body: await request.json().catch(() => null) });
      return json({ task: { id: params.id } }, 200);
    }),
    http.put("/api/runners/r1/max-parallel-steps", async ({ request }) => {
      const body = (await request.json()) as { maxParallelSteps: number };
      posts.push({ path: "r1/slots", body });
      return json({ ...runner, maxParallelSteps: body.maxParallelSteps });
    }),
  );
  return posts;
}

const row = async (title: string) => screen.findByRole("article", { name: title });
const bar = async (title: string) => within(await row(title)).findByRole("group", { name: `Actions for ${title}` });
/** KIN-680: one button is in sight on a row; the others are items of its "…" menu. */
async function choose(user: ReturnType<typeof userEvent.setup>, title: string, action: string) {
  const group = within(await bar(title));
  const shown = group.queryByRole("button", { name: action });
  if (shown) return user.click(shown);
  await user.click(group.getByRole("button", { name: `More actions for ${title}` }));
  await user.click(await screen.findByRole("menuitem", { name: action }));
}
/** What a row's "…" menu offers, closed again. */
async function offered(user: ReturnType<typeof userEvent.setup>, title: string) {
  await user.click(within(await bar(title)).getByRole("button", { name: `More actions for ${title}` }));
  const names = (await screen.findAllByRole("menuitem")).map((i) => i.textContent);
  await user.keyboard("{Escape}");
  return names;
}

describe("which actions a row offers", () => {
  it("follows the project role and the place of the task in the queue", () => {
    const owned = { myRole: "owner" } as const;
    expect(rowActions(first, owned)).toEqual({ raise: false, pin: true, unpin: false, pause: true, resume: false, interrupt: false });
    expect(rowActions(second, owned)).toMatchObject({ raise: true, pin: true });
    expect(rowActions({ ...second, pinned: true }, owned)).toMatchObject({ raise: false, pin: false, unpin: true });
    expect(rowActions({ ...second, paused: true }, owned)).toMatchObject({ pause: false, resume: true, raise: false });
    expect(rowActions(running, owned)).toEqual({ raise: false, pin: false, unpin: false, pause: true, resume: false, interrupt: true });
    expect(rowActions(item({ id: "h", taskTitle: "h", kind: "held" }), owned)).toEqual({ raise: false, pin: false, unpin: false, pause: false, resume: false, interrupt: false });
    // A member's pause and interrupt follow the row's flags, not the role; raise and pin stay with the managers.
    const mine = { canStop: true, canWork: false };
    expect(rowActions({ ...second, ...mine }, { myRole: "member" })).toEqual({ raise: false, pin: false, unpin: false, pause: true, resume: false, interrupt: false });
    expect(rowActions({ ...running, canStop: false }, { myRole: "member" })).toMatchObject({ pause: false, interrupt: true });
    expect(rowActions({ ...second, canStop: false, canWork: false }, { myRole: "member" })).toEqual({ raise: false, pin: false, unpin: false, pause: false, resume: false, interrupt: false });
  });
});

describe("queue controls", () => {
  it("raises a task and reads the queue again", async () => {
    let q = queues();
    const posts = serve(() => q);
    await renderApp("/queues");
    await row("Second in line");
    q = queues({}, { wait: [second, first] });
    const user = userEvent.setup();
    await choose(user, "Second in line", "Move up");
    await expectStatus("Second in line moves ahead of its priority class.");
    expect(posts).toEqual([{ path: "t4/raise", body: {} }]);
    await waitFor(() => expect(within(screen.getByRole("region", { name: /^Up next/ })).getAllByRole("article")[0]).toHaveAccessibleName("Second in line"));
    expect(await offered(user, "First in line")).not.toContain("Move up"); // the head has nowhere to go
  });

  it.each([
    ["Pause", "Resume", { paused: true }],
    ["Pin to the top", "More actions for Second in line", { pinned: true }],
  ])("KIN-635: after %s the focus is on the button that took its place", async (press, next, change) => {
    let q = queues();
    serve(() => q);
    await renderApp("/queues");
    await row("Second in line");
    q = queues({}, { wait: [first, { ...second, ...change }] });
    await choose(userEvent.setup(), "Second in line", press);
    const after = await within(await bar("Second in line")).findByRole("button", { name: next });
    await waitFor(() => expect(after).toHaveFocus());
  });

  it("pins and unpins; a pinned task says so", async () => {
    let q = queues();
    const posts = serve(() => q);
    await renderApp("/queues");
    const user = userEvent.setup();
    await row("Second in line");
    q = queues({}, { wait: [{ ...second, pinned: true, position: 1 }, { ...first, position: 2 }] });
    await choose(user, "Second in line", "Pin to the top");
    await expectStatus("Second in line is pinned to the top of the queue.");
    const pinned = await row("Second in line");
    await waitFor(() => expect(pinned).toHaveTextContent("Pinned"));
    q = queues();
    await choose(user, "Second in line", "Unpin");
    await expectStatus("Second in line is unpinned.");
    expect(posts.map((p) => p.path)).toEqual(["t4/pin", "t4/unpin"]);
  });

  it("pauses a task and offers Resume for a paused one", async () => {
    let q = queues();
    const posts = serve(() => q);
    await renderApp("/queues");
    const user = userEvent.setup();
    await row("Second in line");
    q = queues({}, { wait: [first, { ...second, paused: true }] });
    await user.click(within(await bar("Second in line")).getByRole("button", { name: "Pause" }));
    await expectStatus("Second in line is paused.");
    const paused = await row("Second in line");
    await waitFor(() => expect(paused).toHaveTextContent("Paused"));
    expect(paused).not.toHaveTextContent("stimate"); // a paused task has no start time to give
    q = queues();
    await user.click(within(await bar("Second in line")).getByRole("button", { name: "Resume" }));
    await expectStatus("Second in line is resumed.");
    expect(posts.map((p) => p.path)).toEqual(["t4/pause", "t4/resume"]);
  });

  it("interrupts a running task only after the message is confirmed", async () => {
    const posts = serve(() => queues());
    server.use(http.post("/api/tasks/t1/interrupt", async ({ request }) => {
      posts.push({ path: "t1/interrupt", body: await request.json() });
      return json({ note: { id: "n1" }, status: "stopping", steps: ["s1"] }, 202);
    }));
    await renderApp("/queues");
    const user = userEvent.setup();
    await choose(user, "Add Apple Pay", "Interrupt");
    const dialog = await screen.findByRole("alertdialog", { name: "Interrupt the agent" });
    expect(posts).toEqual([]); // the confirmation comes first
    await user.click(within(dialog).getByRole("button", { name: "Do not interrupt" }));
    expect(posts).toEqual([]);
    await choose(user, "Add Apple Pay", "Interrupt");
    const again = await screen.findByRole("alertdialog", { name: "Interrupt the agent" });
    await user.type(within(again).getByLabelText("Your message to the agent"), "Use OAuth");
    await user.click(within(again).getByRole("button", { name: "Send and interrupt" }));
    await expectStatus("Stopping the agent at a safe point; it will read your message.");
    expect(posts).toEqual([{ path: "t1/interrupt", body: { message: "Use OAuth" } }]);
  });

  it("sends one change once, and keeps the interrupt dialog when a poll removes the row's actions", async () => {
    // A task nobody here may stop: moving it up is the button in sight.
    const still = { ...second, canStop: false };
    let q = queues({}, { wait: [first, still] });
    const posts = serve(() => q);
    await renderApp("/queues");
    await row("Second in line");
    const user = userEvent.setup();
    await user.dblClick(within(await bar("Second in line")).getByRole("button", { name: "Move up" }));
    await waitFor(() => expect(posts.length).toBeGreaterThan(0));
    expect(posts).toEqual([{ path: "t4/raise", body: {} }]);
    await choose(user, "Add Apple Pay", "Interrupt");
    const dialog = await screen.findByRole("alertdialog", { name: "Interrupt the agent" });
    q = queues({}, { run: [{ ...running, canStop: false, canWork: false }] }); // the next poll: no action is left on the row
    act(() => { focusManager.setFocused(false); focusManager.setFocused(true); }); // the poll
    await waitFor(() => expect(screen.getByRole("alertdialog", { hidden: true })).toBeInTheDocument());
    await waitFor(() => expect(screen.getByRole("region", { hidden: true, name: /^Running now/ })).not.toHaveTextContent("Interrupt"));
    expect(dialog).toBeInTheDocument();
    expect(dialog.isConnected).toBe(true);
  });

  it("shows the server's refusal under the row", async () => {
    serve(() => queues());
    server.use(http.post("/api/tasks/t4/pin", () => apiError(403, "forbidden")));
    await renderApp("/queues");
    await choose(userEvent.setup(), "Second in line", "Pin to the top");
    expect(await within(await row("Second in line")).findByRole("alert")).toBeInTheDocument();
  });

  it("gives a member only what the server says: the creator may pause, a worker may interrupt, nobody else anything", async () => {
    const member: Me = { ...owner, id: "u2", login: "bob", role: "user" };
    const q = queues({}, {
      run: [{ ...running, canStop: false, canWork: true }],
      wait: [{ ...first, canStop: true, canWork: false }, { ...second, canStop: false, canWork: false }],
    });
    serve(() => q, project({ myRole: "member" }), member);
    await renderApp("/queues");
    const buttons = async (title: string) => (await within(await row(title)).findAllByRole("button")).map((b) => b.textContent);
    expect(await buttons("Add Apple Pay")).toEqual(["Interrupt"]);
    expect(await buttons("First in line")).toEqual(["Pause"]); // a member never raises or pins
    expect(within(await row("Second in line")).queryByRole("group")).toBeNull();
  });

  it("puts work that runs together side by side, and reads in Russian", async () => {
    serve(() => queues());
    const { container } = await renderApp("/queues", "ru");
    const now = await screen.findByRole("region", { name: /^Сейчас в работе/ });
    expect(now.querySelector("ul.queue-side")).not.toBeNull();
    expect(within(now).getAllByRole("article")).toHaveLength(2);
    // KIN-680: each row has one button in sight and its "…" menu.
    expect(within(await within(await row("Second in line")).findByRole("group")).getByRole("button", { name: "Пауза" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says a wait reason it has no words for as waiting, with the scheduler's detail", async () => {
    serve(() => queues({}, { wait: [{ ...second, waitReason: "future_reason" as never, waitDetail: "waits for KIN-12" }] }));
    await renderApp("/queues");
    const r = await row("Second in line");
    expect(r).toHaveTextContent("Waiting");
    expect(r).toHaveTextContent("waits for KIN-12");
    expect(r).not.toHaveTextContent("queues.wait_");
  });
});

describe("wait reasons of the parallel scheduler", () => {
  it("shows the overlap, the migration lane and the slot waits in words, with who blocks", async () => {
    serve(() => queues({}, { wait: [
      { ...first, status: "waiting", waitReason: "task_overlap", waitDetail: "waits for KIN-12" },
      { ...second, waitReason: "migration_lane", waitDetail: "KIN-9 holds the migration lane" },
      { ...item({ id: "t5", taskTitle: "Third in line", position: 3 }), waitReason: "task_slots" },
    ] }));
    await renderApp("/queues");
    expect(await row("First in line")).toHaveTextContent("Waits for another task that changes the same code");
    expect(await row("First in line")).toHaveTextContent("waits for KIN-12");
    expect(await row("Second in line")).toHaveTextContent("Waits for another task with database migrations");
    expect(await row("Third in line")).toHaveTextContent("Waits for a free machine slot");
  });
});

describe("a runner's slots", () => {
  it("shows the slots as pips and lets the Owner change them within the ceiling", async () => {
    const posts = serve(() => queues());
    const { container } = await renderApp("/queues?view=runners");
    const card = await screen.findByRole("region", { name: /^build-01/ });
    expect(card.querySelectorAll(".slot-pip")).toHaveLength(3);
    expect(card.querySelectorAll(".slot-pip-busy")).toHaveLength(2);
    expect(card).toHaveTextContent("2 of 3 slots busy");
    const user = userEvent.setup();
    const stepper = await within(card).findByRole("group", { name: "Parallel slots of build-01" });
    await user.click(within(stepper).getByRole("button", { name: "One slot more" }));
    await expectStatus("build-01 now runs 4 steps at a time.");
    expect(posts).toEqual([{ path: "r1/slots", body: { maxParallelSteps: 4 } }]);
    await user.click(within(stepper).getByRole("button", { name: "One slot fewer" }));
    expect(posts.at(-1)).toEqual({ path: "r1/slots", body: { maxParallelSteps: 2 } });
    await expectAccessible(container);
  });

  it("steps from the Owner's stored limit, not from what applies, and says when the machine caps lower", async () => {
    const posts = serve(() => queues());
    server.use(http.get("/api/runners", () => json([{ ...runner, maxParallelSteps: 5, effectiveMaxParallelSteps: 2, capabilities: { maxParallelSteps: 2 } }])));
    await renderApp("/queues?view=runners");
    const stepper = await screen.findByRole("group", { name: "Parallel slots of build-01" });
    await waitFor(() => expect(within(stepper).getByRole("status", { name: "5 slots" })).toHaveTextContent("5"));
    expect(stepper).toHaveTextContent("The machine itself allows only 2 steps at a time.");
    await userEvent.setup().click(within(stepper).getByRole("button", { name: "One slot fewer" }));
    expect(posts).toEqual([{ path: "r1/slots", body: { maxParallelSteps: 4 } }]); // 5 - 1, not 2 - 1
  });

  it("stops at the platform ceiling, and gives a member no stepper", async () => {
    const q = queues();
    q.runners[0] = { ...q.runners[0]!, maxParallel: 6 };
    serve(() => q);
    server.use(http.get("/api/runners", () => json([{ ...runner, maxParallelSteps: 6, effectiveMaxParallelSteps: 6 }])));
    await renderApp("/queues?view=runners");
    const stepper = await screen.findByRole("group", { name: "Parallel slots of build-01" });
    expect(within(stepper).getByRole("button", { name: "One slot more" })).toBeDisabled();
  });

  it("gives a member no stepper", async () => {
    const member: Me = { ...owner, id: "u2", login: "bob", role: "user" };
    const q = queues();
    q.runners[0] = { ...q.runners[0]!, name: "" };
    serve(() => q, project({ myRole: "member" }), member);
    await renderApp("/queues?view=runners");
    expect((await screen.findAllByRole("region", { name: /^Machine runner|^Machine r1/ })).length).toBeGreaterThan(0);
    expect(screen.queryByRole("group", { name: /^Parallel slots/ })).toBeNull();
  });
});
