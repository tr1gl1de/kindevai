// KIN-600: the lists and cards keep what was read when a background read fails, and drop it, dialogs included, when refused.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ArtifactsPanel } from "../features/artifacts/ArtifactsPanel";
import { ghRunner } from "../features/ghRunners/fixtures";
import { AttemptWorkspace } from "../features/tasks/AttemptWorkspace";
import { createI18n, loadFullCatalogue } from "../i18n";
import { apiError, json, owner, server } from "../test/msw";
import { renderApp } from "../test/render";
import { NoticeRegion, NotifyProvider } from "../ui/notify";
import { StaleNotices } from "./StaleNotice";
import { createQueryClient } from "./queryClient";

vi.mock("../features/demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const at = "2026-12-22T10:00:00Z";
const QUERIES = { staleTime: 30_000, retry: false };

/** Every path of `bodies` answers, until `fail(path, status)`; with `when`, only a request whose query holds it. */
function serve(bodies: Record<string, unknown>) {
  const failing = new Map<string, { status: number; when?: string }>();
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/auth/session", () => json({ authenticated: true, user: owner })),
    ...Object.entries(bodies).map(([path, body]) =>
      http.get(path, ({ request }) => {
        const f = failing.get(path);
        if (!f || (f.when !== undefined && !new URL(request.url).search.includes(f.when))) return json(body as object);
        return apiError(f.status, { 403: "forbidden", 404: "not_found" }[f.status] ?? "internal");
      }),
    ),
  );
  return {
    fail: (path: string, status = 500, when?: string) => failing.set(path, { status, when }),
    heal: () => failing.clear(),
  };
}

