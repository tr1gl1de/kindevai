import type { Ids } from "./demo";

// KIN-155: the key screens. Add a screen here and run `make test-visual-update` (see .claude/rules/testing.md).
export interface Screen {
  name: string;
  path: (ids: Ids) => string;
  /** Signed out (login) instead of the demo Owner's session. */
  signedOut?: boolean;
  /** The first-run setup wizard: /api/setup/status answers setupRequired (the demo is already set up). */
  setupRequired?: boolean;
  /** Not part of the Telegram Mini App (it signs in with Telegram and has no setup). */
  noMiniApp?: boolean;
  /** KIN-187: API paths (pathname, matched in full) the suite answers with HTTP 500, to show the page's error state. */
  fail?: RegExp;
  /** KIN-280: GET answers by pathname in place of the demo's own, for a state the demo does not have. */
  answers?: Record<string, unknown>;
}

const at = "2026-12-01T08:30:00Z";
const githubApp = (installations: unknown[]) => ({
  youtrack: null,
  github: { appId: 2104417, slug: "kindevai-4f2k9q", privateKey: { set: true, updatedAt: at }, webhookSecret: { set: true, updatedAt: at },
    updatedAt: at, check: { status: "ok", detail: "kindevai-4f2k9q", requestedAt: at, checkedAt: at }, lastDeliveryAt: null, installations },
});
const manifest = (flow: unknown = null) => ({ "/api/integrations/github/manifest": { available: true, webhook: true, flow } });

export const screens: Screen[] = [
  { name: "login", path: () => "/", signedOut: true, noMiniApp: true },
  { name: "setup-wizard", path: () => "/", signedOut: true, setupRequired: true, noMiniApp: true },
  { name: "overview", path: () => "/" },
  { name: "projects", path: () => "/projects" },
  { name: "project", path: (ids) => `/projects/${ids.project}` },
  // KIN-245: the kanban board (demo cards in every column, a WIP warning, a blocker)
  { name: "board", path: (ids) => `/projects/${ids.project}/board` },
  // KIN-248: the project's Tracker tab — the source of tasks, the columns editor, the state map.
  { name: "project-tracker", path: (ids) => `/projects/${ids.project}/tracker` },
  { name: "tasks", path: () => "/tasks" },
  { name: "task-chat", path: (ids) => `/tasks/${ids.chatTask}` },
  { name: "approvals", path: () => "/approvals" },
  { name: "alerts", path: () => "/alerts" },
  { name: "runners", path: () => "/runners" },
  { name: "runner", path: (ids) => `/runners/${ids.runner}` },
  // KIN-218: the Servers section (live metrics from the demo's own runner.metrics) and the SSH wizard's first step.
  { name: "servers", path: () => "/servers" },
  { name: "server", path: (ids) => `/servers/${ids.runner}` },
  { name: "server-add", path: () => "/servers/add" },
  // KIN-164: the storage page (its grey hints on Telegram's dark theme failed AA).
  { name: "storage", path: () => "/infrastructure/storage" },
  // KIN-219: GitHub runners — the list and a runner the governor suspended (reason, recovery, decisions).
  { name: "github-runners", path: () => "/github-runners" },
  { name: "github-runner", path: () => "/github-runners/demoghbuild2aaae" },
  // KIN-220: the deploy wizard's first step on build-01 (size, load, allocation, budget) and its policy editor.
  { name: "github-runners-deploy", path: (ids) => `/github-runners/new?server=${ids.runner}` },
  { name: "server-policy", path: (ids) => `/servers/${ids.runner}/policy` },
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
  { name: "integrations-github-refused", path: () => "/integrations/github/callback" },
  // KIN-187: the shared error state of a detail page and of an Overview section, and the auth/system screens.
  { name: "state-error-runner", path: (ids) => `/runners/${ids.runner}`, fail: /^\/api\/runners\/[^/]+$/ },
  { name: "state-error-overview", path: () => "/", fail: /^\/api\/overview$/ },
  { name: "login-telegram-failed", path: () => "/login/telegram", signedOut: true, noMiniApp: true },
  { name: "recover-invalid", path: () => "/recover", signedOut: true, noMiniApp: true },
  { name: "not-found", path: () => "/no-such-page" },
  // KIN-199: a fixed start before the seed, so the heading and the listed objects never move with the wall clock.
  { name: "security-review", path: () => "/audit/review?window=custom&since=2026-11-01T00:00:00.000Z" },
];
