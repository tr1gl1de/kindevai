import { DEMO_NOW } from "./demo";
import { beyondThePlan, secondRevision } from "./approvals";
import type { Page, Route } from "@playwright/test";
import type { Ids } from "./demo";

// KIN-155: the key screens. Add a screen here and run `make test-visual-update` (see .claude/rules/testing.md).
/** KIN-657: below 1024 px "/" opens with the chat; these screens are about the Overview beside it. */
const overview = "/?view=overview";

function mainChatAnswers(empty = false): Record<string, unknown> {
  const at = "2026-12-01T08:00:00Z";
  const projects = ["Online shop", "Payments platform for the marketplace team"].map((name, i) => (
    { id: `mc${i}`, name, slug: `mc${i}`, myRole: "owner", createdAt: at }));
  const action = (id: string, over: object) => ({ id, cursor: Number(id.slice(1)), type: "start_task", status: "pending_confirmation", payloadHash: id, payload: '{"choice":true}', messageId: "m2", createdAt: at, projectId: "mc0", tasks: [], ...over });
  // KIN-658: what runs and what waits, for the line over the chat.
  const running = (empty ? [] : [0, 1]).map((i) => ({ id: `q${i}`, kind: "step", taskId: `run${i}`, projectId: `mc${i}`, status: "running", position: 0, phase: "implement",
    taskTitle: "Retry_the_webhook_delivery_with_a_very_long_unbroken_title_without_any_space", stepTitle: "Retry with a growing pause between the attempts", agent: "claude",
    canStop: true, canWork: true, eligibleRunners: [], since: at, elapsedMs: 0, eta: null }));
  const blockers = empty ? [] : [{ id: "b1", kind: "approval_plan", taskId: "wait1", projectId: "mc0", projectName: projects[0]!.name, title: "Sign-in fails after a password change", since: at,
    who: { kind: "you" }, action: "approve_plan", where: { href: "/approvals/wait1" }, impact: 0, actionable: true }];
  return {
    "/api/agent-queues": { generatedAt: at, paused: false, runners: [], agents: [], running, queue: [], truncated: false },
    "/api/blockers": { generatedAt: at, blockers, summary: { total: blockers.length, mine: blockers.length, byKind: {}, byWho: {} }, truncated: false },
    "/api/projects": projects,
    "/api/orchestrator/messages": { nextBefore: 0, messages: empty ? [] : [
      { id: "m2", cursor: 2, role: "assistant", text: "Two tasks fit that. Pick one.", createdAt: at },
      { id: "m1", cursor: 1, role: "user", authorId: "someone", text: "start 85", createdAt: at },
    ] },
    "/api/orchestrator/actions": { nextBefore: 0, actions: empty ? [] : [
      action("a1", { issue: { key: "SHOP-85", title: "Sign-in fails after a password change on the second device", url: "https://tracker.example.com/issue/SHOP-85" } }),
      action("a2", { projectId: "mc1", issue: { key: "PAY-85", title: "Retry_the_webhook_delivery_with_a_very_long_unbroken_title_without_any_space" } }),
      action("a3", { type: "create_issue", status: "accepted", payload: '{"start":true}', proposal: { title: "Export settlements to CSV" }, issue: { key: "…" } }),
      action("a4", { type: "set_stage", status: "failed", payload: "{}", reason: "execute_failed", result: "stage: closes_task", proposal: { stage: "Done" }, issue: { key: "SHOP-12" } }),
    ] },
    "/api/orchestrator/live": empty ? { running: false, toolsNext: 0 } : { runId: "r1", state: "answered", running: false, toolsNext: 0, uncovered: [{ projectId: "mc1", name: projects[1]!.name, reason: "no_runner" }] },
  };
}

export interface Screen {
  name: string;
  path: (ids: Ids) => string;
  /** Signed out (login) instead of the demo Owner's session. */
  signedOut?: boolean;
  /** The first-run setup wizard: /api/setup/status answers setupRequired (the demo is already set up). */
  setupRequired?: boolean;
  /** Not part of the Telegram Mini App (it signs in with Telegram and has no setup). */
  noMiniApp?: boolean;
  /** KIN-271: only where the tab bar is (below 1024 px). */
  tabBar?: boolean;
  /** KIN-187: API paths (pathname, matched in full) the suite answers with HTTP 500, to show the page's error state. */
  fail?: RegExp;
  /** KIN-280: GET answers by pathname in place of the demo's own, for a state the demo does not have. */
  answers?: Record<string, unknown>;
  /** KIN-333: a page of the development gallery (web/build/gallery), which the server does not have. */
  gallery?: boolean;
  /** A write the screen makes, answered by the suite instead of the server: the demo data stays as seeded. */
  write?: { method: string; path: string; status: number; json: unknown };
  /** KIN-456: the write's answer is a refusal on purpose (4xx/5xx); its one response is not a console error. */
  expectRefusal?: boolean;
  /** KIN-456: a fixed WebAuthn API (PublicKeyCredential, navigator.credentials), whatever the test browser has. */
  webauthn?: boolean;
  /** KIN-582: a part that stays busy on purpose (an answer under way): the page is settled around it. */
  busy?: string;
  /** What to do after the page settled, e.g. open a dialog. */
  open?: (page: Page) => Promise<void>;
  /** `open` leaves a menu open: the picture is of the window, and the menu must survive it. */
  menu?: boolean;
  /** KIN-252: an API path (pathname, matched in full) the suite answers itself, for a state the demo does not have. */
  answer?: { path: RegExp; json: (get: (path: string) => Promise<unknown>, path: string) => Promise<unknown> };
}

/** KIN-645: tokens the demo does not have, with names and an address long enough to wrap. */
const mcpServerUrl = "https://kindevai.payments-platform.example.com/mcp";
const mcpTokens = [
  {
    id: "MT1", name: "Coding agent on the build laptop of the payments team", mode: "act", allProjects: true, projects: [],
    createdAt: "2026-11-30T10:00:00Z", lastUsedAt: "2026-12-01T08:00:00Z", expiresAt: "2027-03-01T10:00:00Z", hint: "x4Qa", status: "active",
  },
  {
    id: "MT2", name: "ci", mode: "read", allProjects: false, projects: [{ id: "P1", name: "settlement-reconciliation-service" }],
    createdAt: "2026-09-01T10:00:00Z", lastUsedAt: null, expiresAt: "2026-10-01T10:00:00Z", hint: "zz9q", status: "expired",
  },
];

/** KIN-586: the demo board with its cards rearranged, for states the demo does not have. */
const board = (change: (b: DemoBoard) => DemoBoard): Screen["answer"] => ({
  path: /^\/api\/projects\/[^/]+\/board$/,
  json: async (get, path) => change((await get(path)) as DemoBoard),
});
interface DemoBoard {
  columns: { id: string; category: string; count: number; wipLimit?: number }[];
  issues: ({ id: string; key: string; columnId: string; title: string } & Record<string, unknown>)[];
}
const emptyBoard = board((b) => ({ ...b, columns: b.columns.map((c) => ({ ...c, count: 0 })), issues: [] }));
/** Sixty cards in the second column: past the fifty it shows at once. */
const longBoard = board((b) => {
  const to = b.columns[1]!;
  const extra = Array.from({ length: 60 }, (_, i) => ({ ...b.issues[i % b.issues.length]!, id: `long-${i}`, key: `PAY-${200 + i}`, columnId: to.id }));
  return { ...b, columns: b.columns.map((c) => ({ ...c, count: c.id === to.id ? extra.length : 0 })), issues: extra };
});
/** Every way a card can be held: by a person (a plan, a question, a failure), by nothing but time, or just at work. */
const waitsBoard = board((b) => {
  const at = "2026-12-01T08:00:00Z";
  const held = (kind: string, who: string, action: string) => [{ kind, since: at, who: { kind: who }, action }];
  const states: Record<string, unknown>[] = [
    { task: { id: "w1", state: "AWAITING_APPROVAL" }, blockers: held("approval_plan", "owner", "approve_plan") },
    { task: { id: "w2", state: "RUNNING" }, blockers: undefined },
    { task: { id: "w3", state: "BLOCKED", blockReason: "decision" }, blockers: held("decision", "task_worker", "answer_decision") },
    { task: { id: "w4", state: "BLOCKED", blockReason: "cli_limit" }, blockers: held("cli_limit", "system", "wait") },
    { task: { id: "w5", state: "FAILED" }, blockers: held("failed", "role", "retry_task") },
  ];
  return { ...b, issues: b.issues.map((c, i) => ({ ...c, ...states[i % states.length] })) };
});

/** The deploy form with a repository chosen and `count` runners (KIN-588). */
async function deployForm(page: Page, count: number) {
  await page.locator(".gh-deploy [role=combobox][aria-expanded]").click();
  await page.locator(".combobox-option").first().click();
  const exact = page.locator(".gh-deploy-fields input[type=number]").first();
  await exact.fill(String(count));
  await exact.press("Tab");
  await page.locator(".gh-summary-panel").getByRole("progressbar").first().waitFor();
}

const thoughts = `The payout is computed in the account currency, so the conversion belongs in settle(), before the fee.

There are two callers: the nightly job and the manual payout. Both pass the merchant, so the currency is known.

**Checking the rounding**
The tests expect half-up at two digits. JPY has none: read the digits from the currency table instead of a constant.
`;

const noNetwork = (route: Route) => route.abort("internetdisconnected");

/** KIN-581: nothing gets through any more, and then the person sends a message in the chat on screen. */
async function sendOffline(page: Page) {
  await page.route("**/api/**", noNetwork);
  await page.evaluate(() => window.dispatchEvent(new Event("offline")));
  await page.locator(".notice").waitFor();
  const composer = page.locator(".composer").filter({ visible: true }).first();
  await composer.locator("textarea").fill("Сначала проверьте округление сумм в иенах, потом меняйте расчёт выплаты.");
  await composer.locator(".composer-send").click();
  await page.locator(".unsent").waitFor();
  await composer.locator("textarea").blur(); // while it has the focus a phone's tab bar is away
}

/** KIN-587: a resource policy with own thresholds and the force stop on. `recovery` makes it one the server refuses. */
function ownPolicy(recovery: { cpuBelowPercent?: number } = {}): Screen["answer"] {
  return {
    path: /^\/api\/runners\/[^/]+\/resource-policy$/,
    json: async (get, path) => {
      const view = (await get(path)) as { policy: Record<"suspend" | "critical" | "recovery" | "disk", Record<string, unknown>> };
      const p = view.policy;
      return {
        ...view,
        policy: {
          ...p, suspend: { ...p.suspend, cpuAbovePercent: 70 }, critical: { ...p.critical, forceStop: true },
          recovery: { ...p.recovery, ...recovery }, disk: { minFreeBytes: 20 * 2 ** 30 },
        },
      };
    },
  };
}

/** KIN-569: a choice the planner offers in the plan discussion (the demo's planner asks nothing). */
const plannerAsks: Screen["answer"] = {
  path: /^\/api\/tasks\/[^/]+\/decisions$/,
  json: async () => ({
    canAnswer: true,
    decisions: [{
      id: "demo-decision", stepId: "planner_demo", stepKey: "planner", fence: 1, kind: "choice", state: "open", recommended: "digest",
      question: "How should the existing card fingerprints be moved to the encrypted column?",
      options: [
        { id: "digest", label: "Backfill in batches", detail: "The service keeps running; both columns are read until the backfill ends." },
        { id: "window", label: "One migration in a maintenance window", detail: "Simpler, but payments stop for a few minutes." },
      ],
      createdAt: "2026-12-01T08:30:00Z", expiresAt: "2026-12-04T08:30:00Z",
    }],
  }),
};

