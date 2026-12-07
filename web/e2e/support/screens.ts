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
}

export const screens: Screen[] = [
  { name: "login", path: () => "/", signedOut: true, noMiniApp: true },
  { name: "setup-wizard", path: () => "/", signedOut: true, setupRequired: true, noMiniApp: true },
  { name: "overview", path: () => "/" },
  { name: "projects", path: () => "/projects" },
  { name: "project", path: (ids) => `/projects/${ids.project}` },
  { name: "tasks", path: () => "/tasks" },
  { name: "task-chat", path: (ids) => `/tasks/${ids.chatTask}` },
  { name: "approvals", path: () => "/approvals" },
  { name: "alerts", path: () => "/alerts" },
  { name: "runners", path: () => "/runners" },
  { name: "runner", path: (ids) => `/runners/${ids.runner}` },
  // KIN-164: the storage page (its grey hints on Telegram's dark theme failed AA).
  { name: "storage", path: () => "/infrastructure/storage" },
];