const project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: at };
const machine = {
  id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64",
  version: "v0.9.0", enrolledAt: at, approvedAt: at, disabledAt: null, revokedAt: null, lastSeenAt: at, projects: [],
  availability: "online", lastHeartbeatAt: at, capabilities: null,
};
const metrics = {
  sampledAt: at, receivedAt: at, stale: false, history: [],
  metrics: { intervalSec: 10, ageSeconds: 10, cpu: { usagePercent: 37, cores: 16 }, filesystems: [], network: [] },
  hardware: { cpuModel: "EPYC 7543P", cores: 8, threads: 16, memoryBytes: 2 ** 36, kernel: "6.8.0", cgroupV2: true },
};
const nodePaths = {
  "/api/runners": [machine],
  "/api/runners/r1": machine,
  "/api/runners/r1/schedule": { schedule: null, onBoot: "respect_policy" },
  "/api/runners/r1/resource-policy": { default: true, budget: { cpuMillis: 0, memoryBytes: 0 }, updatedAt: null, policy: {
    enabled: true, checkIntervalSec: 15, autoSuspend: true, autoResume: true, cooldownSec: 300,
    suspend: { cpuAbovePercent: 90, memoryAvailableBelowPercent: 15, minAvailableMemoryBytes: 0, psiMemorySomeAvg60: 0, psiIoFullAvg60: 0, sustainedSec: 60 },
    critical: { memoryAvailableBelowPercent: 5, minAvailableMemoryBytes: 0, forceStop: false },
    recovery: { cpuBelowPercent: 60, memoryAvailableAbovePercent: 30, sustainedSec: 120, startupIntervalSec: 60 },
    disk: { minFreeBytes: 0 },
  } },
  "/api/provisioning/jobs": { jobs: [] },
  "/api/runners/r1/metrics": metrics,
  "/api/storage/machines/r1": {
    id: "r1", kind: "runner", name: "build-01", status: "approved", availability: "online", lastHeartbeatAt: at, diskHeavyAllowed: true, days: 7, history: {}, consumers: null,
    volumes: [{ role: "workspaces", mountOrVolumeId: "/", path: "/var/lib/kept-volume", totalBytes: 100, availableBytes: 50, freeBytes: 50, usedPercent: 50, level: "ok",
      diskHeavyAllowed: true, stale: false, lastReportedAt: at,
      forecast7d: { state: "not_needed", windowDays: 7, growthBytesPerDay: 0, daysTo85: null, daysTo90: null },
      forecast30d: { state: "not_needed", windowDays: 30, growthBytesPerDay: 0, daysTo85: null, daysTo90: null } }],
  },
  "/api/runners/r1/budget": { source: "budget", capacity: { cpuMillis: 8000, memoryBytes: 2 ** 35 }, allocated: { cpuMillis: 4000, memoryBytes: 2 ** 34 }, available: { cpuMillis: 4000, memoryBytes: 2 ** 34 }, runners: 2 },
  "/api/runners/r1/governor-decisions": { decisions: [{ id: "d1", at, action: "suspend", reason: "memory_pressure", detail: "swap storm", receivedAt: at }] },
  "/api/runners/r1/mirrors": { measuredAt: at, mirrors: [{ repository: "acme/mirrored", bytes: 1000, partial: false }], prune: null },
  "/api/runners/r1/terminal/sessions": [{ id: "s1", userId: "u1", login: "terminal-user", ip: "10.0.0.1", openedAt: at, lastInputAt: at, bytesIn: 1, bytesOut: 1 }],
  "/api/runners/r1/usage": { generatedAt: at, staleAfterSeconds: 1800, highPercent: 90, refreshMinSeconds: 300, snapshots: [
    { cli: "claude", account: "cli-account", status: "allowed", source: "probe", observedAt: at, receivedAt: at, ageSeconds: 5, stale: false, nearLimit: false, heldUntil: null, windows: [] },
  ] },
};
const volume = {
  role: "data", mountOrVolumeId: "/", path: "/data", totalBytes: 100, availableBytes: 50, freeBytes: 50, usedPercent: 50, level: "ok",
  diskHeavyAllowed: true, stale: false, lastReportedAt: at,
  forecast7d: { state: "not_needed", windowDays: 7, growthBytesPerDay: 0, daysTo85: null, daysTo90: null },
  forecast30d: { state: "not_needed", windowDays: 30, growthBytesPerDay: 0, daysTo85: null, daysTo90: null },
};
const storageMachine = { id: "r1", kind: "runner", name: "storage-box", status: "approved", availability: "online", lastHeartbeatAt: at, diskHeavyAllowed: true, volumes: [volume] };
const invitation = { id: "i1", projectId: "p1", projectName: "Invited project", role: "member", state: "pending", createdAt: at, expiresAt: at };
const profile = {
  id: "p-office", name: "office-proxy", proxy: null, passwordSet: false, enforcement: "best_effort", dns: "system", failClosed: false,
  expectedIpv4: "", expectedIpv6: "", allow: [], diagnosticUrl: "", assigned: [], createdAt: at, updatedAt: at,
};
const planTask = {
  task: { id: "t1", projectId: "p1", title: "Add login", state: "READY", planRevision: 2, createdAt: at, updatedAt: at },
  revision: null, planning: null, execution: null, canManage: false,
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
};
const revisionDiff = {
  task: { id: "t1", title: "Add login", state: "READY", planRevision: 2 },
  revision: { number: 2, hash: "2".repeat(64), risk: "L1", createdBy: "chat", createdAt: at,
    plan: { summary: "Kept revision summary", risk: "L1", maxParallel: 1, steps: [], tests: [], contracts: [], migrations: [], docs: [] } },
  previous: null, changes: [],
};
const account = { id: "u2", login: "carol", role: "user", disabled: false, mustChangePassword: false, createdAt: at };
const reviewItem = { type: "runner", id: "x1", label: "reviewed-box", createdAt: at, creator: { kind: "user", id: "u1", login: "owner" }, state: "active" };

interface Case {
  name: string;
  route: string;
  paths: Record<string, unknown>;
  /** The read that fails. */
  failing: string;
  /** Read from it: stays on a failure, goes on a refusal. */
  shown: string;
  /** Opens a dialog over what is shown. */
  open?: () => Promise<unknown>;
  /** The actions still offered after a refusal that should not be: none. */
  gone?: () => unknown[];
}

const press = (name: string | RegExp) => async () => userEvent.click((await screen.findAllByRole("button", { name }))[0]!);
const node = (name: string, tab: string, failing: string, shown: string, open?: Case["open"]): Case => ({
  name, route: `/machines/r1${tab}`, paths: nodePaths, failing: `/api/runners/r1${failing}`, shown, open,
});

