/**
 * KIN-174: the catalogue keys a first visit needs (app shell, sign-in, Mini App sign-in, Overview, context panel and
 * the error messages `ui/coreErrors.ts` can show), as prefixes of the full dotted key. The build splits each catalogue
 * into this core and the rest (tooling/catalogueSplit.ts); the rest loads with any other page. `make build` fails when
 * first-visit code names a key outside this list: add its prefix here.
 */
export const CORE_KEYS = [
  "app.",
  "nav.",
  "ui.time", // KIN-268: tables and "Learn more" are on the pages that load with the rest
  "ui.notices", // KIN-447: the label of the notices (ui/notify.tsx), mounted with the shell
  "ui.showPassword", // KIN-357: the sign-in form's toggle
  "ui.hidePassword",
  "ui.delta", // KIN-573: which way a figure of the Overview moved (ui/StatTile)
  "userMenu.",
  "language.",
  "login.",
  // KIN-270: what ui/coreErrors.ts names; the codes only pages meet (ui/errors.ts) load with the rest
  "errors.unknown",
  "errors.network",
  "errors.offline",
  "errors.rate_limited",
  "errors.forbidden",
  "errors.internal",
  "errors.unauthenticated",
  "errors.cross_origin",
  "errors.not_found",
  "errors.maintenance",
  "form.summary_", // KIN-358: only the first-paint form texts; the field-specific form.enter.* of lazy pages load with the rest
  "form.required",
  "form.submitting",
  "form.enter.username",
  "form.enter.password",
  "form.enter.setupToken",
  "overview.",
  "workspace.treeLabel", // KIN-271: the panel's card loads with the rest, when the panel opens
  "workspace.projects",
  "workspace.tasks",
  "workspace.panel",
  // KIN-268: what the Overview says about CLI limits (runners/usage.ts); the panel and the runner page load the rest
  "cliUsage.window_",
  "cliUsage.unknown",
  "cliUsage.noReset",
  "cliUsage.resetDue",
  "cliUsage.resetsIn",
  // KIN-268: the Overview's tile and meters; forecasts and volumes' details load with the Storage page
  "storage.controlPlane",
  "storage.diskHeavyPaused",
  "storage.role_",
  "storage.level_",
  "storage.fullest",
  "storage.used",
  "storage.stale",
  // KIN-190: the dashboard's output-storage block (runners/OutputStorageSummary.tsx); the Storage page loads the rest
  "storageOutput.title",
  "storageOutput.state_",
  "storageOutput.used",
  "storageOutput.dropping",
  "storageOutput.droppedRecently",
  "demo.",
  // KIN-202: ui/labels.ts (the context panel names the publisher's agent); exact keys, the module is shared
  "actors.agent_publish",
  "actors.planner",
  "actors.policy",
  "maintenance.banner", // KIN-165: the banner only; the Maintenance page loads with the rest
  "maintenance.draining",
  "maintenance.manage",
  // KIN-190: Mini App sign-in and the sign-in errors (ui/coreErrors.ts); linking and settings load with the rest
  "telegram.signIn",
  "telegram.signingIn",
  "telegram.notLinked",
  "telegram.err_",
  "telegramWeb.signIn",
  "telegramWeb.or",
  "users.role_",
  "tasks.owner_", // KIN-590: the badge of a task (tasks/ownerState.ts); the exact states load with the rest
  "blockers.waits_",
  "runners.availability_",
  "approvals.scope_", // KIN-179: the recent activity feed names approval scopes
  "ghRunners.tile", // KIN-219: GitHub runners in the Overview's "Capacity" and the reasons it names
  "ghRunners.reason_",
  // KIN-273: why a task waits for the user and what an agent does now; alert texts load with the first alert
  "blockers.kind_",
  "queues.phase_",
] as const;
