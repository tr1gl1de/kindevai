import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
  AgentQueues, Alert, Approval, Blocker, BlockerList, CLIUsageSnapshot, GHRunner, Me, Overview, QueueItem, Runner, RunnerOutputStorage, StorageForecast,
  StorageOverview, StorageVolume,
} from "../../api/types";
import * as catalogue from "../../i18n";
import { stubMotion } from "../../test/motion";
import { apiError, json, owner, server } from "../../test/msw";
import { openOverviewBlocks } from "../../test/overviewBlocks";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

// KIN-273: the three blocks on top of the Overview: what waits for me, what runs now, and on what.

const trend = { current: 1, previous: 1 };
const overview: Overview = {
  period: "7d", from: "2026-12-01T00:00:00Z", to: "2026-12-07T15:00:00Z", projects: 1, tasksCompleted: trend, prsMerged: trend, agentSeconds: trend,
  leadTimeSeconds: { current: null, previous: null }, approvalsWaiting: 0, openAlerts: 0, runners: null, tasksByState: [],
  agentSecondsByDay: [{ day: "2026-12-07", seconds: 0 }], activity: [],
};
const signedIn = (me: Me = owner) => server.use(http.get("/api/auth/me", () => json(me)), http.get("/api/overview", () => json(overview)));
const member: Me = { ...owner, role: "user" };
beforeEach(() => {
  signedIn();
  openOverviewBlocks(owner.id); // KIN-643: the capacity and the rest, as a person who opened them sees them
});
const region = (name: string | RegExp) => screen.findByRole("region", { name });

const approval = (a: Partial<Approval> = {}): Approval => ({
  id: "a1", projectId: "p1", projectName: "Web", taskId: "t1", taskTitle: "Add login", planRevision: 1, planHash: "h", scope: "execute",
  reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: "2026-12-07T10:00:00Z", decidedAt: null, ...a,
});
const blocker = (b: Partial<Blocker> = {}): Blocker => ({
  id: "b1", kind: "failed", projectId: "p1", projectName: "Web", title: "Fix VAT export", taskId: "t2", since: "2026-12-06T10:00:00Z",
  who: { kind: "role", id: "project_admin" }, action: "retry_task", where: { href: "/tasks/t2" }, impact: 1, actionable: true, mine: true, ...b,
});
const alert = (a: Partial<Alert> = {}): Alert => ({
  id: "l1", kind: "runner_unreachable", severity: "warning", subject: "r1", names: { r1: "build-01" }, details: {}, state: "OPEN", occurrences: 1,
  firstSeenAt: "2026-12-07T09:00:00Z", lastSeenAt: "2026-12-07T09:30:00Z", ackedAt: null, closedAt: null, canManage: true, ...a,
});
const blockers = (list: Blocker[], total = list.length): BlockerList =>
  ({ generatedAt: "2026-12-07T15:00:00Z", blockers: list, summary: { total, mine: list.length, byKind: {}, byWho: {} }, truncated: false });