const cases: Case[] = [
  {
    name: "RiskPolicyPanel", route: "/projects/p1/risk-policy", failing: "/api/projects/p1/risk-policy", shown: "Before a merge into dev",
    paths: { "/api/projects": [project], "/api/projects/p1": project, "/api/projects/p1/risk-policy": { custom: false, rules: [], defaults: [], version: "v1", maxPatterns: 20, defaultsVersion: "d1" } },
    open: press("Change the rules"),
  },
  {
    name: "ApprovalsPage: history", route: "/approvals?state=decided", failing: "/api/approvals", shown: "Decided task",
    paths: { "/api/approvals": [{ id: "a1", taskId: "t1", taskTitle: "Decided task", projectId: "p1", projectName: "Web", scope: "execute", state: "approved", risk: "L1", planRevision: 1, requestedAt: at, findings: [] }] },
  },
  {
    name: "AlertsPage", route: "/alerts", failing: "/api/alerts", shown: "Web project",
    paths: { "/api/alerts": [{ id: "A1", projectId: "p1", projectName: "Web project", kind: "runner_offline", severity: "warning", subject: "r1", details: {}, state: "OPEN", occurrences: 1, firstSeenAt: at, lastSeenAt: at, ackedAt: null, closedAt: null, canManage: true }] },
  },
  node("nodeCards: metrics", "?tab=access", "/metrics", "EPYC 7543P"),
  node("nodeCards: allocation", "?tab=github", "/budget", "CPU allocated"),
  node("nodeCards: decisions", "?tab=limits", "/governor-decisions", "swap storm"),
  {
    ...node("MirrorsSection", "?tab=storage", "/mirrors", "acme/mirrored", press("Prune unused mirrors")),
    gone: () => screen.queryAllByRole("button", { name: "Prune unused mirrors" }).filter((b) => !(b as HTMLButtonElement).disabled),
  },
  node("TerminalSessionsSection", "?tab=access", "/terminal/sessions", "terminal-user", press("End session")),
  node("CliUsageSection", "?tab=limits", "/usage", "cli-account"),
  {
    name: "GHRunnerPage: events", route: "/github-runners/g1", failing: "/api/runners/n1/governor-decisions", shown: "queue drained",
    paths: {
      "/api/ghrunners/g1": ghRunner(), "/api/ghrunners/g1/logs": { pending: false, data: "", truncated: false, at: null },
      "/api/runners/n1/governor-decisions": { decisions: [{ id: "d1", at, action: "drain", reason: "manual", detail: "queue drained", receivedAt: at }] },
    },
  },
  {
    name: "GHRunnerPage: logs", route: "/github-runners/g1", failing: "/api/ghrunners/g1/logs", shown: "runner log line",
    paths: { "/api/ghrunners/g1": ghRunner(), "/api/ghrunners/g1/logs": { pending: false, data: "runner log line", truncated: false, at } },
  },
  {
    name: "GHRunnersPage", route: "/github-runners", failing: "/api/ghrunners", shown: "kdv-build01-g1",
    paths: { "/api/ghrunners": { runners: [ghRunner()] } },
    open: async () => {
      await userEvent.click(await screen.findByRole("checkbox", { name: "Select kdv-build01-g1" }));
      await userEvent.click(await screen.findByRole("button", { name: "Stop selected" }));
    },
  },
  {
    name: "StoragePage", route: "/infrastructure/storage", failing: "/api/storage/overview", shown: "storage-box",
    paths: { "/api/storage/overview": { generatedAt: at, thresholds: { warningPercent: 75, highPercent: 85, criticalPercent: 95, minHeadroomBytes: 1 }, machines: [storageMachine] } },
  },
  {
    name: "PasskeysSection", route: "/account/security", failing: "/api/auth/passkeys", shown: "my-passkey",
    paths: { "/api/auth/passkeys": { max: 10, available: true, passkeys: [{ id: "k1", name: "my-passkey", transports: [], backedUp: true, createdAt: at, lastUsedAt: null, suspectedClone: false }] } },
    open: press(/Remove/),
  },
  {
    name: "SessionsSection", route: "/account/security", failing: "/api/auth/sessions", shown: "Firefox on Linux",
    paths: { "/api/auth/sessions": { sessions: [{ id: "s2", via: "password", browser: "Firefox", os: "Linux", network: "", createdAt: at, lastSeenAt: at, current: false }] } },
    open: press("Sign out session Firefox on Linux"),
  },
  {
    name: "TelegramLinkSection", route: "/account/security", failing: "/api/telegram/link", shown: "Unlink Telegram",
    paths: { "/api/telegram/link": { configured: true, identity: { username: "tg", telegramId: "1", linkedAt: at }, request: null } },
    open: press("Unlink Telegram"),
  },
  {
    name: "UsersPage", route: "/users", failing: "/api/users", shown: "carol",
    gone: () => ["New account", "Invite a person"].flatMap((name) => screen.queryAllByRole("button", { name })),
    paths: { "/api/users": [account, { ...account, id: "u3", login: "dave" }], "/api/invitations": [] },
    open: async () => {
      await userEvent.click(await screen.findByRole("button", { name: /Actions for carol/ }));
      await userEvent.click(await screen.findByRole("menuitem", { name: "Disable" }));
    },
  },
  {
    name: "InvitationsSection", route: "/users", failing: "/api/invitations", shown: "Invited project",
    paths: { "/api/users": [account], "/api/invitations": [invitation] },
    open: press(/Revoke the invitation|Revoke/),
  },
  {
    name: "NetworkTests", route: "/network", failing: "/api/network/tests", shown: "203.0.113.7",
    paths: {
      "/api/network/profiles": [], "/api/network/assignments": [], "/api/runners": [machine],
      "/api/network/tests": [{ id: "n1", runnerId: "r1", profileId: "", status: "ok", code: "", detail: "", expectedIpv4: "", expectedIpv6: "", observedIpv4: "203.0.113.7", observedIpv6: "", checks: [], durationMs: 1, requestedAt: at, completedAt: at }],
    },
  },
  node("PolicyCard", "?tab=limits", "/resource-policy", "Keeps free on disk"),
  { name: "MachineVolumes", route: "/machines/r1?tab=storage", paths: nodePaths, failing: "/api/storage/machines/r1", shown: "/var/lib/kept-volume" },
  {
    name: "WorkloadsCard", route: "/machines/r1?tab=github", failing: "/api/ghrunners", shown: "acme/payments",
    paths: { ...nodePaths, "/api/ghrunners": { runners: [ghRunner({ nodeId: "r1", name: "kdv-workload" })] } },
  },
  {
    name: "Rules", route: "/network", failing: "/api/network/assignments", shown: "gone-box",
    paths: { "/api/network/profiles": [profile], "/api/network/assignments": [{ level: "runner", target: "gone-box", profileId: "p-office" }], "/api/network/tests": [], "/api/runners": [machine] },
    open: press(/^Edit the profile: /),
  },
  {
    name: "NetworkPage: profiles", route: "/network", failing: "/api/network/profiles", shown: "office-proxy",
    paths: { "/api/network/profiles": [profile], "/api/network/assignments": [], "/api/network/tests": [], "/api/runners": [machine] },
    open: press("Edit profile office-proxy"),
  },
  {
    name: "RevisionPage", route: "/tasks/t1/plan/revisions/2", failing: "/api/tasks/t1/revisions/2", shown: "Kept revision summary",
    paths: { "/api/tasks/t1": planTask, "/api/tasks/t1/revisions/2": revisionDiff },
  },
  {
    name: "ReviewPage", route: "/audit/review", failing: "/api/audit/review", shown: "reviewed-box",
    paths: { "/api/audit/review": { since: at, items: [reviewItem], changes: [], truncated: false } },
    open: press(/^Revoke/),
  },
  {
    name: "PendingTokens", route: "/machines", failing: "/api/runners/enrollment-tokens", shown: "Expires",
    paths: { "/api/runners": [machine], "/api/runners/r1/metrics": metrics, "/api/provisioning/jobs": { jobs: [] }, "/api/runners/enrollment-tokens": [{ id: "tk1", state: "pending", createdAt: at, expiresAt: at }] },
    open: press("Revoke"),
  },
];

