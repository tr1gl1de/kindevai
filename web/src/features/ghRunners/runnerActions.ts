import type { GHRunner, GHRunnerOp } from "../../api/types";
import { canRun } from "./model";

const ORDER: readonly GHRunnerOp[] = ["start", "stop", "drain", "restart", "update", "reregister", "force-stop", "remove"];

/** What puts a runner that cannot run back to work, where an operation does that. */
function fixFor(r: GHRunner): GHRunnerOp | undefined {
  if (r.registration === "lost" || r.reason === "registration_lost") return "reregister";
  if (r.reason === "image_pull_failed") return "update";
  if (r.actual === "failed" || r.actual === "offline") return "restart";
  return undefined;
}

/**
 * KIN-623: the actions that make sense now. `primary` brings the runner back to work, `secondary` is the everyday start or
 * stop; the rest, rare or destructive, go to the menu. While the GitHub App is suspended nothing on the runner's side
 * brings it back, and it cannot be registered anew.
 */
export function runnerActions(r: GHRunner): { primary?: GHRunnerOp; secondary?: GHRunnerOp; menu: GHRunnerOp[] } {
  const can = (op: GHRunnerOp) => canRun(r, op) && !(op === "reregister" && r.installationSuspended);
  const first = (...ops: (GHRunnerOp | undefined)[]) => ops.find((op) => op && can(op));
  const primary = r.installationSuspended ? undefined : first(fixFor(r), "start");
  const secondary = first(...(["start", "stop"] as const).filter((op) => op !== primary));
  return { primary, secondary, menu: ORDER.filter((op) => op !== primary && op !== secondary && op !== "start" && can(op)) };
}
