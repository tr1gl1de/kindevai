import type { TFunction } from "i18next";

// KIN-202: how actor and CLI codes the server sends read in the UI — one helper for the timeline, the context panel,
// the plan and review sections and the Overview, so no raw code ("publish", "planner/claude", "policy", "codex")
// reaches the page. KIN-184: the mock planner and agent (the demo's stand-ins for the AI) read as "Simulated …".
// An unknown code (a CLI added later) keeps its id rather than vanishing.

/** Product names of the AI CLIs (not translated). */
const CLI_NAMES: Record<string, string> = { claude: "Claude Code", codex: "Codex" };

/** The product name of a CLI id, else the id. */
export const cliName = (cli: string): string => CLI_NAMES[cli] ?? cli;

/** The agent (CLI adapter) of an attempt or a planning run: the product name, the simulated agent or the built-in publisher. */
export function agentLabel(t: TFunction, agent: string): string {
  switch (agent) {
    case "mock":
      return t("demo.agent");
    case "publish":
      return t("actors.agent_publish"); // the runner's own git push, no AI CLI (workflow/domain.AgentPublish)
  }
  return cliName(agent);
}

/** Prefix of a plan revision written by the AI planner with a CLI (workflow/domain.PlannerAuthor). */
const PLANNER = "planner/";

/** The author of a plan revision: the AI planner with its CLI, the simulated planner, or the user's login. */
export function authorLabel(t: TFunction, createdBy: string): string {
  if (createdBy === "mock-planner") return t("demo.planner");
  if (createdBy.startsWith(PLANNER)) return t("actors.planner", { agent: agentLabel(t, createdBy.slice(PLANNER.length)) });
  return createdBy;
}

/** Who decided an approval: the risk policy (approvals/domain.PolicyApprover) or the user's login. */
export const approverLabel = (t: TFunction, approver: string): string =>
  approver === "policy" ? t("actors.policy") : approver;