/** KIN-422: a question asked while the agent works: it waits for a free machine, or is answered. */
const askedDuringTheRun = (answered: boolean): Screen["answer"] => ({
  path: /^\/api\/tasks\/[^/]+\/chat$/,
  json: async () => {
    const at = "2026-12-01T08:58:00Z";
    const turn = { id: "demo-turn", state: answered ? "ANSWERED" : "QUEUED", number: 1, createdAt: at, updatedAt: at };
    return {
      canAsk: true, maxMessageChars: 4000, active: answered ? null : turn, wait: answered ? null : { code: "busy" },
      messages: [
        { id: "demo-q", role: "user", author: "u1", text: "Будет ли оплата работать в старых версиях Safari?", createdAt: at, turn },
        ...(answered ? [{ id: "demo-a", role: "assistant", author: "agent/claude", agent: "claude", model: "sonnet", replyTo: "demo-q", createdAt: "2026-12-01T08:59:00Z", workMs: 21_000,
          text: "Да. Кнопка появляется, только если браузер поддерживает Apple Pay. В остальных остаётся оплата картой, и этот путь **не меняется**." }] : []),
      ],
    };
  },
});
/** KIN-422: chooses what the message is, by its place. */
const chooseMode = (n: number) => async (page: Page) => {
  await page.locator(".task-feed-modes label").nth(n).click({ force: true }); // a closed one is aria-disabled, which a plain click waits out
  await page.mouse.move(0, 0);
};

/** KIN-435: a task that nobody has talked about and that has no plan yet. */
const untalked: Screen["answer"] = {
  path: /^\/api\/tasks\/[^/]+$/,
  json: async (get, path) => {
    const d = (await get(path)) as { task?: object };
    return d.task ? { ...d, revision: null, planning: null, execution: null, pullRequests: [], task: { ...d.task, state: "CREATED", planRevision: 0 } } : d;
  },
};

/** KIN-569: the task stands on its agent's question: the card and the header's "decision" blocker together. */
const failedTask: Screen["answer"] = {
  path: /^\/api\/(blockers|tasks\/[^/]+)$/,
  json: async (get, path) => {
    const { tasks } = (await get("/api/tasks")) as { tasks: { id: string; title: string }[] };
    const task = tasks.find((t) => t.title === "Settle payouts in the merchant's currency")!;
    if (path !== "/api/blockers") {
      const d = (await get(path)) as { task?: { id: string; state: string }; execution?: { steps: { state: string; attempts: { number: number }[] }[] } };
      if (d.task?.id !== task.id) return d;
      // A later attempt of its first step failed on the tests, after the one the handoff is about (as the server has it).
      const steps = (d.execution?.steps ?? []).map((step, i) => {
        if (i > 0) return step;
        const last = step.attempts.at(-1)!;
        return { ...step, state: "FAILED", attempts: [...step.attempts, { ...last, number: last.number + 1, state: "FAILED", role: "implementer", testStatus: "failed" }] };
      });
      return { ...d, execution: { ...d.execution, steps }, task: { ...d.task, state: "FAILED", blockReason: undefined, reason: "exit status 1: the test command failed\nFAIL settle_test.go:41: rounding of JPY" } };
    }
    const list = (await get(path)) as { blockers: { taskId?: string }[] };
    return {
      ...list,
      blockers: [
        { id: `failed/${task.id}`, kind: "failed", projectName: "Acme Payments", title: task.title, taskId: task.id, taskState: "FAILED",
          who: { kind: "role", id: "project_admin" }, action: "retry_task", where: { href: `/tasks/${task.id}` }, since: "2026-12-01T08:30:00Z", impact: 0, actionable: true, mine: true },
        ...list.blockers.filter((b) => b.taskId !== task.id),
      ],
    };
  },
};

/** KIN-528: the merge was refused: a conflict the agent stopped on, its files named. */
const refusedMerge: Screen["answer"] = {
  path: /^\/api\/(blockers|tasks\/[^/]+)$/,
  json: async (get, path) => {
    const { tasks } = (await get("/api/tasks")) as { tasks: { id: string; title: string }[] };
    const task = tasks.find((t) => t.title === "Settle payouts in the merchant's currency")!;
    const why = "the merge of acme/billing (feature/payouts) failed: merge conflict with dev: the conflict is too large";
    if (path !== "/api/blockers") {
      const d = (await get(path)) as { task?: { id: string } };
      if (d.task?.id !== task.id) return d;
      const pr = { repository: "acme/billing", branch: "feature/payouts", headSha: "3f9a1c07d2b84e6a5c0d91b7e4a28f6153cde7b0", state: "open",
        number: 41, url: "https://github.com/acme/billing/pull/41", base: "dev", ci: "passed", current: true, merge: "failed", mergeError: why,
        mergeCause: "conflict", mergeConflicts: ["internal/payouts/fx.go", "internal/payouts/settle.go", "internal/payouts/testdata/rates.json"],
        mergeConflictsTotal: 11, agentOnRetry: true, updatedAt: "2026-12-01T08:30:00Z" };
      return { ...d, pullRequests: [pr], task: { ...d.task, state: "BLOCKED", blockReason: "ci", reason: why } };
    }
    const list = (await get(path)) as { blockers: { taskId?: string }[] };
    return {
      ...list,
      blockers: [
        { id: `merge/${task.id}`, kind: "merge_failed", projectName: "Acme Payments", title: task.title, taskId: task.id, taskState: "BLOCKED",
          who: { kind: "role", id: "project_admin" }, action: "retry_merge", where: { href: `/tasks/${task.id}#ci` }, detail: why,
          since: "2026-12-01T08:30:00Z", impact: 1, actionable: true, mine: true },
        ...list.blockers.filter((b) => b.taskId !== task.id),
      ],
    };
  },
};

const blockedOnQuestion: Screen["answer"] = {
  path: /^\/api\/(blockers|tasks\/[^/]+(\/decisions)?)$/,
  json: async (get, path) => {
    if (path.endsWith("/decisions")) return plannerAsks!.json(get, path);
    if (path !== "/api/blockers") {
      const d = (await get(path)) as { task?: { state: string } };
      return d.task ? { ...d, task: { ...d.task, state: "BLOCKED" } } : d;
    }
    const list = (await get(path)) as { blockers: { taskId?: string; title: string }[] };
    const { tasks } = (await get("/api/tasks")) as { tasks: { id: string; title: string }[] };
    const task = tasks.find((t) => t.title === "Settle payouts in the merchant's currency")!;
    return {
      ...list,
      blockers: [
        { id: `decision/${task.id}`, kind: "decision", projectName: "Acme Payments", title: task.title, taskId: task.id, taskState: "BLOCKED",
          who: { kind: "owner" }, action: "answer_decision", where: { href: `/tasks/${task.id}` }, since: "2026-12-01T08:30:00Z",
          actionable: true, mine: true, detail: "How should the existing card fingerprints be moved to the encrypted column?" },
        ...list.blockers.filter((b) => b.taskId !== task.id),
      ],
    };
  },
};

/** KIN-252: the preview of a YouTrack import (the demo is not connected to a YouTrack). */
const importPreview = (project: (get: (path: string) => Promise<unknown>) => Promise<string>): Screen["answer"] => ({
  path: /^\/api\/projects\/[^/]+\/tracker\/import$/,
  json: async (get) => {
    const { columns } = (await get(`/api/projects/${await project(get)}/tracker`)) as { columns: { id: string; category: string }[] };
    const column = (c: string) => columns.find((x) => x.category === c)?.id ?? "";
    return {
      available: true,
      sourceProject: "PAY",
      import: {
        id: "demo-import", state: "ready", sourceProject: "PAY", canContinue: false, truncated: false, createdAt: "2026-12-01T08:55:00Z",
        counts: { found: 48, pending: 42, imported: 0, existing: 4, deleted: 0, skipped: 2, attachments: 17, comments: 0, commentsSkipped: 0,
          labelsSkipped: 0, textsCut: 0, links: 0, linksSkipped: 0 },
        states: [{ name: "Backlog", count: 25, columnId: column("backlog") }, { name: "In Progress", count: 6, columnId: column("in_progress") },
          { name: "Open", count: 8, columnId: column("todo") }, { name: "To Verify", count: 3, columnId: column("review") }],
        skipped: [{ key: "PAY-31", reason: "restricted" }, { key: "PAY-44", reason: "restricted" }],
      },
    };
  },
});

const at = "2026-12-01T08:30:00Z";
const githubApp = (installations: unknown[]) => ({
  youtrack: null,
  github: { appId: 2104417, slug: "kindevai-4f2k9q", privateKey: { set: true, updatedAt: at }, webhookSecret: { set: true, updatedAt: at },
    updatedAt: at, check: { status: "ok", detail: "kindevai-4f2k9q", requestedAt: at, checkedAt: at }, lastDeliveryAt: null, installations },
});
const manifest = (flow: unknown = null) => ({ "/api/integrations/github/manifest": { available: true, webhook: true, flow } });

/** KIN-613: a connected App with a new one that is not in use. */
const newGitHubApp = (candidate: object) => {
  const { github } = githubApp([{ account: "acme", url: "https://github.com/organizations/acme/settings/installations/7", suspended: false, missing: [], runners: true }]);
  return { "/api/integrations": { youtrack: null, github: { ...github, candidate: { webhookSecret: false, ...candidate } } }, ...manifest() };
};
const waitingGitHubApp = {
  appId: 2230981, slug: "kindevai-8h3m1c", state: "waiting", check: { status: "ok", detail: "kindevai-8h3m1c", requestedAt: at, checkedAt: at }, waitsUntil: "2026-12-02T08:30:00Z",
  losing: [
    { fullName: "acme/orders", project: "Online shop", reason: "not_installed" },
    { fullName: "acme/payments", project: "Online shop", reason: "not_installed" },
    { fullName: "acme/web", project: "Platform", reason: "permission_missing", missing: ["pull_requests", "checks"] },
    { fullName: "acme/build-images", reason: "runners" },
  ],
};

/** KIN-322: what the YouTrack of `connectedSystems` has to link. */
const youtrackProjects = {
  projects: [
    { shortName: "SHOP", name: "Online shop", archived: false, linkedTo: null },
    { shortName: "OPS", name: "Operations", archived: false, linkedTo: { id: "ops", name: "Platform" } },
    { shortName: "SUP", name: "Customer support", archived: false, linkedTo: null },
    ...Array.from({ length: 12 }, (_, i) => ({ shortName: `TEAM${i + 1}`, name: `Team ${i + 1}`, archived: i > 9, linkedTo: null })),
  ],
  total: 15, truncated: false, readAt: at, check: { status: "ok", requestedAt: at, checkedAt: at },
};

/** KIN-324: a project of twenty services on a plan without branch rules, with one problem among them. */
const twentyRepositories: Screen["answer"] = {
  path: /^\/api\/projects\/[^/]+\/integrations$/,
  json: async () => {
    const about: [string, string, string][] = [
      ["gateway", "backend", "The only public API: checks the caller and passes requests on"], ["web", "frontend", "The shop's pages"], ["app", "mobile", "iOS and Android"],
      ["orders", "service", "Orders from the basket to the delivery"], ["payments", "service", "Payment providers, refunds and the daily settlement with the bank"],
      ["contracts", "library", "Messages and API types shared by the services"], ["infra", "infrastructure", ""], ["handbook", "docs", ""],
      ...Array.from({ length: 12 }, (_, i): [string, string, string] => [`service-${i + 1}`, i % 4 ? "service" : "", i % 3 ? "Background work" : ""]),
    ];
    return {
      projectId: "shop", youtrackProject: "", youtrackLink: "",
      repositories: about.map(([name, role, description], i) => ({
        id: name, owner: "acme", name, fullName: `acme/${name}`, integrationBranch: "dev", testCommand: "make test", role, description, descriptionFromGithub: false, main: name === "gateway",
        protectedBranches: ["main", "master"], createdAt: at, updatedAt: at,
        github: { installed: true, defaultBranch: "main", protection: "unprotected", unprotected: ["main"], noBranchRules: true, branchMissing: i === 4, sync: { status: "ok", requestedAt: at, checkedAt: at } },
      })),
    };
  },
};

