import type { Runner } from "../../api/types";
import { AvailabilityBadge } from "../runners/AvailabilityBadge";
import { StatusBadge } from "../runners/StatusBadge";

/** A server's connection: liveness from heartbeats once approved, else where its enrollment stands (text, never colour alone). */
export function ConnectionBadge({ runner: r }: { runner: Runner }) {
  if (r.status === "approved") return <AvailabilityBadge availability={r.availability} />;
  return <StatusBadge status={r.status} />;
}
