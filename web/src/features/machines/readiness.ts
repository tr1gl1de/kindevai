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

/** No AI work (KIN-289): nothing chosen yet, or the machine's address is not a confirmed one. */
export const ipv4Blocks = (c: RunnerCheck) => c.mode === "undecided" || (c.mode === "check" && c.state === "failed");

export function stepsOf(r: Runner, check: RunnerCheck | undefined): StepState[] {
  if (r.status === "revoked") return [];
  const is = (done: boolean) => (done ? "done" : "todo");
  return [
    r.status === "disabled" ? { step: "enable", state: "todo" } : { step: "approve", state: is(r.status === "approved") },
    { step: "online", state: is(r.availability === "online") },
    // Chosen with the approval; a step of its own only when none is left.
    ...(r.status !== "pending" && r.projects.length === 0 ? [{ step: "projects", state: "todo" } as const] : []),
    { step: "ipv4", state: check ? is(!ipv4Blocks(check)) : "unknown" },
    { step: "cli", state: needsCli(r) ? "todo" : r.clis?.some((c) => c.installed) ? "done" : "unknown" },
  ];
}

/** The steps that keep the machine from working. */
export const missing = (r: Runner, check: RunnerCheck | undefined): Step[] =>
  stepsOf(r, check).filter((s) => s.state === "todo").map((s) => s.step);
