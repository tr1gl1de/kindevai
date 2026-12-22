import type { Runner, RunnerCheck } from "../../api/types";

/** What has to be true before a machine gets work from the agents' queue, in the order a person does it. */
export type Step = "approve" | "enable" | "online" | "projects" | "ipv4" | "cli";
export interface StepState {
  step: Step;
  /** unknown: neither the machine nor the server has said; it is not called missing. */
  state: "done" | "todo" | "unknown";
}

/** The machine said that none of its AI CLIs can work yet (KIN-290); one that predates the report said nothing. */
export const needsCli = (r: Runner) =>
  !!r.clis?.length && r.clis.every((c) => c.installed === false || (c.installed && c.login === "signed_out"));

/** The egress check is optional (KIN-513): until the Owner turns it on, it is no part of what a machine needs. */
const checkOff = (c: RunnerCheck | undefined) => c?.mode === "undecided" || c?.mode === "skip";

/**
 * The server's rule for AI work once the check is on (KIN-289, AIGates): nothing when the agent is too old for it, and with
 * a wrong address the machine itself starts no CLI. Until it has reported, nobody can tell.
 */
function ipv4State(c: RunnerCheck | undefined): StepState["state"] {
  if (!c) return "unknown";
  if (c.mode !== "check" || (c.supported && c.state === "passed")) return "done";
  return !c.supported || c.state === "failed" ? "todo" : "unknown";
}

export function stepsOf(r: Runner, check: RunnerCheck | undefined): StepState[] {
  if (r.status === "revoked") return [];
  const is = (done: boolean) => (done ? "done" : "todo");
  return [
    r.status === "disabled" ? { step: "enable", state: "todo" } : { step: "approve", state: is(r.status === "approved") },
    { step: "online", state: is(r.availability === "online") },
    // Chosen with the approval; a step of its own only when none is left.
    ...(r.status !== "pending" && r.projects.length === 0 ? [{ step: "projects", state: "todo" } as const] : []),
    // The server sends no check for a machine that waits for approval: a new one starts with the check off.
    ...(checkOff(check) || (r.status === "pending" && !check) ? [] : [{ step: "ipv4", state: ipv4State(check) } as const]),
    { step: "cli", state: needsCli(r) ? "todo" : r.clis?.some((c) => c.installed) ? "done" : "unknown" },
  ];
}

/** The check is on and nothing is known yet of where the machine goes out from: neither ready nor missing. */
export const waitsForAddress = (r: Runner, check: RunnerCheck | undefined) =>
  check?.mode === "check" && stepsOf(r, check).some((s) => s.step === "ipv4" && s.state === "unknown");

/** The steps that keep the machine from working. */
export const missing = (r: Runner, check: RunnerCheck | undefined): Step[] =>
  stepsOf(r, check).filter((s) => s.state === "todo").map((s) => s.step);