const notice = () => screen.queryByText("This may be out of date");
const dialog = () => screen.queryByRole("dialog") ?? screen.queryByRole("alertdialog");
const seen = (text: string) => screen.queryAllByText(text, { exact: false }).length > 0;

afterEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});

async function settled(client: ReturnType<typeof createQueryClient>) {
  await vi.dynamicImportSettled();
  await waitFor(() => expect(client.isFetching()).toBe(0));
  await vi.dynamicImportSettled();
}

async function lifecycle(c: Pick<Case, "failing" | "shown" | "open" | "gone">, api: ReturnType<typeof serve>, client: ReturnType<typeof createQueryClient>) {
  const refetch = async () => {
    await act(() => client.invalidateQueries());
    await settled(client);
  };
  await waitFor(() => expect(seen(c.shown)).toBe(true), { timeout: 15_000 });
  await settled(client);
  await c.open?.();
  await waitFor(() => expect(!!dialog()).toBe(!!c.open));

  api.fail(c.failing);
  await refetch();
  await waitFor(() => expect(notice()).toBeInTheDocument());
  expect(seen(c.shown)).toBe(true);
  expect(!!dialog()).toBe(!!c.open);

  api.fail(c.failing, 403);
  await refetch();
  await waitFor(() => expect(seen(c.shown)).toBe(false));
  expect(dialog()).not.toBeInTheDocument();
  expect(notice()).not.toBeInTheDocument();

  // A refusal holds until a success: a server that then does not answer brings nothing back.
  api.fail(c.failing, 500);
  await refetch();
  expect(seen(c.shown)).toBe(false);
  expect(dialog()).not.toBeInTheDocument();
  expect(c.gone?.() ?? []).toEqual([]);

  // The right given back does not bring the dialog back by itself.
  api.heal();
  await refetch();
  await waitFor(() => expect(seen(c.shown)).toBe(true));
  expect(dialog()).not.toBeInTheDocument();
}

