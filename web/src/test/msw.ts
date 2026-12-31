import { HttpResponse, RequestHandler, getResponse, http } from "msw";
import { setupServer } from "msw/node";
import type { ApiErrorBody, Health, Me, SetupStatus } from "../api/types";

export const json = <T,>(body: T, status = 200) => HttpResponse.json(body as object, { status });
export const apiError = (status: number, error: string, field?: string) =>
  HttpResponse.json<ApiErrorBody>({ error, message: error, ...(field ? { field } : {}) }, { status });

export const owner: Me = { id: "u1", login: "owner", role: "owner", mustChangePassword: false };

/** Default: installed platform, signed-out visitor. Tests override with server.use(...). */
export const handlers = [
  http.get("/api/health", () => json<Health>({ status: "ok", version: "test" })),
  http.get("/api/setup/status", () => json<SetupStatus>({ setupRequired: false })),
  http.get("/api/auth/me", () => apiError(401, "unauthenticated")),
  // KIN-203: the app probes GET /api/auth/session; tests describe the signed-in user with /api/auth/me, so the default
  // probe answers from whatever /api/auth/me handler the test installed (a 401 there means signed out). A test may
  // also override /api/auth/session itself. The probe resolves /api/auth/me against the handlers in memory, not with a
  // real fetch: a probe still in flight when a test file ends would otherwise reach the network once the server has
  // closed ("fetch failed", ECONNREFUSED; KIN-228).
  http.get("/api/auth/session", async ({ request }) => {
    const live = server.listHandlers().filter((h): h is RequestHandler => h instanceof RequestHandler);
    const me = (await getResponse(live, new Request(new URL("/api/auth/me", request.url), { headers: request.headers })))
      ?? apiError(401, "unauthenticated");
    if (me.status === 401) return json({ authenticated: false });
    if (!me.ok) return me;
    return json({ authenticated: true, user: await me.json() });
  }),
  http.get("/api/auth/methods", () => json({ password: true, telegram: null, passkey: false })),
  http.get("/api/auth/passkeys", () => json({ passkeys: [], max: 10, available: true })),
  http.get("/api/auth/sessions", () => json({ sessions: [] })), // KIN-176
  http.get("/api/projects", () => json([])),
  // KIN-371: the agent has no thoughts to show unless a test says otherwise.
  http.get("/api/tasks/:id/steps/:step/attempts/:fence/thinking", () => json({ state: "waiting", from: 0, next: 0, active: false })),
  // KIN-435: a task nobody has talked about; a message to it is a question unless a test says otherwise.
  http.get("/api/tasks/:id/talk", () => json({ kind: "question", maxMessageChars: 4000, hour: { used: 0, max: 30 } })),
  http.get("/api/tasks/:id/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 })),
  http.get("/api/tasks/:id/notes", () => json({ notes: [], canWrite: false, maxMessageChars: 1000 })),
  http.get("/api/invitations", () => json([])),
  http.get("/api/projects/:id/youtrack", () => json({ connected: false, binding: null, status: "ok", lastPolledAt: null, recent: [] })),
  // KIN-248: a project takes its tasks from YouTrack unless a test says otherwise.
  http.get("/api/projects/:id/tracker", ({ params }) =>
    json({ projectId: params.id, provider: "youtrack", key: "WEB", keyLocked: false, version: 1, stateMap: {}, defaultStateMap: {}, columns: [] })),
  // KIN-252: nothing to import unless a test says otherwise.
  http.get("/api/projects/:id/tracker/import", () => json({ available: false, reason: "not_linked", import: null })),
  http.get("/api/integrations/youtrack/intake", () =>
    json({ pollIntervalSeconds: 60, webhookSecret: { set: false, updatedAt: null }, webhookPath: "/api/webhooks/youtrack",
      webhookHeader: "X-Kindevai-Webhook-Secret", links: [], health: { state: "ok", consecutiveFailures: 0, lastFailureAt: null } }),
  ),
  http.get("/api/runners", () => json([])),
  http.get("/api/runners/enrollment-tokens", () => json([])), // the Runners page lists pending tokens (KIN-228)
  http.get("/api/network/runner-checks", () => json([])), // KIN-289
  http.get("/api/ghrunners", () => json({ runners: [] })), // KIN-219: the Overview tile
  // KIN-160/KIN-162: the project page's header counters and overview read these on every tab; the Overview asks for COMPLETED tasks.
  http.get("/api/tasks", () => json({ tasks: [], total: { ms: 0, status: "none" } })),
  http.get("/api/projects/:id/members", () => json([])),
  // KIN-384: a project whose members may start agents, and no notice about older ones.
  http.get("/api/projects/:id/member-starts", () => json({ enabled: true, decided: true, setBy: "owner", setAt: "2026-12-15T10:00:00Z", canEdit: true })),
  http.get("/api/member-starts/notice", () => json({ projects: [] })),
  http.get("/api/projects/:id/repositories", () => json({ repositories: [{ name: "acme/app", role: "", description: "", main: false }] })), // KIN-325
  http.get("/api/projects/:id/integrations", ({ params }) => json({ projectId: params.id, youtrackProject: "", youtrackLink: "", repositories: [] })),
  http.get("/api/integrations/youtrack/projects", () => apiError(409, "not_configured")), // KIN-322
  http.post("/api/integrations/youtrack/projects/refresh", () => apiError(409, "not_configured")),
  http.get("/api/runners/:id/terminal/sessions", () => json([])),
  http.get("/api/runners/:id/usage", () =>
    json({ generatedAt: "2026-12-07T10:00:00Z", staleAfterSeconds: 1800, highPercent: 90, refreshMinSeconds: 300, snapshots: [] }),
  ),
  http.get("/api/runners/:id/terminal/recordings", () => json({ enabled: false, recordings: [] })),
  http.get("/api/runners/:id/mirrors", () => json({ measuredAt: null, mirrors: [], prune: null })),
  // KIN-146: the setup guide is dismissed unless a test says otherwise, so other Overview tests see no banner.
  http.get("/api/attachments/kept", () => json({ files: 0, bytes: 0, until: null, tasks: [] })), // KIN-297
  http.get("/api/setup/guide", () => json({ dismissed: true, dismissedAt: "2026-12-01T10:00:00Z" })),
  http.get("/api/integrations", () => json({ youtrack: null, github: null })),
  http.get("/api/integrations/github/manifest", () => json({ available: true, webhook: true, flow: null })), // KIN-280
  http.get("/api/github/repositories", () => json({ repositories: [] })),
  http.get("/api/telegram/settings", () => json({ configured: false, botUsername: "", appShortName: "", tokenSet: false, updatedAt: null })),
  http.get("/api/telegram/link", () => json({ configured: false, identity: null, request: null })),
  http.get("/api/telegram/connection", () => json({ updateMode: "on_demand", proxyUrl: "", proxyCredentialsSet: false, updatedAt: null })),
  http.get("/api/telegram/connection-check", () => json({ check: null })),
  http.get("/api/alerts", () => json([])),
  // KIN-157: the sidebar counts approvals waiting for a decision.
  http.get("/api/approvals", () => json([])),
  // KIN-247: nothing is blocked and the agents are free unless a test says otherwise.
  http.get("/api/blockers", () =>
    json({ generatedAt: "2026-12-12T09:00:00Z", blockers: [], summary: { total: 0, mine: 0, byKind: {}, byWho: {} }, truncated: false }),
  ),
  http.get("/api/agent-queues", () =>
    json({ generatedAt: "2026-12-12T09:00:00Z", paused: false, runners: [], agents: [], running: [], queue: [], truncated: false }),
  ),
  // KIN-291: no project lets its agents work alone and nothing ran without asking unless a test says otherwise.
  http.get("/api/projects/:id/autonomy", () =>
    json({ project: { start: false, merge: false, requireCi: false, releasePr: false, preset: "ask", level: "review", setBy: "", setAt: null }, repositories: [],
      pause: null, exposures: [], canEdit: true }),
  ),
  // KIN-329: agents read no other repositories unless a test says otherwise.
  http.get("/api/projects/:id/read-access", () => json({ enabled: false, setBy: "", setAt: null, repositories: 0, public: [], runners: [] })),
  http.get("/api/tasks/:id/autonomy", () =>
    json({ inForce: { start: false, merge: false, requireCi: false, releasePr: false, preset: "ask", level: "review", setBy: "", setAt: null }, askMe: null,
      pause: null, actions: [], canEdit: true }),
  ),
  http.get("/api/maintenance", () => json({ enabled: false, reason: "", since: null, by: "", activeAttempts: 0 })),
  http.get("/api/notifications/preferences", () =>
    json({ language: "en", disabled: [], types: ["approval_requested", "alert_raised", "task_finished"], telegramLinked: false }),
  ),
  // KIN-44: the plan discussion panel on task and approval pages; read-only and empty unless a test says otherwise.
  http.get("/api/tasks/:id/discussion", () =>
    json({ messages: [], limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 },
      canWrite: false, inFlight: false, used: 0, hasSession: false }),
  ),
  // KIN-481: the agent asked nothing unless a test says otherwise.
  http.get("/api/tasks/:id/decisions", () => json({ decisions: [], canAnswer: false })),
  // KIN-135: the artifacts panel on the task page; no files unless a test says otherwise.
  http.get("/api/tasks/:id/artifacts", () => json({ groups: [], canDelete: false })),
  // KIN-133: external share links are off unless a test says otherwise.
  http.get("/api/tasks/:id/artifacts/:art/shares", () => json({ shares: [], canShare: false, unavailable: "shares_disabled" })),
  // KIN-368: what a new task or card may carry.
  http.get("/api/attachments/limits", () =>
    HttpResponse.json({ files: true, maxFileBytes: 20 << 20, maxTotalBytes: 50 << 20, maxFiles: 10, maxDescription: 12 << 10, finishedGraceSec: 3600, failedGraceSec: 604_800, maxAgeDays: 30 })),
  http.get("/api/plan-discussion/limits", () =>
    json({ maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 }),
  ),
  http.get("/api/overview", () =>
    json({ period: "7d", from: "2026-12-01T00:00:00Z", to: "2026-12-07T12:00:00Z", projects: 0,
      tasksCompleted: { current: 0, previous: 0 }, prsMerged: { current: 0, previous: 0 }, agentSeconds: { current: 0, previous: 0 },
      leadTimeSeconds: { current: null, previous: null }, approvalsWaiting: 0, openAlerts: 0, runners: null, tasksByState: [],
      agentSecondsByDay: [], activity: [] }),
  ),
  // KIN-584: nothing ended since the last visit unless a test says otherwise.
  http.get("/api/overview/news", () =>
    json({ now: "2026-12-07T12:00:00Z", since: null, clamped: false, finished: { tasks: [], more: false }, failed: { tasks: [], more: false } }),
  ),
  http.get("/api/storage/overview", () =>
    json({ generatedAt: "2026-11-24T12:00:00Z", machines: [],
      thresholds: { warningPercent: 75, highPercent: 85, criticalPercent: 95, minHeadroomBytes: 2147483648 } }),
  ),
];

export const server = setupServer(...handlers);

/** An answer the test holds back: the handler awaits `opened()`, the test sees it was asked for and lets it go. */
export function heldAnswer() {
  let open = () => {};
  let asked = false;
  const opening = new Promise<void>((resolve) => { open = resolve; });
  return {
    open: () => open(),
    asked: () => asked,
    opened: () => {
      asked = true;
      return opening;
    },
  };
}