/** KIN-261: the demo board as it is after a switch to YouTrack — a read-only archive. */
const archive: Screen["answer"] = {
  path: /^\/api\/(projects\/[^/]+\/(board|tracker)|issues\/PAY-\d+(\/attachments)?)$/,
  json: async (get, path) => {
    const body = (await get(path)) as Record<string, unknown>;
    if (path.endsWith("/attachments")) {
      return { ...body, canUpload: false, attachments: (body.attachments as object[]).map((a) => ({ ...a, canDelete: false })) };
    }
    const youtrack = { provider: "youtrack", youtrackProject: { key: "PAY", href: "https://youtrack.example.com/issues/PAY" } };
    return { ...body, ...youtrack, ...("canRun" in body ? { canRun: false, canManage: false } : {}) };
  },
};

/** KIN-380: the demo's project as if its tasks came from YouTrack. The demo has no YouTrack, so the suite answers. */
const youtrackStatus = { shortName: "PAY", href: "https://youtrack.example.com/issues/PAY", access: "members", reading: false, read: 0, syncedAt: "2026-12-01T08:58:00Z", truncated: false, columns: "agile", agile: "Payments" };
const owns = { kind: "owner" };
const youtrackIssues = (
  [
    [61, "c0", "Let people pay with a saved card", "Major", "anna", ["checkout", "mobile"]],
    [58, "c0", "Show why a card was declined", "Critical", "", ["checkout"]],
    [57, "c0", "Round refunds the way the bank does", "Normal", "", []],
    [49, "c0", "Remove the old receipt template", "Minor", "igor", ["debt"]],
    [60, "c1", "Retry failed payments", "Major", "anna", ["checkout"], { id: "demo", state: "RUNNING" }],
    [55, "c1", "Export the daily settlement", "Normal", "", ["reports"], { id: "demo", state: "AWAITING_APPROVAL" }, [{ kind: "approval_plan", since: "2026-12-01T07:40:00Z", who: owns, action: "approve_plan" }]],
    [52, "c2", "Warn before a subscription ends", "Normal", "igor", []],
    [44, "c3", "Send receipts by e-mail", "Normal", "anna", ["mail"], { id: "demo", state: "COMPLETED" }],
  ] as const
).map(([n, columnId, summary, priority, who, tags, task, blockers]) => ({
  id: `PAY-${n}`, columnId, summary, priority, tags, task, blockers, state: ["To do", "In progress", "Review", "Done"][Number(columnId[1])], resolved: columnId === "c3",
  assigneeLogin: who || undefined, assigneeName: { anna: "Anna Kovalenko", igor: "Igor Petrov", "": undefined }[who], updatedAt: "2026-12-01T08:10:00Z", restricted: n === 49 || undefined,
}));
const youtrackFacets = { assignees: [{ login: "anna", name: "Anna Kovalenko" }, { login: "igor", name: "Igor Petrov" }], priorities: ["Critical", "Major", "Normal", "Minor"], tags: ["checkout", "mobile"], states: ["To do", "In progress", "Review", "Done"] };
const youtrackDetail = {
  description: "People type the card number for every order. Offer the card they used last.\n\n**Done when**\n\n- the last card is offered first;\n- another card can be added;\n- the number is never stored, only the provider's token.",
  descriptionCut: false, reporter: "Maria Sokolova", createdAt: "2026-11-28T10:00:00Z", olderComments: false,
  comments: [{ author: "Anna Kovalenko", at: "2026-11-30T09:20:00Z", text: "The provider already returns a token. We need `customer_id` in the request.", cut: false }],
  attachments: [{ name: "saved-card.png", mime: "image/png", size: 184_320 }],
  links: [{ kind: "blocked_by", relation: "depends on", issueId: "PAY-44", summary: "Send receipts by e-mail", resolved: true, href: "https://youtrack.example.com/issue/PAY-44", here: true }],
};
const youtrack = (status: object = {}): Screen["answer"] => ({
  path: /^\/api\/projects\/[^/]+\/(board|youtrack\/(board|issues|run-choices|issues\/PAY-\d+))$/,
  json: async (get, path) => {
    if (path.endsWith("/youtrack/board")) {
      const column = (id: string, name: string, count: number, resolved = false, wipLimit?: number) => ({ id, name, states: [name], resolved, wipLimit, count, shown: youtrackIssues.filter((i) => i.columnId === id).length });
      return { status: { ...youtrackStatus, ...status }, issues: youtrackIssues, facets: youtrackFacets,
        columns: [column("c0", "To do", 4), column("c1", "In progress", 2, false, 3), column("c2", "Review", 1), column("c3", "Done", 214, true)] };
    }
    if (path.endsWith("/issues")) return { status: youtrackStatus, issues: youtrackIssues, total: 221, pageSize: 50, facets: youtrackFacets };
    if (path.endsWith("/run-choices")) return { plans: true, agents: [{ agent: "claude", available: true }, { agent: "codex", available: false, reason: "signed_out" }] };
    const n = path.match(/PAY-(\d+)$/)?.[1];
    if (n) return { status: youtrackStatus, issue: youtrackIssues.find((i) => i.id === `PAY-${n}`), href: `https://youtrack.example.com/issue/PAY-${n}`, detail: youtrackDetail, readAt: "2026-12-01T08:59:00Z", loading: false };
    return { ...((await get(path)) as object), provider: "youtrack" };
  },
});

/** KIN-568: the demo has no open question, so the suite answers: the first demo task's agent asks one. */
const asks: Screen["answer"] = {
  path: /^\/api\/blockers$/,
  json: async (get, path) => {
    const body = (await get(path)) as { blockers: { taskId?: string; title: string }[] };
    const first = body.blockers.find((b) => b.taskId)!;
    const question = {
      ...first, id: "decision/demo", kind: "decision", taskState: "BLOCKED", who: { kind: "task_worker" }, action: "answer_decision", actionable: true, mine: true,
      where: { href: `/tasks/${first.taskId}` }, since: "2026-12-01T08:20:00Z", impact: 1,
      detail: "Хранить токен карты у нас или только у провайдера? От этого зависит миграция базы данных и срок выпуска оплаты в мобильном приложении.",
    };
    return { ...body, blockers: [question, ...body.blockers.filter((b) => b.taskId !== first.taskId)] };
  },
};

/** Opens a dialog with the first button of a selector and waits for it. */
async function openDialog(page: Page, button: string) {
  await page.locator(button).first().click();
  await page.locator("dialog[open]").waitFor();
}

async function openPalette(page: Page) {
  await openDialog(page, ".search button");
  await page.locator(".palette-row").first().waitFor();
}

/** KIN-279: one profile for everything, a rule for one program, a test that passed and one that failed. */
const office = {
  id: "office", name: "Office proxy", proxy: { scheme: "http", host: "proxy.example.com", port: 3128, username: "kindevai", url: "http://kindevai@proxy.example.com:3128" },
  passwordSet: true, enforcement: "monitor", dns: "system", failClosed: false, expectedIpv4: "203.0.113.10", expectedIpv6: "", allow: [], diagnosticUrl: "",
  assigned: [{ level: "system", target: "" }], createdAt: at, updatedAt: at,
};
const strict = {
  ...office, id: "strict", name: "Codex through the datacentre", enforcement: "strict", dns: "proxy", failClosed: true, passwordSet: false, expectedIpv4: "198.51.100.4",
  proxy: { scheme: "socks5", host: "10.0.0.5", port: 1080, username: "", url: "socks5://10.0.0.5:1080" }, allow: [{ host: "api.openai.com", ports: [443] }],
  assigned: [{ level: "role", target: "codex" }],
};
const network: Pick<Screen, "answers" | "answer"> = {
  answers: {
    "/api/network/profiles": [office, strict],
    "/api/network/assignments": [{ level: "system", target: "", profileId: "office" }, { level: "role", target: "codex", profileId: "strict" }],
  },
  answer: {
    path: /^\/api\/network\/tests$/,
    json: async (get) => {
      const runnerId = ((await get("/api/runners")) as { id: string; hostname: string }[]).find((r) => r.hostname === "build-01")!.id;
      const passed = {
        id: "t2", runnerId, profileId: "office", status: "ok", code: "", detail: "", expectedIpv4: "203.0.113.10", expectedIpv6: "", observedIpv4: "203.0.113.10",
        observedIpv6: "", checks: [{ name: "github", host: "github.com", ok: true, code: "", latencyMs: 47 }], durationMs: 640, requestedAt: at, completedAt: at,
      };
      return [passed, { ...passed, id: "t1", profileId: "strict", status: "failed", code: "proxy_unreachable", observedIpv4: "", expectedIpv4: "198.51.100.4", checks: [] }];
    },
  },
};

/** KIN-279: everything connected, YouTrack with its intake. */
const connectedSystems = {
  "/api/integrations": {
    youtrack: { baseUrl: "https://acme.youtrack.cloud", token: { set: true, updatedAt: at }, updatedAt: at, check: { status: "ok", detail: "kindevai-bot", requestedAt: at, checkedAt: at } },
    github: githubApp([{ account: "acme", url: "https://github.com/organizations/acme/settings/installations/7", suspended: false, missing: [], runners: true }]).github,
  },
  ...manifest(),
  "/api/integrations/youtrack/intake": {
    pollIntervalSeconds: 60, webhookSecret: { set: false, updatedAt: null }, webhookPath: "/api/webhooks/youtrack", webhookHeader: "X-Kindevai-Webhook-Secret",
    health: { state: "ok", lastError: "" }, links: [{ userId: "u1", login: "maria", youtrackLogin: "maria.k", updatedAt: at }],
  },
};

/** KIN-589: a project linked to YouTrack, for its Tracker tab. */
const linkedYouTrack: Screen["answer"] = {
  path: /^\/api\/projects\/[^/]+\/(integrations|youtrack|tracker\/import)$/,
  json: async (_get, path) =>
    path.endsWith("/integrations") ? { projectId: "shop", youtrackProject: "SHOP", youtrackLink: "found", boardAccess: "members", repositories: [] }
    : path.endsWith("/import") ? { available: true, sourceProject: "SHOP", import: null }
    : { connected: true, binding: { shortName: "SHOP", triggerTag: "kindevai", autoPlan: true, states: { RUNNING: "In Progress", COMPLETED: "Done" } }, status: "ok", lastPolledAt: at, recent: [] },
};

const refusedYouTrack = {
  ...connectedSystems,
  "/api/integrations": {
    ...connectedSystems["/api/integrations"],
    youtrack: {
      ...connectedSystems["/api/integrations"].youtrack,
      candidate: { baseUrl: "https://acme-new.youtrack.cloud", check: { status: "failed", code: "unauthorized", detail: "HTTP 401", requestedAt: at, checkedAt: at } },
      projects: [{ id: "p1", name: "Online shop", shortName: "SHOP" }, { id: "p2", name: "Platform", shortName: "OPS" }],
    },
  },
};

/** What a machine that can check its address reports about it. */
const measured = {
  decidedAt: "2026-12-01T08:00:00Z", supported: true, strict: false, expectedIpv6: "", checkedAt: "2026-12-01T08:59:00Z",
  routes: [{ clis: ["claude", "codex"], ipv4: "203.0.113.10", ipv6: "", ipv6Open: false, confirmIpv6: "", code: "", verdict: "" }],
};
/** The demo's machines with this IPv4 check instead of their own. */
const ipv4Check = (check: object): Screen["answer"] => ({
  path: /^\/api\/network\/runner-checks$/,
  json: async (get, path) => ((await get(path)) as object[]).map((c) => ({ ...c, ...measured, ...check })),
});