describe("a failed background read of a list or a card (KIN-600)", () => {
  it.each(cases)("$name: stays through a failure, goes with a refusal", async (c) => {
    const api = serve(c.paths);
    const { client } = await renderApp(c.route, "en", null, QUERIES);
    await lifecycle(c, api, client);
    expect(dialog()).not.toBeInTheDocument();
  });

  it.each(cases)("$name: with nothing read yet shows the error with Try again", async (c) => {
    const api = serve(c.paths);
    api.fail(c.failing);
    await renderApp(c.route, "en", null, QUERIES);
    expect((await screen.findAllByRole("button", { name: "Try again" }, { timeout: 15_000 })).length).toBeGreaterThan(0);
    expect(notice()).not.toBeInTheDocument();
  });

  const panels = [
    {
      name: "ArtifactsPanel", ui: <ArtifactsPanel taskId="t1" />, failing: "/api/tasks/t1/artifacts", shown: "report.md",
      body: { canDelete: false, groups: [{ stepId: "s1", fence: 1, artifacts: [{ id: "f1", name: "report.md", size: 1, kind: "other", contentType: "application/octet-stream", sha256: "b".repeat(64), stepId: "s1", fence: 1, inline: false, createdAt: at }] }] },
    },
    {
      name: "AttemptWorkspace", ui: <AttemptWorkspace taskId="t1" stepId="s1" fence={1} number={1} live={false} />,
      failing: "/api/tasks/t1/steps/s1/attempts/1/workspace", shown: "feature/kept-branch",
      body: { prepared: null, changes: { branch: "feature/kept-branch", baseSha: "a".repeat(40), headSha: "", files: [], filesTotal: 0, instructionsChanged: [] } },
    },
  ];

  it.each(panels)("$name: stays through a failure, goes with a refusal", async (p) => {
    const api = serve({ [p.failing]: p.body });
    const client = createQueryClient({ defaultOptions: { queries: QUERIES } });
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    render(
      <QueryClientProvider client={client}>
        <I18nextProvider i18n={i18n}>
          <MemoryRouter>
            <NotifyProvider>
              <StaleNotices>
                {p.ui}
                <NoticeRegion page />
              </StaleNotices>
            </NotifyProvider>
          </MemoryRouter>
        </I18nextProvider>
      </QueryClientProvider>,
    );
    // The stale notice is for somebody signed in.
    client.setQueryData(["me"], owner);
    await lifecycle(p, api, client);
    expect(dialog()).not.toBeInTheDocument();
  });
});