describe("waiting for you", () => {
  const serve = () =>
    server.use(
      http.get("/api/approvals", () => json([approval(), approval({ id: "a2", scope: "integrate_dev" })])),
      http.get("/api/blockers", () => json(blockers([blocker()], 4))),
      http.get("/api/alerts", () => json([alert()])),
    );

  it("lists approvals, blocked tasks and alerts, each with the same quiet button", async () => {
    serve();
    const { container } = await renderApp("/");
    const card = await region("Waiting for you · 3");
    await waitFor(() => expect(card).toBeVisible());
    const rows = within(card).getAllByRole("listitem");
    expect(rows).toHaveLength(3);
    expect(rows[0]).toHaveTextContent(/^Add loginWeb · risk L2 · /);
    const first = within(rows[0]!).getByRole("link", { name: "Review plan: Add login" });
    expect(first).toHaveAttribute("href", "/approvals/a1");
    expect(rows[1]).toHaveTextContent(/^Fix VAT exportThe agent's work failed · Web · /);
    expect(within(rows[1]!).getByRole("link", { name: "Open: Fix VAT export" })).toHaveAttribute("href", "/tasks/t2");
    expect(rows[2]).toHaveTextContent("Machine build-01 is unreachable (no heartbeats)");
    // KIN-567: the order says what comes first, not a louder button.
    expect(document.querySelectorAll("main .button.primary")).toHaveLength(0);
    expect(within(card).getAllByRole("link").filter((a) => a.classList.contains("button")).map((a) => a.className)).toEqual(Array(3).fill(first.className));
    // The lists behind it, with what waits in each (one task with two requests is one decision).
    expect(within(card).getByRole("link", { name: "Decisions: 1" })).toHaveAttribute("href", "/approvals");
    expect(within(card).getByRole("link", { name: "Blockers: 4, waiting for you: 1" })).toHaveAttribute("href", "/blockers?mine=1");
    expect(within(card).getByRole("link", { name: "Alerts: 1" })).toHaveAttribute("href", "/alerts");
    await expectAccessible(container);
  });

  it("is in Russian too", async () => {
    serve();
    await renderApp("/", "ru");
    const card = await region("Ждут вас · 3");
    expect(within(card).getByRole("link", { name: "Проверить план: Add login" })).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Задержки: 4, из них ждут вас: 1" })).toBeInTheDocument();
    await waitFor(() => expect(card).toHaveTextContent(/Машина build-01 недоступна/));
  });

  it.each([[1440, 5], [390, 3]])("shows at %i px at most %i and counts all", async (width, shown) => {
    const restore = stubViewport(width);
    try {
      server.use(http.get("/api/blockers", () => json(blockers(Array.from({ length: 8 }, (_, i) => blocker({ id: `b${i}`, taskId: `x${i}` }))))));
      await renderApp("/");
      const card = await region("Waiting for you · 8");
      expect(within(card).getAllByRole("listitem")).toHaveLength(shown);
      expect(within(card).getByRole("link", { name: "Show all 8" })).toHaveAttribute("href", "/inbox");
      expect(within(card).getByRole("link", { name: "Show all 8" })).toHaveClass("touch-link"); // KIN-558: 44 px on a phone
    } finally {
      restore();
    }
  });

  it("says when nothing waits, and still links to what waits for others", async () => {
    server.use(http.get("/api/blockers", () => json(blockers([], 2))));
    await renderApp("/");
    const card = await region("Waiting for you");
    expect(await within(card).findByText("Nothing is waiting for you.")).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Blockers: 2, waiting for you: 0" })).toHaveAttribute("href", "/blockers");
  });

  it("never says that nothing waits when a list did not load, and shows the others", async () => {
    server.use(http.get("/api/approvals", () => apiError(500, "internal")));
    await renderApp("/");
    const card = await region("Waiting for you");
    expect(await within(card).findByRole("alert")).toHaveTextContent(/Some of it could not be loaded/);
    expect(within(card).queryByText("Nothing is waiting for you.")).not.toBeInTheDocument();
    serve();
    await userEvent.setup().click(within(card).getByRole("button", { name: "Try again" }));
    expect(await within(card).findByText("Add login")).toBeInTheDocument();
    expect(within(card).queryByRole("alert")).not.toBeInTheDocument();
  });

  it("does not claim that nothing waits while the Owner's integrations are unknown", async () => {
    server.use(http.get("/api/integrations", () => apiError(500, "internal")));
    await renderApp("/");
    const card = await region("Waiting for you");
    expect(await within(card).findByRole("alert")).toHaveTextContent(/Some of it could not be loaded/);
    expect(within(card).queryByText("Nothing is waiting for you.")).not.toBeInTheDocument();
  });

  const secret = { set: true, updatedAt: "2026-12-07T10:00:00Z" };
  const failed = {
    baseUrl: "https://acme.youtrack.cloud", appId: 1, token: secret, privateKey: secret, webhookSecret: secret, updatedAt: "2026-12-07T10:00:00Z",
    lastDeliveryAt: null, check: { status: "failed", detail: "", requestedAt: null, checkedAt: "2026-12-07T14:00:00Z" },
  };
  const broken = (both: boolean) =>
    http.get("/api/integrations", () => json({ youtrack: failed, github: both ? failed : null }));

  it("counter includes a failed integration row", async () => {
    serve();
    server.use(broken(false));
    await renderApp("/");
    const card = await region("Waiting for you · 4");
    expect(within(card).getAllByRole("listitem")).toHaveLength(4);
  });

  it("counter equals row count with inbox entries plus broken connections", async () => {
    serve();
    server.use(broken(true));
    await renderApp("/");
    const card = await region("Waiting for you · 5");
    expect(within(card).getAllByRole("listitem")).toHaveLength(5);
  });

  it("the sidebar badge and the status bar show the same number as the card for an owner with a broken connection", async () => {
    serve();
    server.use(broken(true));
    await renderApp("/");
    await region("Waiting for you · 5");
    expect(await screen.findByText("5 items")).toBeInTheDocument();
  });

  it("the status bar of the new view counts the broken connection too", async () => {
    serve();
    server.use(broken(true));
    await renderApp("/?shell=ide");
    expect(await screen.findByRole("link", { name: /\b5\b/, description: undefined }, { timeout: 4000 })).toBeInTheDocument();
  });

  it("counter excludes integration rows while the integrations did not load, and says so", async () => {
    serve();
    server.use(http.get("/api/integrations", () => apiError(500, "internal")));
    await renderApp("/");
    const card = await region("Waiting for you · 3");
    expect(await within(card).findByRole("alert")).toHaveTextContent(/Some of it could not be loaded/);
    expect(within(card).getAllByRole("listitem")).toHaveLength(3);
  });

  it("member without owner role: counter ignores integrations", async () => {
    signedIn(member);
    server.use(broken(true));
    await renderApp("/");
    const card = await region("Waiting for you");
    expect(await within(card).findByText("Nothing is waiting for you.")).toBeInTheDocument();
    expect(within(card).queryAllByRole("listitem")).toHaveLength(0);
    expect(card).toHaveAccessibleName("Waiting for you");
  });

  it("names what an alert is about when its words do not arrive", async () => {
    serve();
    const load = vi.spyOn(catalogue, "loadFullCatalogue").mockRejectedValue(new Error("offline"));
    await renderApp("/");
    expect(await within(await region("Waiting for you · 3")).findByText(/^Alert:/)).toHaveTextContent("Alert: build-01");
    load.mockRestore();
  });
});

const item = (q: Partial<QueueItem> = {}): QueueItem => ({
  id: "q1", canStop: false, canWork: false, kind: "step", taskId: "t1", taskTitle: "Add login", projectId: "p1", phase: "implement", agent: "claude", status: "running", position: 0,
  runnerId: "r1", eligibleRunners: [], since: "2026-12-07T14:00:00Z", startedAt: "2026-12-07T14:27:00Z", elapsedMs: 0, eta: null, ...q,
});
const queues = (q: Partial<AgentQueues>, name = "build-01"): AgentQueues => ({
  generatedAt: "2026-12-07T15:00:00Z", paused: false, agents: [], running: [], queue: [], truncated: false,
  runners: [{ id: "r1", name, availability: "online", maxParallel: 2, busy: 1, running: [], queued: [] }], ...q,
});
const work = (q: Partial<AgentQueues>, name?: string) => server.use(http.get("/api/agent-queues", () => json(queues(q, name))));

describe("working now", () => {
  it("says who works on what, where and for how long, and how much waits behind it", async () => {
    work({ running: [item()], queue: [item({ id: "q2", status: "next", position: 1 }), item({ id: "q3", status: "waiting", position: 0 })] });
    await renderApp("/");
    const card = await region("Working now · 1");
    expect(within(card).getByRole("listitem")).toHaveTextContent("Add loginClaude Code · build-01 · 33 minCoding");
    expect(within(card).getByRole("link", { name: "Add login" })).toHaveAttribute("href", "/tasks/t1");
    expect(within(card).getByText(/Up next: 1/)).toHaveTextContent("Up next: 1");
    expect(card).toHaveTextContent("Up next: 1 · Waiting: 1");
    expect(within(card).getByRole("link", { name: "Agent queue" })).toHaveAttribute("href", "/queues");
  });

  // KIN-341: what comes while the page is open is told apart from what was there; the first answer is no news.
  it("marks a task that an agent has just started, and moves its number", async () => {
    const motion = stubMotion();
    try {
      work({});
      const { client } = await renderApp("/");
      await screen.findByText("No agent is working right now.");
      work({ running: [item()] });
      await act(() => client.invalidateQueries());
      expect(within(await region("Working now · 1")).getByRole("listitem")).toHaveAttribute("data-fresh", "true");
      work({ running: [item({ id: "q2", taskTitle: "Fix VAT" }), item()] });
      await act(() => client.invalidateQueries());
      const rows = within(await region("Working now · 2")).getAllByRole("listitem");
      expect(rows[0]).toHaveTextContent("Fix VAT");
      expect(rows[0]).toHaveAttribute("data-fresh", "true");
      expect(motion.played.filter((p) => p.el.className === "figure").map((p) => p.from)).toEqual([{ opacity: 0, transform: "translateY(50%)" }]);
    } finally {
      motion.restore();
    }
  });

  it("does not mark what the first answer brings", async () => {
    work({ running: [item()] });
    await renderApp("/");
    expect(within(await region("Working now · 1")).getByRole("listitem")).not.toHaveAttribute("data-fresh");
  });

  it("does not tell a member the machine", async () => {
    signedIn(member);
    work({ running: [item()] }, "");
    await renderApp("/");
    expect(within(await region("Working now · 1")).getByRole("listitem")).toHaveTextContent("Add loginClaude Code · 33 minCoding");
  });

  it("says when nothing runs, and why nothing new starts", async () => {
    work({ paused: true });
    await renderApp("/", "ru");
    const card = await region("Сейчас работают");
    expect(await within(card).findByText("Сейчас ни один агент не работает.")).toBeInTheDocument();
    expect(within(card).getByText(/Включён режим обслуживания/)).toBeInTheDocument();
  });

  it("shows an error with retry", async () => {
    server.use(http.get("/api/agent-queues", () => apiError(500, "internal")));
    await renderApp("/");
    const card = await region("Working now");
    expect(await within(card).findByRole("alert")).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});

const snapshot = (cli: string, used: number | null, extra: Partial<CLIUsageSnapshot> = {}): CLIUsageSnapshot => ({
  cli, account: "", status: "allowed", source: "probe", observedAt: "2026-12-07T14:00:00Z", receivedAt: "2026-12-07T14:00:00Z",
  ageSeconds: 60, stale: false, nearLimit: false, heldUntil: null,
  windows: [{ kind: "five_hour", usedPercent: used, resetsAt: "2026-12-07T18:00:00Z", windowMinutes: 300, state: "ok" }],
  ...extra,
});
const runner = (id: string, r: Partial<Runner> = {}): Runner => ({
  id, status: "approved", availability: "online", fingerprint: "SHA256:x", publicKey: "k", hostname: id, os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: "2026-11-24T10:00:00Z", approvedAt: null, disabledAt: null, revokedAt: null, lastSeenAt: null,
  projects: [], lastHeartbeatAt: null, capabilities: null, ...r,
});
const none: StorageForecast = { state: "insufficient_data", windowDays: 7, growthBytesPerDay: 0, daysTo85: null, daysTo90: null };
const vol = (v: Partial<StorageVolume> = {}): StorageVolume => ({
  role: "workspaces", mountOrVolumeId: "/", path: "/var/lib", totalBytes: 1e11, availableBytes: 5e10, freeBytes: 5e10, usedPercent: 50, level: "ok",
  diskHeavyAllowed: true, stale: false, lastReportedAt: "2026-11-24T12:00:00Z", forecast7d: none, forecast30d: none, ...v,
});
const storage = (s: Partial<StorageOverview> = {}): StorageOverview => ({
  generatedAt: "2026-11-24T12:00:00Z", thresholds: { warningPercent: 75, highPercent: 85, criticalPercent: 95, minHeadroomBytes: 1 },
  machines: [{ id: "cp", kind: "control_plane", name: "", availability: "online", lastHeartbeatAt: null, diskHeavyAllowed: true, volumes: [vol({ role: "data" })] }],
  ...s,
});
const machine = (id: string, volumes: StorageVolume[], diskHeavyAllowed = true): StorageOverview["machines"][number] =>
  ({ id, kind: "runner", name: id, status: "approved", availability: "online", lastHeartbeatAt: null, diskHeavyAllowed, volumes });
const infrastructure = (rs: Runner[], s: StorageOverview = storage(), gh: Partial<GHRunner>[] = []) =>
  server.use(
    http.get("/api/runners", () => json(rs)),
    http.get("/api/storage/overview", () => json(s)),
    http.get("/api/ghrunners", () => json({ runners: gh.map((g, i) => ({ id: `g${i}`, resources: { cpuMillis: 1000, memoryBytes: 1e9 }, ...g })) })),
  );
const line = (card: HTMLElement, name: string) =>
  within(within(card).getByRole("list", { name: /Needs attention|Требуют внимания/ })).getByRole("link", { name }).closest("li")!;

describe("capacity", () => {
  // Nothing that raised the alarm on the old cards (runners, CLI limits, storage, GitHub runners) may be lost.
  it("names every machine that is away, short of disk, paused or silent", async () => {
    infrastructure(
      [runner("wsl-box"), runner("mac-mini", { availability: "unreachable" }), runner("new-box", { availability: "never_connected" }), runner("quiet"),
        runner("fine"), runner("gone", { status: "revoked", availability: "unreachable" })],
      storage({ machines: [
        ...storage().machines,
        machine("wsl-box", [vol({ usedPercent: 96, level: "critical" }), vol({ role: "windows_host", usedPercent: 80, level: "warning" })], false),
        machine("quiet", [vol({ stale: true, usedPercent: 97 })]),
        machine("fine", [vol()]),
      ] }),
    );
    const { container } = await renderApp("/");
    const card = await region("Capacity");
    expect(await within(card).findByRole("link", { name: "Machines online: 3 of 5" })).toHaveAttribute("href", "/machines");
    expect(within(card).getByRole("link", { name: "Disks" })).toHaveAttribute("href", "/infrastructure/storage");
    await waitFor(() => expect(line(card, "wsl-box")).toHaveTextContent("CriticalWorkspaces: 96% usedDisk-heavy steps are paused on this machine"));
    expect(line(card, "wsl-box").querySelector("a")).toHaveAttribute("href", "/machines/wsl-box");
    expect(line(card, "mac-mini")).toHaveTextContent("Unreachable");
    expect(line(card, "new-box")).toHaveTextContent(/never/i);
    expect(line(card, "quiet")).toHaveTextContent(/Stale: last report/);
    expect(within(card).queryByText("fine")).not.toBeInTheDocument();
    expect(within(card).queryByText("gone")).not.toBeInTheDocument();
    // The fullest disk with a current report: an old figure is never shown as today's.
    const disk = within(card).getByRole("progressbar", { name: "Disk" });
    expect(disk).toHaveAttribute("value", "96");
    expect(disk.closest(".meter")).toHaveClass("meter-danger");
    await expectAccessible(container);
  });

  it("warns about the panel's own disk and the runner output it drops", async () => {
    const output: RunnerOutputStorage = {
      usedBytes: 2 ** 30, limitBytes: 2 ** 30, usedPercent: 100, state: "full", outputRetentionDays: 14, eventRetentionDays: 30, dropsWindowHours: 24,
      droppedEvents: 3, lastDroppedAt: "2026-11-24T11:59:00Z", drops: [],
    };
    const cp = { ...storage().machines[0]!, volumes: [vol({ role: "data", usedPercent: 90, level: "high" })] };
    infrastructure([], storage({ machines: [cp], runnerOutput: output }));
    const first = await renderApp("/");
    let card = await region("Capacity");
    await waitFor(() => expect(line(card, "Kindevai server")).toHaveTextContent("Data directory: 90% used"));
    expect(line(card, "Output of agents and checks")).toHaveTextContent(/^Output of agents and checksFull1\.1 GB of 1\.1 GB used \(100%\).*Output storage is full/);
    first.unmount();
    infrastructure([], storage({ runnerOutput: { ...output, state: "ok" } }));
    await renderApp("/");
    card = await region("Capacity");
    await waitFor(() => expect(line(card, "Output of agents and checks")).toHaveTextContent(/3 output events were dropped in the last 24 h/));
  });

  it("shows each CLI's fullest current limit and where it is near its end (KIN-172)", async () => {
    const high = { windows: [{ kind: "weekly", usedPercent: 96, resetsAt: "2026-12-09T00:00:00Z", windowMinutes: 10080, state: "high" as const }] };
    infrastructure([
      runner("build-01", { usage: [snapshot("claude", 42), snapshot("codex", 10)] }),
      runner("mac-mini", { usage: [snapshot("claude", 96, high)] }),
      runner("old-box", { usage: [snapshot("codex", 99, { stale: true })] }), // stale: never shown as current
      runner("gone", { status: "revoked", usage: [snapshot("gemini", 100)] }),
    ]);
    await renderApp("/");
    const card = await region("Capacity");
    expect(await within(card).findByRole("progressbar", { name: "Claude Code" })).toHaveAttribute("value", "96");
    expect(within(card).getByRole("progressbar", { name: "Codex" })).toHaveAttribute("value", "10");
    expect(line(card, "Claude Code")).toHaveTextContent(/Near the limitmac-mini · resets Dec/);
    expect(within(card).queryByText(/gemini|^claude$|^codex$/)).not.toBeInTheDocument(); // KIN-202
  });

  it("puts a held limit before a fuller one, in Russian too", async () => {
    const windows = [
      { kind: "five_hour", usedPercent: 60, resetsAt: "2026-12-07T18:00:00Z", windowMinutes: 300, state: "full" as const },
      { kind: "weekly", usedPercent: 70, resetsAt: "2026-12-09T00:00:00Z", windowMinutes: 10080, state: "ok" as const },
    ];
    infrastructure([runner("build-01", { usage: [snapshot("claude", 60, { windows })] })]);
    await renderApp("/", "ru");
    const card = await region("Мощности");
    expect(await within(card).findByRole("progressbar", { name: "Claude Code" })).toHaveAttribute("value", "60");
    expect(line(card, "Claude Code")).toHaveTextContent(/Лимит исчерпан/);
  });

  it("says when the CLI usage is out of date", async () => {
    infrastructure([runner("build-01", { usage: [snapshot("claude", 99, { stale: true })] })]);
    await renderApp("/");
    const card = await region("Capacity");
    expect(await within(card).findByText(/No fresh usage data/)).toBeInTheDocument();
    expect(within(card).queryByRole("progressbar", { name: "Claude Code" })).not.toBeInTheDocument();
  });

  it("counts GitHub runners and says why some take no jobs (KIN-219)", async () => {
    infrastructure([runner("build-01")], storage(), [
      { actual: "idle" }, { actual: "busy" }, { actual: "suspended", reason: "memory_pressure" }, { actual: "offline", reason: "connectivity" }, { actual: "failed" },
    ]);
    await renderApp("/");
    const card = await region("Capacity");
    expect((await within(card).findByRole("link", { name: "GitHub runners" })).closest("p")).toHaveTextContent("GitHub runners: 2 of 5 online, 1 busy");
    const why = within(card).getByRole("list", { name: /Unavailable because of/ });
    expect(within(why).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "Low memory (1)1 runner", "Machine not connected (1)1 runner", "Failed (1)1 runner",
    ]);
  });

  it("offers to add a machine when there is none", async () => {
    infrastructure([]);
    await renderApp("/");
    const card = await region("Capacity");
    expect(await within(card).findByText(/No machine is connected yet/)).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Add a machine" })).toHaveAttribute("href", "/machines");
  });

  it("shows what loaded and says that a part did not", async () => {
    infrastructure([runner("mac-mini", { availability: "unreachable" })]);
    server.use(http.get("/api/storage/overview", () => apiError(500, "internal")));
    await renderApp("/");
    const card = await region("Capacity");
    expect(await within(card).findByRole("alert")).toHaveTextContent(/Some of it could not be loaded/);
    expect(line(card, "mac-mini")).toHaveTextContent("Unreachable");
    expect(within(card).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});

describe("an installation without projects", () => {
  const empty = () => server.use(http.get("/api/overview", () => json({ ...overview, projects: 0 })));

  it("shows the setup checklist with the page's primary button instead of a grid of zeros", async () => {
    empty();
    server.use(http.get("/api/setup/guide", () => json({ dismissed: false, dismissedAt: null, hasRepository: false, usesYouTrack: false, publicUrl: "" })));
    const { container } = await renderApp("/");
    const setup = await region("Finish setup 1/6");
    await waitFor(() => expect(setup).toBeVisible());
    expect([...document.querySelectorAll("main .button.primary")].map((b) => b.textContent)).toEqual(["Continue setup"]);
    for (const name of ["No projects yet", "Key metrics", "Working now", "Capacity", "Tasks by state"]) {
      expect(screen.queryByRole("region", { name })).not.toBeInTheDocument();
    }
    await expectAccessible(container);
  });

  it("still shows a machine that is away and what waits", async () => {
    empty();
    infrastructure([runner("mac-mini", { availability: "unreachable" })]);
    server.use(http.get("/api/alerts", () => json([alert()])));
    await renderApp("/");
    expect(line(await region("Capacity"), "mac-mini")).toHaveTextContent("Unreachable");
    expect(await region("Waiting for you · 1")).toBeVisible();
  });
});

// KIN-486: on a phone the problems are named outside the fold, the most urgent first; the fold keeps the details.
describe("capacity on a phone", () => {
  const restoring = async (run: () => Promise<void>) => {
    const restore = stubViewport(390);
    try {
      await run();
    } finally {
      restore();
    }
  };
  const short = async () => {
    const card = await region("Capacity");
    const list = await within(card).findByRole("list", { name: "Needs attention" });
    expect(list.closest("details")).toBeNull();
    return { card, texts: () => within(list).getAllByRole("listitem").map((li) => li.textContent) };
  };

  it("names all GitHub runners being down when the machines are healthy", () =>
    restoring(async () => {
      signedIn();
      infrastructure([runner("build-01")], storage(), [{ actual: "offline", reason: "connectivity" }, { actual: "failed" }]);
      await renderApp("/");
      const { card, texts } = await short();
      expect(texts()).toEqual(["GitHub runners: all unavailable"]);
      const summary = within(card).getByText("Details");
      expect(summary.closest("details")).not.toHaveAttribute("open");
    }));

  it("puts the most urgent first, caps the list and says how many more", () =>
    restoring(async () => {
      signedIn();
      const high = { windows: [{ kind: "weekly", usedPercent: 96, resetsAt: null, windowMinutes: 10080, state: "high" as const }] };
      infrastructure(
        [runner("mac-mini", { availability: "unreachable" }), runner("build-01", { usage: [snapshot("claude", 96, high)] }), runner("quiet"), runner("wsl-box")],
        storage({ machines: [...storage().machines, machine("wsl-box", [vol({ usedPercent: 96, level: "critical" })]), machine("quiet", [vol({ stale: true })])] }),
        [{ actual: "idle" }, { actual: "failed" }],
      );
      await renderApp("/");
      const { texts } = await short();
      expect(texts()).toEqual(["wsl-box: disk 96% full", "mac-mini: unreachable", "Claude Code: near the limit", "and 2 more"]);
    }));
});
