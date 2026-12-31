import type { Blocker, BlockerAction, BlockerKind, BlockerWhoKind } from "../../api/types";

// KIN-247: the blockers view's model — the codes of GET /api/blockers, the filters kept in the page URL and the
// groups of the list. codes.test.ts compares the code lists with the Go sources.

export const BLOCKER_KINDS = [
  "decision",
  "approval_plan", "approval_scope", "approval_merge",
  "ci_failing", "ci_no_checks", "merge_failed", "pr_failed",
  "review_findings", "failed", "plan_needed", "planning_queued",
  "dependency", "manual",
  "runner_offline", "runner_disabled", "pinned_runner_offline", "pinned_runner_disabled", "runner_lost", "no_runner",
  "sdk_install_failed", "runners_at_limit", "cli_limit", "agent_unavailable", "network",
] as const satisfies readonly BlockerKind[];

export const BLOCKER_ACTIONS = [
  "wait", "answer_decision", "approve_plan", "approve_scope", "approve_merge", "resume_ci", "add_ci", "retry_merge", "fix_pull_request",
  "start_runner", "enable_runner", "add_runner", "install_tool", "fix_sdk_install", "restore_cli", "enable_agent", "check_network", "plan_task",
  "review_findings", "retry_task", "finish_issue", "unblock_issue",
] as const satisfies readonly BlockerAction[];

export const BLOCKER_WHO = ["owner", "role", "task_worker", "user", "agent", "issue", "system"] as const satisfies readonly BlockerWhoKind[];

export type BlockerSort = "age" | "impact";

/** The page's filters; "" = any. */
export interface BlockerFilters {
  projectId: string;
  kind: BlockerKind | "";
  who: BlockerWhoKind | "";
  mine: boolean;
  sort: BlockerSort;
}

export const NO_FILTERS: BlockerFilters = { projectId: "", kind: "", who: "", mine: false, sort: "age" };

const oneOf = <T extends string>(list: readonly T[], v: string | null): T | "" => list.find((x) => x === v) ?? "";

/** The filters in the URL; a value the API does not know is ignored (it would refuse the whole request). */
export function readFilters(p: URLSearchParams): BlockerFilters {
  return {
    projectId: p.get("projectId") ?? "",
    kind: oneOf<BlockerKind>(BLOCKER_KINDS, p.get("kind")),
    who: oneOf<BlockerWhoKind>(BLOCKER_WHO, p.get("who")),
    mine: p.get("mine") === "1",
    sort: p.get("sort") === "impact" ? "impact" : "age",
  };
}

/** Writes the filters into p in place of what it has, defaults left out; the same names the API uses. */
export function writeFilters(f: BlockerFilters, p = new URLSearchParams()): URLSearchParams {
  for (const k of [...p.keys()]) p.delete(k);
  if (f.projectId) p.set("projectId", f.projectId);
  if (f.kind) p.set("kind", f.kind);
  if (f.who) p.set("who", f.who);
  if (f.mine) p.set("mine", "1");
  if (f.sort !== "age") p.set("sort", f.sort);
  return p;
}

export function blockersQuery(f: BlockerFilters): string {
  const q = writeFilters(f).toString();
  return q && `?${q}`;
}

/** The order does not hide anything, so it does not count as a filter. */
export const isFiltered = (f: BlockerFilters) => f.projectId !== "" || f.kind !== "" || f.who !== "" || f.mine;

/** you: waits for the caller; yours: their card waits for someone else; others; system: ends by itself. */
export const GROUPS = ["you", "yours", "others", "system"] as const;
export type BlockerGroup = (typeof GROUPS)[number];

export function groupOf(b: Blocker): BlockerGroup {
  if (b.actionable) return "you";
  if (b.mine) return "yours";
  return b.who.kind === "system" ? "system" : "others";
}

/** The non-empty groups in reading order; inside a group the API's order (age or impact) stays. */
export function grouped(list: Blocker[]): { group: BlockerGroup; items: Blocker[] }[] {
  return GROUPS.map((group) => ({ group, items: list.filter((b) => groupOf(b) === group) })).filter((g) => g.items.length > 0);
}