// KIN-282: a panel on its way to the first task, step by step: the demo's own setup is finished and its guide hidden.
const firstRun = (upTo: "github" | "project" | "machine" | "cli" | "task", guide: object = {}): Record<string, unknown> => {
  const done = (step: string) => ["github", "project", "machine", "cli", "task"].indexOf(step) < ["github", "project", "machine", "cli", "task"].indexOf(upTo);
  const shop = { id: "shop", name: "Online shop" };
  const cli = { name: "claude", installed: true, version: "2.1.332 (Claude Code)", path: "", login: done("cli") ? "signed_in" : "signed_out", managed: false, installable: false,
    signIn: { exact: true, options: [{ method: "setup_token", commands: ["claude setup-token", "ai-runner cli-login claude"] }] } };
  const machine = { id: "box", status: "approved", availability: "online", fingerprint: "SHA256:8y5pJ0yQm2vGq5K1d7sRr3Xk", publicKey: "", hostname: "maria-laptop", os: "linux", arch: "amd64",
    version: "1.4.0", enrolledAt: at, approvedAt: at, disabledAt: null, revokedAt: null, lastSeenAt: at, projects: [shop], lastHeartbeatAt: at, capabilities: null, clis: [cli] };
  return {
    "/api/setup/guide": {
      dismissed: false, dismissedAt: null, hasRepository: done("project"), hasPullRequest: false, sampleTaskId: "", usesYouTrack: false, publicUrl: "https://kindevai.example.com",
      repository: done("project") ? { projectId: "shop", fullName: "acme/online-shop", integrationBranch: "dev", ready: true } : null, ...guide,
    },
    "/api/integrations": done("github") ? githubApp([{ account: "acme", url: "https://github.com/settings/installations/7", suspended: false, missing: [], runners: true }]) : { youtrack: null, github: null },
    "/api/github/repositories": { repositories: ["acme/docs", "acme/online-shop"].map((fullName, id) => ({ id, fullName, private: true, archived: false, syncedAt: at })) },
    "/api/projects": done("project") ? [{ ...shop, slug: "online-shop", myRole: "owner", createdAt: at }] : [],
    "/api/runners": done("machine") ? [machine] : [],
    "/api/runners/box": machine,
    "/api/network/runner-checks": [{ runnerId: "box", mode: "skip", decidedAt: at, supported: true, strict: false, expectedIpv4: "", expectedIpv6: "", state: "unknown", code: "", routes: [], checkedAt: null }],
    ...manifest(),
  };
};
const newToken: Screen["write"] = {
  method: "POST",
  path: "/api/runners/enrollment-tokens",
  status: 201,
  json: {
    enrollmentToken: { id: "visual", state: "pending", createdAt: "2026-12-01T09:00:00Z", expiresAt: "2026-12-01T09:10:00Z" },
    token: "example-one-time-token-shown-by-the-visual-suite",
    install: { server: "https://kindevai.example.com", version: "v1.4.0", ciWorkloads: true },
  },
};

/** Text, a file and one that is refused: what the form looks like when it is in use. */
async function fillRequest(page: Page) {
  const form = page.getByRole("dialog");
  const file = (name: string, bytes: number) => ({ name, mimeType: "text/plain", buffer: Buffer.alloc(bytes, "x") });
  await form.locator("input[type=file]").setInputFiles([file("receipt-mockup.txt", 48_000), file("production.log", 21 * 1024 * 1024)]);
  await form.locator("input").first().fill("Show a receipt link after payment");
  await form.locator("textarea").fill("**Goal:** the order page links to the receipt.\n\n**Check:** an order without a receipt shows no link.\n\n**Leave alone:** the emails.");
  await form.locator(".dialog-head h2").focus();
}

/** KIN-593: paths stored before the server checked them: only such ones, one beside a good one, one in a category that is off. */
const suspectPaths: Screen["answer"] = {
  path: /^\/api\/projects\/[^/]+\/risk-policy$/,
  json: async () => ({ custom: true, rules: [
    { category: "paths", risk: "L2", patterns: ["{deploy,infra}/**"], suspect: [{ pattern: "{deploy,infra}/**", code: "pattern_braces" }] },
    { category: "migrations", risk: "L2", patterns: ["**/migrations/**", "db/**.sql"], suspect: [{ pattern: "db/**.sql", code: "pattern_stars" }] },
    { category: "security", risk: "L3", patterns: ["**/auth/**"] },
    { category: "db_schema", risk: "L0", patterns: ["a/**, b/**"], suspect: [{ pattern: "a/**, b/**", code: "pattern_comma" }] },
  ], defaults: [], version: "v1", maxPatterns: 32, defaultsVersion: "d1" }),
};

async function openProjectSide(page: Page) {
  if (page.viewportSize()!.width < 1024) return;
  await page.locator(".wb-talk-head label").first().click();
  await page.locator(".project-chat textarea").waitFor();
  await page.mouse.move(0, 0);
}

/** KIN-584: leaves a visit of a month ago in the browser and opens the page again. */
async function lastVisit(page: Page) {
  const { user } = (await (await page.request.get("/api/auth/session")).json()) as { user: { id: string } };
  const look = new Date(Date.parse(DEMO_NOW) - 30 * 24 * 3600_000).toISOString();
  await page.evaluate(([key, visit]) => window.localStorage.setItem(key!, visit!),
    [`kindevai.visit.${user.id}`, JSON.stringify({ look, at: Date.parse(look) })]);
  await page.reload();
}

/** KIN-582: a project chat with work in it: the demo has no orchestrator runner, so the suite answers. */
function projectChat(run?: "running" | "waiting"): Screen["answer"] {
  const ago = (min: number) => new Date(Date.parse(DEMO_NOW) - min * 60_000).toISOString();
  const task = (id: string, title: string, state: string) => ({ id, title, state });
  const act = (id: string, cursor: number, messageId: string, over: object) =>
    ({ id, cursor, type: "create_task", status: "applied", payloadHash: "h", payload: "{}", tasks: [], messageId, createdAt: ago(20), ...over });
  const line = (id: string, cursor: number, over: object) => ({ id, cursor, role: "assistant", text: "", createdAt: ago(30 - cursor), ...over });
  return {
    path: /^\/api\/projects\/[^/]+\/orchestrator\/(messages|actions|live)$/,
    json: async (_get, path) => {
      if (path.endsWith("/live")) return run ? { runId: "r1", state: run, wait: run === "waiting" ? "runners_busy" : undefined, running: run === "running", toolsNext: 0 } : { running: false, toolsNext: 0 };
      if (path.endsWith("/actions")) return { nextBefore: 0, actions: [
        act("a1", 1, "m2", { tasks: [task("t-receipt", "Ссылка на чек после оплаты", "VERIFYING")] }),
        act("a2", 2, "m2", { tasks: [task("t-retry", "Повтор списания при сбое сети", "RUNNING")] }),
        act("a3", 3, "m4", { type: "note_task", tasks: [task("t-receipt", "Ссылка на чек после оплаты", "VERIFYING")], proposal: { text: "Чек пусть открывается в новой вкладке" } }),
        act("a4", 4, "m4", { type: "cancel_task", status: "pending_confirmation", tasks: [task("t-csv", "Удалить старый экспорт CSV", "READY")], proposal: {} }),
        act("a5", 5, "m4", { type: "revise_plan", status: "pending_confirmation", tasks: [task("t-retry", "Повтор списания при сбое сети", "RUNNING")], proposal: { planRevision: 2,
          steps: [
            { key: "retry", title: "Повторять списание с паузами", repository: "acme/payments-api", scope: ["internal/capture/**"], change: "changed", changed: ["scope"] },
            { key: "tests", title: "Тесты на повтор", repository: "acme/payments-api", scope: ["internal/capture/*_test.go"], dependsOn: ["retry"], change: "added" },
          ],
          removed: [{ key: "alert", title: "Оповещение дежурному" }] } }),
      ] };
      return { nextBefore: 0, messages: [
        line("m1", 1, { role: "user", authorId: "someone", text: "Добавь ссылку на чек после оплаты. И почини повторное списание, если сеть моргнула" }),
        line("m2", 2, { text: "Это две независимые задачи, поэтому делаю их одновременно." }),
        line("m3", 3, { role: "user", authorId: "someone", text: "Чек пусть открывается в новой вкладке. И экспорт CSV нам, кажется, больше не нужен" }),
        line("m4", 4, { text: "Передал агенту. Отмену экспорта подтвердите сами." }),
        line("m5", 5, { role: "system", text: "x", code: "task_merged", params: { taskId: "t-journal", pullRequest: 41, untrusted: { title: "Экспорт журнала", summary: "Добавил выгрузку журнала в CSV и тесты на неё." } } }),
        line("m6", 6, { role: "system", text: "x", code: "task_failed", params: { taskId: "t-py", untrusted: { title: "Python 3.13 в планировщике", summary: "Два теста планировщика падают: модуль distutils удалён." } } }),
        ...(run ? [line("m7", 7, { role: "user", authorId: "someone", text: "Сначала почини списание", createdAt: ago(0) })] : []),
      ].reverse() };
    },
  };
}

/**
 * A project chat with files: messages sent with them (one of files alone), and in the field a file that is over the
 * limit, refused before any upload. The suite answers the limits too, so nothing is stored in the demo.
 */
function projectChatFiles(): Screen["answer"] {
  const ago = (min: number) => new Date(Date.parse(DEMO_NOW) - min * 60_000).toISOString();
  const file = (id: string, name: string, size: number, kind: string, contentType: string) => ({ id, name, size, kind, contentType, createdAt: ago(12) });
  return {
    path: /^\/api\/projects\/[^/]+\/orchestrator\/(messages|actions|live|attachments\/limits)$/,
    json: async (_get, path) => {
      if (path.endsWith("/limits")) return { maxFileBytes: 1 << 20, maxMessageBytes: 4 << 20, maxFiles: 10 };
      if (path.endsWith("/live")) return { running: false, toolsNext: 0 };
      if (path.endsWith("/actions")) return { nextBefore: 0, actions: [] };
      return { nextBefore: 0, messages: [
        { id: "f1", cursor: 1, role: "user", authorId: "someone", createdAt: ago(12), text: "Посмотри выгрузку: в ней суммы в иенах округлены неверно",
          attachments: [file("fa1", "выгрузка-платежей-за-ноябрь-2026-по-всем-магазинам.csv", 48_213, "text", "text/csv"), file("fa2", "Сверка с банком.pdf", 381_440, "document", "application/pdf")] },
        { id: "f2", cursor: 2, role: "assistant", createdAt: ago(11), text: "В выгрузке 14 строк с иенами, во всех сумма округлена до сотых. Завести задачу на исправление?" },
        { id: "f3", cursor: 3, role: "user", authorId: "someone", createdAt: ago(3), text: "", attachments: [file("fa3", "logs.tar.gz", 1_204_000, "archive", "application/gzip")] },
        { id: "f4", cursor: 4, role: "assistant", createdAt: ago(2), text: "Журнал получил. Ошибка округления видна в трёх записях." },
      ].reverse() };
    },
  };
}

/** A file larger than the chat takes is picked: its row says why it was refused and offers Remove. */
async function pickLargeFile(page: Page) {
  const composer = page.locator(".composer").filter({ visible: true }).first();
  await composer.locator(".composer-files").setInputFiles({ name: "запись-экрана.mp4", mimeType: "video/mp4", buffer: Buffer.alloc((1 << 20) + 1) });
  await composer.locator(".attachment-item.error").waitFor();
}

