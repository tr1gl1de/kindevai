/**
 * KIN-174: the catalogue keys a first visit needs (app shell, sign-in, Mini App sign-in, Overview, context panel and
 * the error messages `ui/errors.ts` can show), as prefixes of the full dotted key. The build splits each catalogue
 * into this core and the rest (tooling/catalogueSplit.ts); the rest loads with any other page. `make build` fails when
 * first-visit code names a key outside this list: add its prefix here.
 */
export const CORE_KEYS = [
  "app.",
  "nav.",
  "ui.",
  "userMenu.",
  "language.",
  "login.",
  "errors.",
  "form.",
  "validation.",
  "overview.",
  "workspace.",
  "cliUsage.",
  "storage.",
  "storageArtifacts.",
  "storageOutput.",
  "demo.",
  "maintenance.banner", // KIN-165: the banner only; the Maintenance page loads with the rest
  "maintenance.draining",
  "maintenance.manage",
  "setupGuide.",
  "telegram.",
  "telegramWeb.signIn",
  "telegramWeb.or",
  "recover.",
  "invite.invitation_",
  "users.role_",
  "tasks.state_",
  "runners.availability_",
  "runners.invalid_transition",
  "integrations.notConnected",
  "intake.not_bound",
  "approvals.err_",
  "approvals.scope_", // KIN-179: the recent activity feed names approval scopes
] as const;
