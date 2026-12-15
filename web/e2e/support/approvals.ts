import type { Screen } from "./screens";

// KIN-370: requests the demo does not have, laid over a real one of its own: a longer plan in its second revision, files
// beyond the plan. Each screen asks the server for its request and changes only what it has to.

type Get = (path: string) => Promise<unknown>;
interface Step { key: string; title: string; repository: string; scope: string[]; dependsOn: string[]; capabilities: string[] }
interface Detail {
  approval: Record<string, unknown> & { id: string; planHash: string };
  task: Record<string, unknown>;
  revision: { number: number; hash: string; risk: string; plan: Record<string, unknown> & { summary: string; steps: Step[] } };
  previous: unknown;
  changes: unknown[];
  related: (Record<string, unknown> & { id: string; scope: string })[];
}

const API = "acme-payments/payments-api";
const WEB = "acme-payments/checkout-web";
const step = (key: string, title: string, repository: string, scope: string[], dependsOn: string[] = []): Step => ({ key, title, repository, scope, dependsOn, capabilities: [] });
const FIRST = [
  step("schema", "Add the encrypted column", API, ["migrations", "internal/cards/schema.go"]),
  step("write", "Encrypt fingerprints when a card is saved", API, ["internal/cards"], ["schema"]),
  step("backfill", "Encrypt the existing rows in batches", API, ["cmd/backfill"], ["write"]),
];
const SECOND = [
  ...FIRST,
  step("rotate", "Rotate the key without stopping payments", API, ["internal/keys"], ["write"]),
  step("notice", "Tell the cashier while the backfill runs", WEB, ["src/cards/Notice.tsx"], ["backfill"]),
];
const SUMMARY = "Encrypt card fingerprints at rest with a key that can be rotated, and move the existing rows over in batches without stopping payments.";

const longPlan = (d: Detail): Detail => {
  const plan = { ...d.revision.plan, summary: SUMMARY, steps: SECOND, tests: ["Reading and writing an encrypted fingerprint", "The backfill goes on after it was stopped"], migrations: ["0042_card_fingerprint_encrypted.sql"],
    repositories: [{ repository: API, why: "Stores the fingerprints and the key" }, { repository: WEB, why: "Shows a notice while the rows are moved" }] };
  const item = (added: string[]) => ({ kind: "modified", before: "", after: "", added, removed: [] as string[] });
  return {
    ...d,
    approval: { ...d.approval, planRevision: 2 },
    task: { ...d.task, planRevision: 2 },
    revision: { ...d.revision, number: 2, plan },
    previous: { ...d.revision, number: 1, plan: { ...plan, summary: "Encrypt card fingerprints at rest.", steps: FIRST, repositories: [] } },
    changes: [
      { kind: "modified", field: "summary", before: "Encrypt card fingerprints at rest.", after: SUMMARY, added: [], removed: [] },
      { ...item(["The backfill goes on after it was stopped"]), field: "tests" },
      { kind: "added", stepKey: "rotate", field: "step", before: "", after: SECOND[3]!.title, added: [], removed: [] },
      { kind: "added", stepKey: "notice", field: "step", before: "", after: SECOND[4]!.title, added: [], removed: [] },
    ],
    related: d.related.map((r) => ({ ...r, planRevision: 2 })),
  };
};

const beyond = (d: Detail): Detail => ({
  ...d,
  approval: { ...d.approval, reason: "scope_exceeded", stepKey: d.revision.plan.steps[0]!.key, paths: ["config/keys.yaml", "internal/audit/log.go"], findings: [] },
  task: { ...d.task, state: "RUNNING" },
});

const ASKED = "Card fingerprints are stored as plain text. Encrypt them.\n\n- **Check:** the search for a repeated card still works\n- **Limit:** payments must not stop";

const over = (change: (d: Detail) => Detail): Screen["answer"] => ({
  path: /^\/api\/(approvals|tasks)\/[^/]+$/,
  json: async (get: Get, path: string) => {
    const v = await get(path);
    return path.startsWith("/api/approvals/") ? change(v as Detail) : { ...(v as object), description: ASKED };
  },
});

/** A plan in five steps and two repositories, changed since the Owner last saw it. */
export const secondRevision = over(longPlan);
/** A step stopped at files its plan does not name. */
export const beyondThePlan = over(beyond);