describe("a new filter or search that fails (KIN-600)", () => {
  const filters = [
    {
      name: "ApprovalsPage", route: "/approvals?state=decided", failing: "/api/approvals", when: "state=all", shown: "Decided task",
      paths: cases[1]!.paths, change: async () => userEvent.click(await screen.findByRole("radio", { name: "All" })),
    },
    {
      name: "AlertsPage", route: "/alerts", failing: "/api/alerts", when: "state=all", shown: "Web project",
      paths: cases[2]!.paths, change: async () => userEvent.click(await screen.findByRole("radio", { name: "All" })),
    },
    {
      name: "MachineVolumes: the window", route: "/machines/r1?tab=storage", failing: "/api/storage/machines/r1", when: "days=30", shown: "/data",
      paths: { ...nodePaths, "/api/storage/machines/r1": { ...storageMachine, days: 7, history: {}, consumers: null } },
      change: async () => userEvent.click(await screen.findByRole("radio", { name: "30 days" })),
    },
    {
      name: "ReviewPage: the window", route: "/audit/review", failing: "/api/audit/review", when: "since=", shown: "reviewed-box",
      paths: { "/api/audit/review": { since: at, items: [reviewItem], changes: [], truncated: false } },
      change: async () => userEvent.click(await screen.findByRole("button", { name: "Show changes" })),
    },
  ];

  it.each(filters)("$name: keeps the old list and says the filter is not applied", async (f) => {
    const api = serve(f.paths);
    const { client } = await renderApp(f.route, "en", null, QUERIES);
    await waitFor(() => expect(seen(f.shown)).toBe(true), { timeout: 15_000 });
    await settled(client);
    api.fail(f.failing, 500, f.when);
    await f.change();
    expect(await screen.findByText(/could not be applied/)).toBeInTheDocument();
    expect(seen(f.shown)).toBe(true);
    await settled(client);
    expect(notice()).not.toBeInTheDocument(); // announced once, by the sign
    api.heal();
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByText(/could not be applied/)).not.toBeInTheDocument());
  });

  const empties = [
    { name: "ApprovalsPage", route: "/approvals?state=decided", path: "/api/approvals", body: [], empty: "No approvals yet.",
      change: async () => userEvent.click(await screen.findByRole("radio", { name: "All" })) },
    { name: "AlertsPage", route: "/alerts", path: "/api/alerts", body: [], empty: "No active alerts.",
      change: async () => userEvent.click(await screen.findByRole("radio", { name: "All" })) },
    { name: "ReviewPage", route: "/audit/review", path: "/api/audit/review", body: { since: at, items: [], changes: [], truncated: false }, empty: "Nothing was created",
      change: async () => userEvent.click(await screen.findByRole("button", { name: "Show changes" })) },
  ];

  it.each(empties)("$name: an empty old result says nothing about the new filter", async (e) => {
    const api = serve({ [e.path]: e.body });
    const { client } = await renderApp(e.route, "en", null, QUERIES);
    await screen.findByText(e.empty, {}, { timeout: 15_000 });
    await settled(client);
    api.fail(e.path);
    await e.change();
    await screen.findByText(/could not be applied/);
    expect(screen.queryByText(e.empty)).not.toBeInTheDocument();
  });

  const actions = [
    { name: "AlertsPage", route: "/alerts", path: "/api/alerts", paths: cases[2]!.paths, button: /^Acknowledge/,
      change: async () => userEvent.click(await screen.findByRole("radio", { name: "All" })) },
    { name: "ReviewPage", route: "/audit/review", path: "/api/audit/review", paths: { "/api/audit/review": { since: at, items: [reviewItem], changes: [], truncated: false } }, button: /^Revoke/,
      change: async () => userEvent.click(await screen.findByRole("button", { name: "Show changes" })) },
  ];

  it.each(actions)("$name: no row is acted on while the filter is not applied, and the sign says why", async (a) => {
    const api = serve(a.paths);
    const { client } = await renderApp(a.route, "en", null, QUERIES);
    const button = await screen.findByRole("button", { name: a.button }, { timeout: 15_000 });
    expect(button).toBeEnabled();
    await settled(client);
    api.fail(a.path);
    await a.change();
    await screen.findByText(/could not be applied/);
    expect(screen.getByRole("button", { name: a.button })).toBeDisabled();
    expect(screen.getByRole("button", { name: a.button })).toHaveAccessibleDescription(/could not be applied/);
  });
});