export const screens: Screen[] = [
  { name: "login", path: () => "/", signedOut: true, noMiniApp: true },
  { name: "setup-wizard", path: () => "/", signedOut: true, setupRequired: true, noMiniApp: true },
  { name: "overview", path: () => overview },
  // KIN-657: the chat over all projects: "/" on a phone, the right panel on a computer.
  { name: "main-chat", path: () => "/", answers: mainChatAnswers() },
  { name: "main-chat-empty", path: () => "/", answers: mainChatAnswers(true) },
  // KIN-584: the person was last here a month before the demo's "now".
  { name: "overview-since", path: () => overview, open: lastVisit },
  // KIN-575: who manages several projects picks the chat from a menu; with one project the heading links to it.
  {
    name: "overview-chat-menu",
    path: () => overview,
    menu: true,
    open: async (page) => {
      await page.locator(".page-head .menu-wrap button").click();
      await page.getByRole("menu").waitFor();
    },
  },
  { name: "overview-chat-one", path: () => overview, answers: { "/api/projects": [{ id: "shop", name: "Online shop", slug: "online-shop", myRole: "owner", createdAt: "2026-12-01T08:30:00Z" }] } },
  // KIN-271: "More" in the tab bar, and the settings hub
  {
    name: "menu-more",
    path: () => "/projects",
    tabBar: true,
    open: async (page) => {
      await page.locator(".tab-bar button").click();
      await page.locator(".nav-sheet").waitFor();
    },
  },
  // KIN-283: the command palette as it opens, and with something typed
  { name: "palette", path: () => "/projects", open: openPalette },
  {
    name: "palette-results",
    path: () => "/projects",
    open: async (page) => {
      await openPalette(page);
      await page.locator("dialog[open] input").fill("a");
    },
  },
  { name: "settings", path: () => "/settings" },
  // KIN-282: the guide to the first task, with its reminder in the menu: the first step, choosing a repository, waiting for
  // a machine, signing in to a CLI, the sample task, finished.
  { name: "setup-github", path: () => "/setup", answers: firstRun("github") },
  {
    name: "setup-project",
    path: () => "/setup",
    answers: firstRun("project"),
    open: async (page) => void (await page.locator(".setup-form select").first().selectOption("acme/online-shop")),
  },
  {
    name: "setup-branch",
    path: () => "/setup",
    answers: {
      ...firstRun("project", { hasRepository: true, repository: { projectId: "shop", fullName: "acme/online-shop", integrationBranch: "dev", ready: false } }),
      "/api/projects": [{ id: "shop", name: "Online shop", slug: "online-shop", myRole: "owner", createdAt: at }],
      "/api/projects/shop/integrations": { projectId: "shop", youtrackProject: "", repositories: [{ id: "r1", owner: "acme", name: "online-shop", fullName: "acme/online-shop", integrationBranch: "dev", protectedBranches: ["main", "master"], createdAt: at, updatedAt: at,
        github: { installed: true, defaultBranch: "main", protection: "protected", unprotected: [], branchMissing: true, branchError: "empty_repository", sync: { status: "ok", requestedAt: null, checkedAt: at } } }] },
    },
  },
  {
    name: "setup-machine",
    path: () => "/setup",
    answers: { ...firstRun("machine"), "/api/runners/enrollment-tokens": [] },
    write: newToken,
    open: async (page) => {
      await page.locator(".setup-panel .button.primary").click();
      await page.locator(".add-runner-token").waitFor();
    },
  },
  // KIN-571: the address card comes only while a check that is on does not pass.
  {
    name: "setup-machine-ipv4",
    path: () => "/setup?step=machine",
    answers: { ...firstRun("cli"), "/api/network/runner-checks": [{ runnerId: "box", ...measured, mode: "check", expectedIpv4: "198.51.100.1", state: "failed", code: "egress_ip_mismatch" }] },
  },
  {
    name: "setup-machine-ipv4-waiting",
    path: () => "/setup?step=machine",
    answers: { ...firstRun("cli"), "/api/network/runner-checks": [{ runnerId: "box", ...measured, mode: "check", expectedIpv4: "203.0.113.10", state: "unknown", code: "", routes: [], checkedAt: null }] },
  },
  { name: "setup-cli", path: () => "/setup", answers: firstRun("cli") },
  { name: "setup-task", path: () => "/setup", answers: firstRun("task") },
  { name: "setup-done", path: () => "/setup", answers: firstRun("task", { hasPullRequest: true }) },
  { name: "projects", path: () => "/projects" },
  { name: "project", path: (ids) => `/projects/${ids.project}` },
  // KIN-245: the kanban board (demo cards in every column, a WIP warning, a blocker)
  // KIN-582: the project's chat: empty (the demo as it is), with cards, busy, and without a network.
  { name: "orchestrator-chat", path: (ids) => `/projects/${ids.project}/chat` },
  { name: "orchestrator-chat-cards", path: (ids) => `/projects/${ids.project}/chat`, answer: projectChat() },
  {
    name: "orchestrator-chat-cards-top",
    path: (ids) => `/projects/${ids.project}/chat`,
    answer: projectChat(),
    open: async (page) => page.locator(".project-chat .message-list").evaluate((el) => el.scrollTo(0, 0)),
  },
  {
    name: "orchestrator-chat-pending",
    path: (ids) => `/projects/${ids.project}/chat`,
    answer: projectChat(),
    open: async (page) => page.locator(".project-chat .action-line").evaluate((el) => el.scrollIntoView({ block: "start" })),
  },
  {
    name: "orchestrator-chat-plan",
    path: (ids) => `/projects/${ids.project}/chat`,
    answer: projectChat(),
    open: async (page) => {
      const card = page.locator(".project-chat .action-card").last();
      await card.locator("summary").first().click();
      await card.evaluate((el) => el.scrollIntoView({ block: "start" }));
    },
  },
  { name: "orchestrator-chat-busy", path: (ids) => `/projects/${ids.project}/chat`, answer: projectChat("running"), busy: ".project-chat .message" },
  { name: "orchestrator-chat-waiting", path: (ids) => `/projects/${ids.project}/chat`, answer: projectChat("waiting"), busy: ".project-chat .message" },
  { name: "orchestrator-chat-offline", path: (ids) => `/projects/${ids.project}/chat`, answer: projectChat(), open: sendOffline },
  // Files in the chat: with sent messages, and one refused in the field.
  { name: "orchestrator-chat-files", path: (ids) => `/projects/${ids.project}/chat`, answer: projectChatFiles(), open: pickLargeFile },
  { name: "board", path: (ids) => `/projects/${ids.project}/board` },
  { name: "board-empty", path: (ids) => `/projects/${ids.project}/board`, answer: emptyBoard },
  { name: "board-long", path: (ids) => `/projects/${ids.project}/board`, answer: longBoard },
  { name: "board-waits", path: (ids) => `/projects/${ids.project}/board`, answer: waitsBoard },
  {
    name: "board-menu",
    path: (ids) => `/projects/${ids.project}/board`,
    menu: true,
    open: async (page) => {
      await page.locator(".board-card .menu-wrap button").filter({ visible: true }).first().click();
      await page.getByRole("menu").waitFor();
    },
  },
  // KIN-246: the card page — a card with a story (previous run, comments, a file) and one blocked by an open card
  { name: "issue", path: () => "/issues/PAY-5" },
  { name: "issue-blocked", path: () => "/issues/PAY-4" },
  { name: "board-archive", path: (ids) => `/projects/${ids.project}/board?archive=1`, answer: archive },
  { name: "youtrack-board", path: (ids) => `/projects/${ids.project}/board`, answer: youtrack() },
  { name: "youtrack-board-closed", path: (ids) => `/projects/${ids.project}/board`, answer: youtrack({ access: "owner", problem: "unauthorized" }) },
  { name: "youtrack-list", path: (ids) => `/projects/${ids.project}/board?view=list`, answer: youtrack() },
  { name: "youtrack-issue", path: (ids) => `/projects/${ids.project}/youtrack/PAY-61`, answer: youtrack() },
  {
    name: "youtrack-run",
    path: (ids) => `/projects/${ids.project}/youtrack/PAY-61`,
    answer: youtrack(),
    open: async (page) => {
      await openDialog(page, ".issue-agent .button.primary");
      await page.getByRole("dialog").getByRole("radio").nth(1).check();
    },
  },
  { name: "issue-archive", path: () => "/issues/PAY-5", answer: archive },
  // KIN-291: how far the project's agents go without asking; one repository differs and requires CI (KIN-436).
  {
    name: "project-autonomy",
    path: (ids) => `/projects/${ids.project}/autonomy`,
    answer: {
      path: /^\/api\/projects\/[^/]+\/autonomy$/,
      json: async () => {
        const dev = { start: true, merge: true, requireCi: false, releasePr: true, preset: "main", level: "full", setBy: "demo", setAt: at };
        const lab = { ...dev, merge: false, releasePr: false, requireCi: true, preset: "custom", level: "review" };
        return { project: dev, pause: null, exposures: [], canEdit: true,
          repositories: [{ repository: "acme/payments", own: null, inForce: dev }, { repository: "acme/payments-lab", own: lab, inForce: lab }] };
      },
    },
  },
  // KIN-315: the choice of the project's autonomy, and the risk policy as it is read.
  {
    name: "project-autonomy-change",
    path: (ids) => `/projects/${ids.project}/autonomy`,
    open: async (page) => {
      await page.locator(".autonomy > .section-head button").click();
      await page.getByRole("dialog").getByRole("radio").nth(1).check();
    },
  },
  // KIN-479: full autonomy of the AI CLI checked, with what it means under the box.
  {
    name: "project-autonomy-bypass",
    path: (ids) => `/projects/${ids.project}/autonomy`,
    open: async (page) => {
      await page.locator(".autonomy > .section-head button").click();
      await page.getByRole("dialog").locator(".disclosure > summary").click();
      const box = page.getByRole("dialog").getByRole("checkbox", { name: /No permission prompts|Без запросов разрешений/ });
      await box.click();
      // The end of what the mode means, so the warning above it is in view too.
      await page.getByRole("dialog").locator(".autonomy-bypass-means li").last().scrollIntoViewIfNeeded();
    },
  },
  // KIN-482: when the agent asks to decide, the agent's recommended option is taken; what still waits is said under it.
  {
    name: "project-autonomy-decide",
    path: (ids) => `/projects/${ids.project}/autonomy`,
    open: async (page) => {
      await page.locator(".autonomy > .section-head button").click();
      await page.getByRole("dialog").locator(".disclosure > summary").click();
      const take = page.getByRole("dialog").getByRole("radio", { name: /recommends|советует агент/ });
      await take.click();
      await take.scrollIntoViewIfNeeded();
    },
  },
  { name: "project-risk-policy", path: (ids) => `/projects/${ids.project}/risk-policy` },
  // KIN-570: one switch per category.
  {
    name: "project-risk-policy-change",
    path: (ids) => `/projects/${ids.project}/risk-policy`,
    open: async (page) => {
      await page.getByRole("region").filter({ has: page.locator(".policy-rules") }).locator(".section-head button").click();
      await page.getByRole("dialog").getByRole("checkbox").first().waitFor();
    },
  },
  // KIN-570, KIN-593: categories without paths never match, so they are not waiting until they get paths again: here one
  // with the recommended ones, one with its own (unfolded), two without.
  {
    name: "project-risk-policy-unset",
    path: (ids) => `/projects/${ids.project}/risk-policy`,
    answer: {
      path: /^\/api\/projects\/[^/]+\/risk-policy$/,
      json: async () => ({ custom: true, rules: [
        { category: "paths", risk: "L2", patterns: [] },
        { category: "migrations", risk: "L2", patterns: ["**/migrations/**"] },
        { category: "security", risk: "L0", patterns: [] },
        { category: "db_schema", risk: "L0", patterns: ["**/schema.*"] },
      ], defaults: [
        { category: "paths", risk: "L2", patterns: ["deploy/**"] },
        { category: "migrations", risk: "L2", patterns: ["**/migrations/**"] },
        { category: "security", risk: "L3", patterns: ["**/auth/**"] },
        { category: "db_schema", risk: "L2", patterns: ["**/schema.*", "**/schema/**"] },
      ], version: "v1", maxPatterns: 32, defaultsVersion: "d1" }),
    },
    open: async (page) => {
      await page.getByRole("region").filter({ has: page.locator(".policy-rules") }).locator(".section-head button").click();
      await page.getByRole("dialog").getByRole("checkbox").first().waitFor();
      await page.getByRole("dialog").locator(".disclosure > summary").last().click();
      await page.getByRole("dialog").getByRole("textbox").last().scrollIntoViewIfNeeded();
    },
  },
  // KIN-593: stored paths that do not work as written, as they are read and in the dialog.
  { name: "project-risk-policy-suspect", path: (ids) => `/projects/${ids.project}/risk-policy`, answer: suspectPaths },
  {
    name: "project-risk-policy-suspect-change",
    path: (ids) => `/projects/${ids.project}/risk-policy`,
    answer: suspectPaths,
    open: async (page) => {
      await page.getByRole("region").filter({ has: page.locator(".policy-rules") }).locator(".section-head button").click();
      await page.getByRole("dialog").getByRole("checkbox").first().waitFor();
      await page.getByRole("dialog").getByRole("group").first().evaluate((e) => e.scrollIntoView());
    },
  },
  // KIN-597: what a return to the default rules changes, asked before it happens.
  {
    name: "project-risk-policy-reset",
    path: (ids) => `/projects/${ids.project}/risk-policy`,
    answer: {
      path: /^\/api\/projects\/[^/]+\/risk-policy$/,
      json: async () => ({ custom: true, rules: [
        { category: "paths", risk: "L2", patterns: ["billing/**", "deploy/**"] },
        { category: "migrations", risk: "L0", patterns: ["**/migrations/**"] },
        { category: "security", risk: "L2", patterns: ["**/auth/**", "internal/crypto"] },
        { category: "db_schema", risk: "L2", patterns: ["**/schema.*"] },
      ], defaults: [
        { category: "paths", risk: "L2", patterns: [".github/workflows/**", "**/Dockerfile", "deploy/**", "**/*.tf"] },
        { category: "migrations", risk: "L2", patterns: ["**/migrations/**", "**/*.sql"] },
        { category: "security", risk: "L3", patterns: ["**/auth/**", "**/crypto/**", "**/secrets/**"] },
        { category: "db_schema", risk: "L2", patterns: ["**/schema.*"] },
      ], version: "v1", maxPatterns: 32, defaultsVersion: "d1" }),
    },
    open: async (page) => {
      await page.getByRole("region").filter({ has: page.locator(".policy-rules") }).locator(".section-head button").click();
      await page.getByRole("dialog").locator(".dialog-actions button").first().click();
      await page.getByRole("alertdialog").waitFor();
    },
  },
  // KIN-248: the project's Tracker tab — the source of tasks, the columns editor, the state map.
  // KIN-284: lists with buttons in their rows.
  { name: "project-members", path: (ids) => `/projects/${ids.project}/members` },
  { name: "project-repositories", path: (ids) => `/projects/${ids.project}/repositories` },
  { name: "project-repositories-many", path: (ids) => `/projects/${ids.project}/repositories`, answer: twentyRepositories },
  {
    name: "project-repositories-add",
    path: (ids) => `/projects/${ids.project}/repositories`,
    answer: twentyRepositories,
    answers: { "/api/github/repositories": { repositories: ["contracts", "gateway", "loyalty", "mailer", "orders", "reports", "search", "site", "stock", "web"].map((n, id) => ({ id, fullName: `acme/${n}`, private: true, archived: false, syncedAt: at })) } },
    open: async (page) => {
      await page.getByRole("region").filter({ has: page.locator(".repo-tools") }).locator(".section-head button").first().click();
      for (const n of ["loyalty", "mailer"]) await page.getByRole("dialog").getByRole("checkbox", { name: `acme/${n}` }).check();
    },
  },
  {
    name: "project-youtrack-link",
    path: (ids) => `/projects/${ids.project}/tracker`,
    answer: { path: /^\/api\/projects\/[^/]+\/youtrack$/, json: async () => ({ connected: true, binding: null, status: "ok", lastPolledAt: null, recent: [] }) },
    answers: { "/api/integrations/youtrack/projects": youtrackProjects },
    write: { method: "POST", path: "/api/integrations/youtrack/projects/refresh", status: 202, json: youtrackProjects },
    open: async (page) => {
      await page.locator("#youtrack .system-row button").first().click();
      await page.locator("dialog .choice-list-items [role=radio], dialog .choice-list-items [role=checkbox]").first().check();
    },
  },
  { name: "project-tracker", path: (ids) => `/projects/${ids.project}/tracker` },
  {
    name: "project-tracker-board",
    path: (ids) => `/projects/${ids.project}/tracker`,
    open: async (page) => {
      await page.locator(".tracker-board > summary").click();
      await page.locator(".tracker-column summary").nth(2).click();
    },
  },
  // KIN-589: everything about the project's YouTrack on one tab, in the order it is set up.
  {
    name: "project-tracker-youtrack",
    path: (ids) => `/projects/${ids.project}/tracker#youtrack`,
    answer: linkedYouTrack,
  },
  {
    name: "project-tracker-import",
    path: (ids) => `/projects/${ids.project}/tracker`,
    answer: importPreview(async (get) => ((await get("/api/projects")) as { id: string; name: string }[]).find((p) => p.name === "Acme Payments")!.id),
  },
  { name: "tasks", path: () => "/tasks" },
  // KIN-369: the one form of a new task and a new card, filled in, with a file that is too large.
  { name: "task-new", path: () => "/tasks?new=1", open: fillRequest },
  {
    name: "card-new",
    path: (ids) => `/projects/${ids.project}/board`,
    open: async (page) => {
      await page.locator(".board-add").last().click();
      await page.getByRole("dialog").locator(".attachment-button").waitFor();
      await page.mouse.move(0, 0);
    },
  },
  { name: "task-chat", path: (ids) => `/tasks/${ids.chatTask}` },
  // KIN-435: the task's one chat as a phone's screen (beside the task elsewhere): empty, with a question of the agent, while
  // the agent works, with a merge that waits.
  { name: "talk-empty", path: (ids) => `/tasks/${ids.doneTask}/talk`, tabBar: true, answer: untalked },
  { name: "talk-question", path: (ids) => `/tasks/${ids.chatTask}/talk`, tabBar: true, answer: plannerAsks },
  { name: "talk-running", path: (ids) => `/tasks/${ids.runningTask}/talk`, tabBar: true, busy: ".message" },
  // KIN-422: what a message is, chosen: a question, an interrupt with its confirmation, a mode that is closed; a question
  // asked during the run, waiting and answered.
  { name: "talk-mode-plan", path: (ids) => `/tasks/${ids.chatTask}/talk` },
  { name: "talk-mode-ask", path: (ids) => `/tasks/${ids.runningTask}/talk`, busy: ".message", open: chooseMode(0) },
  { name: "talk-mode-interrupt", path: (ids) => `/tasks/${ids.runningTask}/talk`, busy: ".message", open: chooseMode(2) },
  {
    name: "talk-interrupt-confirm", path: (ids) => `/tasks/${ids.runningTask}/talk`, busy: ".message",
    open: async (page) => {
      await chooseMode(2)(page);
      await page.locator(".task-feed .composer textarea").fill("Остановись: сначала проверь сумму на сервере.");
      await page.locator(".task-feed .composer-send").click();
      await page.getByRole("alertdialog").waitFor();
    },
  },
  { name: "talk-mode-closed", path: (ids) => `/tasks/${ids.blockedTask}/talk`, open: chooseMode(2) },
  { name: "talk-asked", path: (ids) => `/tasks/${ids.runningTask}/talk`, busy: ".message", answer: askedDuringTheRun(false) },
  { name: "talk-asked-answer", path: (ids) => `/tasks/${ids.runningTask}/talk`, busy: ".message", answer: askedDuringTheRun(true) },
  { name: "talk-merge", path: (ids) => `/tasks/${ids.mergeTask}/talk`, tabBar: true },
  { name: "talk-merge-refused", path: (ids) => `/tasks/${ids.blockedTask}/talk`, tabBar: true, answer: refusedMerge },
  // KIN-581: no network: the notice, a message that waits in the chat, and one that did not go by itself because the chat
  // went on meanwhile.
  { name: "talk-offline", path: (ids) => `/tasks/${ids.chatTask}/talk`, open: sendOffline },
  {
    name: "talk-unsent", path: (ids) => `/tasks/${ids.chatTask}/talk`,
    open: async (page) => {
      await sendOffline(page);
      await page.unroute("**/api/**", noNetwork);
      await page.route(/\/api\/tasks\/[^/]+\/discussion$/, async (route) => {
        const res = await route.fetch();
        const th = (await res.json()) as { messages: { id: string }[] };
        await route.fulfill({ response: res, json: { ...th, messages: [...th.messages, { ...th.messages.at(-1), id: "later" }] } });
      });
      await page.evaluate(() => window.dispatchEvent(new Event("online")));
      await page.locator(".unsent .button").nth(1).waitFor();
    },
  },
  // KIN-579: beside a task the manager switches the right panel to the project's chat (a phone has no right panel); with
  // the planner's question open it is counted on "This task".
  { name: "task-project-chat", path: (ids) => `/tasks/${ids.chatTask}`, open: openProjectSide },
  { name: "task-project-chat-decision", path: (ids) => `/tasks/${ids.chatTask}`, answer: plannerAsks, open: openProjectSide },
  // KIN-567: the left panel's second view, with the open task selected in the tree (a phone has no left panel).
  {
    name: "workbench-projects", path: (ids) => `/tasks/${ids.chatTask}`,
    open: async (page) => {
      if (page.viewportSize()!.width < 1024) return;
      await page.locator(".wb-views label").nth(1).click();
      await page.locator("#wb-left [role=tree]").waitFor();
    },
  },
  // KIN-569: the planner asks: the card above the tabs, a line in the chat; and the page when the requests cannot be read.
  { name: "task-decision", path: (ids) => `/tasks/${ids.chatTask}`, answer: plannerAsks },
  // KIN-569: the same question while the task stands on it (the decision blocker of KIN-568).
  { name: "task-decision-blocked", path: (ids) => `/tasks/${ids.blockedTask}`, answer: blockedOnQuestion },
  { name: "task-decision-failed", path: (ids) => `/tasks/${ids.chatTask}`, fail: /^\/api\/tasks\/[^/]+\/decisions$/ },
  // KIN-563: the task page while the agent works, and after it is done.
  // The talk's streaming message is busy by design while the agent works.
  { name: "task-running", path: (ids) => `/tasks/${ids.runningTask}`, busy: ".message" },
  { name: "task-done", path: (ids) => `/tasks/${ids.doneTask}` },
  // KIN-583: the merge that waits, decided on the task page; and a task the agent could not finish.
  { name: "task-merge", path: (ids) => `/tasks/${ids.mergeTask}` },
  { name: "task-failed", path: (ids) => `/tasks/${ids.blockedTask}`, answer: failedTask },
  { name: "task-merge-refused", path: (ids) => `/tasks/${ids.blockedTask}`, answer: refusedMerge },
  // KIN-277: a task that stopped on CI, its steps with an attempt opened, and the request to run a plan.
  { name: "task-blocked", path: (ids) => `/tasks/${ids.blockedTask}` },
  {
    name: "task-steps",
    path: (ids) => `/tasks/${ids.blockedTask}?tab=steps`,
    open: async (page) => {
      // KIN-563: a step that is done keeps its attempts folded under "how it was done".
      const how = page.locator(".feed-how").first();
      if (!(await how.evaluate((el) => (el as HTMLDetailsElement).open))) await how.locator(":scope > summary").click();
      await page.locator(".attempt-list summary").first().click();
      await page.locator(".attempt-body .attempt-workspace, .attempt-body .attempt-log").first().waitFor();
      await page.evaluate(() => window.scrollTo(0, 0)); // the sticky header and menu stand at the top of the picture
      await page.mouse.move(0, 0);
    },
  },
  // KIN-406: the readable plan: summary, risk, steps in order with their files and tools, the impact.
  // KIN-487: the agent's tracker actions: refused with its reason, waiting for a merge, applied with a comment.
  {
    name: "task-tracker-actions",
    path: (ids) => `/tasks/${ids.blockedTask}`,
    answer: {
      path: /^\/api\/tasks\/[^/]+\/tracker-actions$/,
      json: async () => {
        const sha = "3f9a1c07d2b84e6a5c0d91b7e4a28f6153cde7b0";
        const when = "2026-12-17T09:40:00Z";
        return {
          actions: [
            { kind: "close", issue: "KIN-412", commit: sha, commitUrl: `https://github.com/acme/billing/commit/${sha}`, status: "rejected", reason: "commit_not_referencing_issue", createdAt: when, updatedAt: when },
            { kind: "stage", issue: "KIN-413", stage: "In Review", commit: sha, commitUrl: `https://github.com/acme/billing/commit/${sha}`, status: "pending", reason: "awaiting_merge", createdAt: when, updatedAt: when },
            { kind: "comment", issue: "KIN-414", text: "Invoice export now streams rows; see the commit for the benchmark.", status: "applied", createdAt: when, updatedAt: when },
          ],
        };
      },
    },
  },
  { name: "task-plan", path: (ids) => `/tasks/${ids.blockedTask}?tab=plan` },
  // KIN-410: the plan revision page: its steps as the plan view (the same plan, one Markdown renderer).
  { name: "task-revision", path: (ids) => `/tasks/${ids.blockedTask}/plan/revisions/1` },
  // KIN-371: an attempt that runs now, and what its agent thinks (the demo's agents do not think).
  {
    name: "task-thinking",
    busy: ".message",
    path: (ids) => `/tasks/${ids.blockedTask}?tab=steps`,
    answer: {
      path: /^\/api\/tasks\/[^/]+(\/steps\/[^/]+\/attempts\/\d+\/thinking)?$/,
      json: async (get, path) => {
        if (path.endsWith("/thinking")) {
          return { state: "text", from: 0, next: thoughts.length, active: true, text: thoughts };
        }
        const d = (await get(path)) as { execution: { steps: { attempts: object[] }[] } };
        const step = d.execution.steps[0]!;
        step.attempts = [{ ...step.attempts[0], state: "RUNNING", agent: "claude", finishedAt: null, workEndedAt: null, workStatus: "none" }];
        return d;
      },
    },
    open: async (page) => {
      await page.locator(".attempt-list summary").first().click();
      // KIN-499: the thinking is an ActivityFold now (a button, not a <summary>); open it only if it is shut.
      const head = page.locator(".attempt-list .thinking .activity-fold-head");
      if ((await head.getAttribute("aria-expanded")) !== "true") await head.click();
      await page.locator(".attempt-list .thinking-text").waitFor();
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.mouse.move(0, 0);
    },
  },
  { name: "approval", path: (ids) => `/approvals/${ids.approval}` },
  // KIN-370: the other requests: a long plan that changed since the last look, files beyond the plan, the merge.
  { name: "approval-revision", path: (ids) => `/approvals/${ids.approval}`, answer: secondRevision },
  { name: "approval-scope", path: (ids) => `/approvals/${ids.approval}`, answer: beyondThePlan },
  { name: "approval-merge", path: (ids) => `/approvals/${ids.mergeApproval}` },
  // KIN-274: "Waiting for you": everything at once, then its filters (blockers, approvals, alerts).
  { name: "inbox", path: () => "/inbox" },
  // KIN-247: who and where blocks which task; the agents' queue in start order and per runner.
  { name: "blockers", path: () => "/blockers" },
  // KIN-568: an agent's question among what waits: the page, the Owner's inbox and the panel's "Waiting for you".
  { name: "blockers-decision", path: () => "/blockers", answer: asks },
  { name: "inbox-decision", path: () => "/inbox", answer: asks },
  { name: "overview-decision", path: () => overview, answer: asks },
  { name: "queues", path: () => "/queues" },
  { name: "queues-runners", path: () => "/queues?view=runners" },
  { name: "approvals", path: () => "/approvals" },
  { name: "alerts", path: () => "/alerts" },
  // KIN-275: one list and one page for what used to be a server and a runner.
  { name: "machines", path: () => "/machines" },
  // KIN-266: the Add runner dialog with the install command of a release behind a public HTTPS address.
  {
    name: "runner-add",
    path: () => "/machines",
    write: newToken,
    open: async (page) => {
      await page.locator(".page-head .button.primary").click();
      await page.locator(".add-runner-token").waitFor();
    },
  },
  { name: "machine", path: (ids) => `/machines/${ids.runner}` },
  // Online and approved, the IPv4 check off and no CLI signed in: only the CLI step is left.
  {
    name: "machine-setup",
    path: (ids) => `/machines/${ids.runner}`,
    answer: {
      path: /^\/api\/(network\/runner-checks|runners\/[^/]+)$/,
      json: async (get, path) => {
        const now = await get(path);
        if (!Array.isArray(now)) {
          const r = now as { clis?: object[] };
          return { ...r, clis: r.clis?.map((c) => ({ ...c, installed: false, version: "", login: "unknown", signIn: null, installable: true, install: { exact: true, command: "ai-runner cli-install" } })) };
        }
        return now.map((c: object) => ({
          ...c, mode: "undecided", decidedAt: null, supported: true, strict: false, expectedIpv4: "", expectedIpv6: "", state: "unknown", code: "",
          routes: [{ clis: ["claude", "codex"], ipv4: "203.0.113.10", ipv6: "", ipv6Open: false, confirmIpv6: "", code: "", verdict: "" }], checkedAt: "2026-12-01T08:59:00Z",
        }));
      },
    },
  },
  // KIN-571: the check is optional. Off: what it is for and a button; on and failing: the step and the card on the first tab.
  { name: "machine-ipv4-off", path: (ids) => `/machines/${ids.runner}?tab=access`, answer: ipv4Check({ mode: "undecided", expectedIpv4: "", state: "unknown", code: "" }) },
  { name: "machine-ipv4-failed", path: (ids) => `/machines/${ids.runner}`, answer: ipv4Check({ mode: "check", expectedIpv4: "198.51.100.1", state: "failed", code: "egress_ip_mismatch" }) },
  { name: "machine-ipv4-waiting", path: (ids) => `/machines/${ids.runner}`, answer: ipv4Check({ mode: "check", expectedIpv4: "203.0.113.10", state: "unknown", code: "", routes: [], checkedAt: null }) },
  // Waits for approval: the server sends no IPv4 check for it, and the list has no such step.
  {
    name: "machine-pending",
    path: (ids) => `/machines/${ids.runner}`,
    answer: {
      path: /^\/api\/(network\/runner-checks|runners\/[^/]+)$/,
      json: async (get, path) => {
        const now = await get(path);
        return Array.isArray(now) ? [] : { ...(now as object), status: "pending", availability: "never_connected", approvedAt: null, projects: [] };
      },
    },
  },
  { name: "machine-work", path: (ids) => `/machines/${ids.runner}?tab=work` },
  { name: "machine-github", path: (ids) => `/machines/${ids.runner}?tab=github` },
  { name: "machine-limits", path: (ids) => `/machines/${ids.runner}?tab=limits` },
  { name: "machine-storage", path: (ids) => `/machines/${ids.runner}?tab=storage` },
  { name: "machine-access", path: (ids) => `/machines/${ids.runner}?tab=access` },
  // KIN-218: the SSH wizard's first step.
  { name: "server-add", path: () => "/machines/add" },
  // KIN-317: an existing runner is about to get access to Docker, which needs a consent of its own
  {
    name: "server-add-plan",
    path: () => "/machines/add?job=j1",
    answers: {
      "/api/provisioning/jobs/j1": {
        id: "j1", host: "203.0.113.10", port: 22, user: "root", auth: "key", privilege: "root", status: "awaiting_confirmation", log: [], createdAt: at, updatedAt: at,
        preflight: {
          hostname: "ci-node-3", osId: "ubuntu", osVersion: "24.04", osName: "Ubuntu 24.04.1 LTS", kernel: "6.8.0", arch: "x86_64", cpuModel: "Intel Xeon", cpuCores: 4, cpuThreads: 8,
          memTotalKiB: 16777216, memAvailableKiB: 12582912, swapTotalKiB: 0, swapFreeKiB: 0, diskTotalKiB: 209715200, diskFreeKiB: 157286400, cpuBusyPercent: 3, diskBusyPercent: 1,
          load1: "0.10", load5: "0.20", load15: "0.15", networks: [], systemd: true, apt: true, dockerVersion: "27.5.1", composeVersion: "2.32.1", cgroupV2: true, containersRunning: 0,
          managedWorkloads: 0, agentInstalled: true, agentCiWorkloads: false, agentDockerAccess: false, agentEnrolled: true, agentState: "active", github: "yes", registry: "yes", missingTools: [],
        },
        plan: {
          steps: [
            { id: "packages", run: false, reason: "present", dangerous: false },
            { id: "docker", run: false, reason: "present", dangerous: false },
            { id: "runner", run: true, reason: "upgrade_merge", dangerous: false, dockerAccess: "added" },
            { id: "enroll", run: false, reason: "enrolled", dangerous: false },
          ],
          blockers: [],
        },
      },
    },
  },
  // KIN-164: the storage page (its grey hints on Telegram's dark theme failed AA).
  { name: "storage", path: () => "/infrastructure/storage" },
  // KIN-279: the settings pages: what is set on the page, the forms in dialogs; a machine's history opens under its row.
  {
    name: "storage-history",
    path: () => "/infrastructure/storage",
    open: async (page) => {
      await page.locator(".details-toggle, .data-list-toggle").nth(1).click();
      await page.locator(".volume-detail").first().waitFor();
      await page.mouse.move(0, 0);
    },
  },
  { name: "agents", path: () => "/agents" },
  { name: "agents-role", path: () => "/agents", open: (page) => openDialog(page, "main .data-table button, main .data-list button") },
  { name: "network", path: () => "/network", ...network },
  { name: "network-profile", path: () => "/network", ...network, open: (page) => openDialog(page, "main .row-actions button") },
  { name: "integrations", path: () => "/integrations", answers: connectedSystems },
  // KIN-589: new YouTrack settings were refused, the old ones work on; the form names the projects a change touches.
  { name: "integrations-youtrack-refused", path: () => "/integrations", answers: refusedYouTrack },
  { name: "integrations-youtrack-change", path: () => "/integrations", answers: refusedYouTrack, open: (page) => openDialog(page, "#youtrack-title .button:nth-of-type(2)") },
  { name: "integrations-github-connect", path: () => "/integrations", answers: { "/api/integrations": { youtrack: null, github: null }, ...manifest() }, open: (page) => openDialog(page, "#github-title .button.primary") },
  { name: "users", path: () => "/users" },
  { name: "users-invite", path: () => "/users", open: (page) => openDialog(page, ".page-head .button.primary") },
  // The connection to Telegram: on demand and direct, never checked; then through a proxy with a stored login, where the check failed.
  {
    name: "telegram-settings",
    path: () => "/settings/telegram",
    answers: {
      "/api/telegram/connection": { updateMode: "on_demand", proxyUrl: "", proxyCredentialsSet: false, updatedAt: null },
      "/api/telegram/connection-check": { check: null },
    },
  },
  {
    name: "telegram-settings-proxy",
    path: () => "/settings/telegram",
    answers: {
      "/api/telegram/connection": { updateMode: "always", proxyUrl: "socks5://proxy.example.com:1080", proxyCredentialsSet: true, updatedAt: "2026-11-30T18:00:00Z" },
      "/api/telegram/connection-check": { check: { id: "c1", state: "failed", reason: "proxy_auth_failed", requestedAt: "2026-12-01T08:40:00Z", finishedAt: "2026-12-01T08:40:02Z" } },
    },
  },
  { name: "maintenance", path: () => "/settings/maintenance" },
  // KIN-219: GitHub runners — the list and a runner the governor suspended (reason, recovery, decisions).
  { name: "github-runners", path: () => "/github-runners" },
  // KIN-589: the App lacks the permission to register runners.
  {
    name: "github-runners-no-right",
    path: () => "/github-runners",
    answers: { "/api/integrations": githubApp([{ account: "acme", url: "https://github.com/organizations/acme/settings/installations/7", suspended: false, missing: [], runners: false }]) },
  },
  // KIN-276: runners are selected (the bar with the bulk actions) and one of them is opened.
  {
    name: "github-runners-selected",
    path: () => "/github-runners",
    open: async (page) => {
      await page.locator(".gh-list :is(.cell-select, .data-list-row) [role=checkbox]").first().check();
      await page.locator(".details-toggle, .data-list-toggle").nth(3).click();
      await page.locator(".gh-bulkbar").waitFor();
    },
  },
  { name: "github-runner", path: () => "/github-runners/demoghbuild2aaae" },
  // KIN-588: the deploy form on build-01 as it opens, filled, with a plan that does not fit, with "Advanced" open on the
  // machine's Docker without the trust it needs, and the progress after a start (answered here: nothing is created).
  { name: "github-runners-deploy", path: (ids) => `/github-runners/new?server=${ids.runner}` },
  // KIN-621, KIN-631: accounts GitHub gives the App nothing of. A line under the picker leads to the note about them, which
  // stands after the start button, so the button is on the first screen (900 px).
  {
    name: "github-runners-deploy-accounts",
    path: (ids) => `/github-runners/new?server=${ids.runner}`,
    answer: {
      path: /^\/api\/github\/repositories$/,
      json: async (get) => ({
        ...((await get("/api/github/repositories?query=")) as object),
        installations: [{ account: "acme-labs", reason: "ip_allow_list" }, { account: "nimbus-data", reason: "suspended" }],
      }),
    },
  },
  { name: "github-runners-deploy-filled", path: (ids) => `/github-runners/new?server=${ids.runner}`, open: (page) => deployForm(page, 3) },
  { name: "github-runners-deploy-over", path: (ids) => `/github-runners/new?server=${ids.runner}`, open: (page) => deployForm(page, 16) },
  {
    name: "github-runners-deploy-refused",
    path: (ids) => `/github-runners/new?server=${ids.runner}`,
    open: async (page) => {
      await deployForm(page, 1);
      await page.locator(".gh-advanced > summary").click();
      await page.locator(".gh-advanced [role=radio][value=host-socket]").click();
      await page.locator(".gh-deploy-actions button[type=submit]").click();
      await page.locator(".gh-host-socket [aria-invalid=true]").waitFor();
    },
  },
  {
    name: "github-runners-deploy-progress",
    path: (ids) => `/github-runners/new?server=${ids.runner}`,
    open: async (page) => {
      await page.route("**/api/ghrunners", async (route) => {
        if (route.request().method() !== "POST") return route.fallback();
        await route.fulfill({ status: 201, json: { runners: [{ id: "demoghbuild2aaab" }, { id: "demoghbuild2aaac" }] } });
      });
      await deployForm(page, 2);
      await page.locator(".gh-deploy-actions button[type=submit]").click();
      await page.locator(".gh-progress-list li").first().waitFor();
    },
  },
  { name: "server-policy", path: (ids) => `/machines/${ids.runner}/policy` },
  // KIN-587: thresholds someone set before (the demo has the standard ones): "Advanced" open, then what it asks before
  // returning the standard ones, and a save that a stored value holds back.
  {
    name: "server-policy-advanced",
    path: (ids) => `/machines/${ids.runner}/policy`,
    answer: ownPolicy(),
    open: async (page) => {
      await page.locator(".gh-advanced-policy > summary").click();
      await page.locator(".gh-advanced-policy ul").waitFor();
    },
  },
  {
    name: "server-policy-restore",
    path: (ids) => `/machines/${ids.runner}/policy`,
    answer: ownPolicy(),
    open: async (page) => {
      await page.locator(".gh-advanced-policy > summary").click();
      await page.locator(".gh-advanced-policy button").click();
      await page.locator("dialog[open]").waitFor();
    },
  },
  {
    name: "server-policy-refused",
    path: (ids) => `/machines/${ids.runner}/policy`,
    answer: ownPolicy({ cpuBelowPercent: 90 }),
    open: async (page) => {
      await page.locator(".gh-policy input[type=number]").first().fill("6");
      await page.keyboard.press("Tab");
      await page.locator(".form-footer button[type=submit]").click();
      await page.locator(".gh-policy .form-alert").waitFor();
    },
  },
  // KIN-280: the GitHub App in one click — nothing connected, created but not installed, installed with a permission that
  // waits for approval — and a refused return from GitHub.
  { name: "integrations-github-new", path: () => "/integrations", answers: { "/api/integrations": { youtrack: null, github: null }, ...manifest() } },
  { name: "integrations-github-install", path: () => "/integrations", answers: { "/api/integrations": githubApp([]), ...manifest() } },
  {
    name: "integrations-github-installed",
    path: () => "/integrations",
    answers: {
      "/api/integrations": githubApp([
        { account: "acme", url: "https://github.com/organizations/acme/settings/installations/7", suspended: false, missing: [], runners: true },
        { account: "acme-labs", url: "https://github.com/organizations/acme-labs/settings/installations/8", suspended: false, missing: ["pull_requests"], runners: false },
      ]),
      ...manifest(),
    },
  },
  // KIN-613: a new App beside the one in use: refused, and waiting because repositories would lose access.
  { name: "integrations-github-key-refused", path: () => "/integrations", answers: newGitHubApp({ appId: 2104417, state: "refused", check: { status: "failed", code: "unauthorized", detail: "HTTP 401", requestedAt: at, checkedAt: at }, losing: [] }) },
  { name: "integrations-github-waiting", path: () => "/integrations", answers: newGitHubApp(waitingGitHubApp) },
  {
    name: "integrations-github-changed", path: () => "/integrations",
    answers: newGitHubApp({ ...waitingGitHubApp, changed: true, losing: waitingGitHubApp.losing.map((r) => ({ ...r, new: r.fullName === "acme/web" })) }),
  },
  { name: "integrations-github-use", path: () => "/integrations", answers: newGitHubApp(waitingGitHubApp), open: (page) => openDialog(page, ".github-candidate .form-actions .button:nth-of-type(2)") },
  { name: "integrations-github-refused", path: () => "/integrations/github/callback" },
  // KIN-284: the pages of the user menu, and an Owner's page opened by somebody else. The sign-ins are the suite's own.
  {
    name: "account-security",
    path: () => "/account/security",
    answers: {
      "/api/auth/sessions": {
        sessions: [
          { id: "s1", via: "password", browser: "Firefox", os: "Linux", network: "203.0.113.0/24", createdAt: "2026-12-01T07:30:00Z", lastSeenAt: "2026-12-01T09:00:00Z", current: true },
          { id: "s2", via: "telegram", browser: "Safari", os: "iOS", network: "198.51.100.0/24", createdAt: "2026-11-30T18:05:00Z", lastSeenAt: "2026-11-30T19:40:00Z", current: false },
        ],
      },
    },
  },
  // KIN-442/KIN-456: the shell's step-up prompt for signing out another session. A browser offers the passkey first; the
  // Mini App never offers it (its webviews refuse our RP ID) and leads with the Telegram confirmation, then the password.
  {
    name: "step-up-prompt",
    path: () => "/account/security",
    answers: {
      "/api/auth/sessions": {
        sessions: [
          { id: "s1", via: "password", browser: "Firefox", os: "Linux", network: "203.0.113.0/24", createdAt: "2026-12-01T07:30:00Z", lastSeenAt: "2026-12-01T09:00:00Z", current: true },
          { id: "s2", via: "telegram", browser: "Safari", os: "iOS", network: "198.51.100.0/24", createdAt: "2026-11-30T18:05:00Z", lastSeenAt: "2026-11-30T19:40:00Z", current: false },
        ],
      },
    },
    write: {
      method: "DELETE",
      path: "/api/auth/sessions/s2",
      status: 403,
      json: { error: "step_up_required", message: "confirm this action first", scope: "sessions:revoke", tier: "dangerous", family: "sessions", methods: ["passkey", "password", "telegram"] },
    },
    expectRefusal: true,
    webauthn: true,
    open: async (page) => {
      await openDialog(page, ".session-actions .button.danger");
      await page.locator("dialog[open] .button.danger").click();
      await page.locator("dialog[open] #step-up-password").waitFor();
    },
  },
  { name: "account-notifications", path: () => "/account/notifications" },
  // KIN-645: MCP access — no tokens, a list of them, and a new token with its ready commands (the longest text first).
  { name: "account-mcp", path: () => "/account/mcp", answers: { "/api/mcp/tokens": { serverUrl: mcpServerUrl, tokens: [] } } },
  { name: "account-mcp-tokens", path: () => "/account/mcp", answers: { "/api/mcp/tokens": { serverUrl: mcpServerUrl, tokens: mcpTokens } } },
  {
    name: "account-mcp-connect",
    path: () => "/account/mcp",
    answers: { "/api/mcp/tokens": { serverUrl: mcpServerUrl, tokens: mcpTokens } },
    write: { method: "POST", path: "/api/mcp/tokens", status: 201, json: { token: mcpTokens[0], value: `kmcp_${"Ab3-_".repeat(8)}xyz`, serverUrl: mcpServerUrl } },
    open: async (page) => {
      await page.locator(".mcp-create button[type=submit]").click();
      await page.locator(".mcp-connect .code-block").first().waitFor();
    },
  },
  {
    name: "owner-only",
    path: () => "/machines",
    answers: { "/api/auth/session": { authenticated: true, user: { id: "u2", login: "olga", role: "user", mustChangePassword: false } } },
  },
  // KIN-187: the shared error state of a detail page and of an Overview section, and the auth/system screens.
  { name: "state-error-runner", path: (ids) => `/machines/${ids.runner}`, fail: /^\/api\/runners\/[^/]+$/ },
  { name: "state-error-overview", path: () => overview, fail: /^\/api\/overview$/ },
  { name: "login-telegram-failed", path: () => "/login/telegram", signedOut: true, noMiniApp: true },
  { name: "recover-invalid", path: () => "/recover", signedOut: true, noMiniApp: true },
  { name: "not-found", path: () => "/no-such-page" },
  // KIN-333, KIN-339: every component of web/src/ui in every state; `make gallery` shows the same pages.
  { name: "gallery-navigation", path: () => "/gallery/gallery.html?layer=navigation", gallery: true, signedOut: true },
  { name: "gallery", path: () => "/gallery/gallery.html", gallery: true, signedOut: true },
  { name: "gallery-icons", path: () => "/gallery/gallery.html?layer=icons", gallery: true, signedOut: true },
  { name: "gallery-molecules", path: () => "/gallery/gallery.html?layer=molecules", gallery: true, signedOut: true },
  { name: "gallery-organisms", path: () => "/gallery/gallery.html?layer=organisms", gallery: true, signedOut: true },
  // KIN-268: the log on one page width, an event's facts open under its row. The newest events only: the suite's own
  // sign-ins are not part of the seed, and a full page of 50 cards is 14 000 px tall on a phone.
  {
    name: "audit",
    path: () => "/audit",
    answer: {
      path: /^\/api\/audit$/,
      json: async (get) => {
        const page = (await get("/api/audit")) as { events: { kind: string }[] };
        return { ...page, events: page.events.filter((e) => !e.kind.startsWith("auth.")).slice(0, 8) };
      },
    },
    open: async (page) => {
      await page.locator(".details-toggle, .data-list-toggle").nth(1).click();
      await page.mouse.move(0, 0);
    },
  },
  // KIN-199: a fixed start before the seed, so the heading and the listed objects never move with the wall clock.
  { name: "security-review", path: () => "/audit/review?window=custom&since=2026-11-01T00:00:00.000Z" },
];