/** Runner waits say everything in their kind; the scheduler's sentence only adds a runner's id. A failed SDK install is
 * worded from its code (sdkInstall/sdk.ts): the scheduler's English sentence says the same. */
const WITHOUT_DETAIL: readonly BlockerKind[] = ["runner_offline", "runner_disabled", "pinned_runner_offline", "pinned_runner_disabled",
  "runner_lost", "runners_at_limit", "planning_queued", "sdk_install_failed"];
export const blockerDetail = (b: Pick<Blocker, "kind" | "detail">) => (WITHOUT_DETAIL.includes(b.kind) ? undefined : b.detail);

/** The detail is the answer the action speaks of ("fix what GitHub says", "read the findings"): it stays in view. Elsewhere it is for whoever looks deeper. */
const ANSWER_IN_DETAIL: readonly BlockerKind[] = ["decision", "merge_failed", "pr_failed", "ci_failing", "review_findings", "failed", "manual"];
export const detailIsAnswer = (b: Pick<Blocker, "kind">) => ANSWER_IN_DETAIL.includes(b.kind);

/** What the shown detail is: a card's note, the agent's question, or the platform's and GitHub's reason. */
export const detailLabel = (b: Pick<Blocker, "kind">) =>
  b.kind === "manual" ? "blockers.note" : b.kind === "decision" ? "blockers.question" : "blockers.detail";

/** The platform and GitHub write in English; a note is in its author's language, a question in the agent's. */
export const detailLang = (b: Pick<Blocker, "kind">, language: string) =>
  b.kind === "manual" || b.kind === "decision" || language === "en" ? undefined : "en";

/** What the action link opens, for its text; the API decides the address. */
export type Destination = "ci" | "task" | "approval" | "issue" | "runner" | "runners" | "agents" | "network" | "page";

export function destination(href: string): Destination {
  if (/^\/tasks\/[^/]+#ci$/.test(href)) return "ci";
  if (href.startsWith("/tasks/")) return "task";
  if (href.startsWith("/approvals/")) return "approval";
  if (href.startsWith("/issues/")) return "issue";
  if (href.startsWith("/runners/")) return "runner";
  if (href === "/runners") return "runners";
  if (href === "/agents") return "agents";
  if (href === "/network") return "network";
  return "page";
}

/** Systems the install commands are written for (KIN-405): apt on Debian/Ubuntu (WSL2 included), Homebrew on macOS.
 * A runner that reported no system is taken for Linux, where the platform's runners mostly live. */
export type InstallPlatform = "debian" | "macos";

export const platformOf = (r: { os?: string }): InstallPlatform => (r.os === "darwin" ? "macos" : "debian");

/** Packages of each known step tool per system. Fixed here: nothing from a task or a runner reaches the command the
 * Owner pastes into a shell. Docker on macOS is Docker Desktop, not a package. */
const TOOL_PACKAGES: Record<InstallPlatform, Record<string, string[]>> = {
  debian: { docker: ["docker.io"], git: ["git"], go: ["golang-go"], make: ["make"], node: ["nodejs", "npm"], npm: ["npm"],
    python3: ["python3"] },
  macos: { git: ["git"], go: ["go"], make: ["make"], node: ["node"], npm: ["node"], python3: ["python"] },
};

/** The command that installs the tools on the system, built from known tools only; undefined when none has a package. */
export function toolInstallCommand(tools: readonly string[], platform: InstallPlatform = "debian"): string | undefined {
  const known = TOOL_PACKAGES[platform];
  const pkgs = [...new Set(tools.flatMap((x) => (Object.hasOwn(known, x) ? known[x]! : [])))];
  if (!pkgs.length) return undefined;
  return platform === "macos" ? `brew install ${pkgs.join(" ")}` : `sudo apt-get install -y ${pkgs.join(" ")}`;
}

/** The runner reports its tools when it connects: restart it after installing. The units are install.sh's
 * (deploy/runner/kindevai-runner.service, installed as kindevai-runner.service for the user or the system) and the
 * launchd agent io.kindevai.runner on macOS. */
export const RUNNER_RESTART = {
  user: "systemctl --user restart kindevai-runner",
  system: "sudo systemctl restart kindevai-runner",
  launchd: "launchctl kickstart -k gui/$(id -u)/io.kindevai.runner",
} as const;
