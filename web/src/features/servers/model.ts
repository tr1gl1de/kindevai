import type { NodeMetricsSample, Runner } from "../../api/types";

// Pure read-outs of a node's metrics for the Servers pages (KIN-218). null is "unknown" (the node lacks the source or
// sent nothing yet): it is shown as "—", never as 0.

/** Whole-node CPU use in percent. */
export function cpuPercent(m: NodeMetricsSample | null | undefined): number | null {
  return m?.cpu ? m.cpu.usagePercent : null;
}

/** Memory in use (total − available) in percent of the total. */
export function memoryPercent(m: NodeMetricsSample | null | undefined): number | null {
  const mem = m?.memory;
  if (!mem || mem.totalBytes <= 0) return null;
  return ((mem.totalBytes - mem.availableBytes) / mem.totalBytes) * 100;
}

/** The filesystem a node's disk use is summed up by: the root one, else the largest. */
export function mainFilesystem(m: NodeMetricsSample | null | undefined) {
  const fs = m?.filesystems ?? [];
  return fs.find((f) => f.mount === "/") ?? [...fs].sort((a, b) => b.totalBytes - a.totalBytes)[0] ?? null;
}

/** Used share of a filesystem in percent; null for an empty one. */
export function filesystemPercent(f: { totalBytes: number; availableBytes: number } | null): number | null {
  if (!f || f.totalBytes <= 0) return null;
  return ((f.totalBytes - f.availableBytes) / f.totalBytes) * 100;
}

/** The share of a limit in percent; null when the limit is 0 ("no limit") or unknown. */
export function shareOf(used: number | null | undefined, limit: number | null | undefined): number | null {
  if (used === null || used === undefined || !limit || limit <= 0) return null;
  return (used / limit) * 100;
}

/** Docker as the runner last reported its tools: its version, or null when it did not report Docker. */
export function dockerVersion(r: Runner): string | null {
  const d = r.capabilities?.tools.find((x) => x.name === "docker");
  return d ? d.version || "" : null;
}

/** CPU millicores as cores, e.g. 2500 → 2.5. */
export const cores = (millis: number) => millis / 1000;

/** The servers worth listing: every enrolled machine but the revoked ones. */
export const listedServers = (rs: Runner[]) => rs.filter((r) => r.status !== "revoked");

/** The host key file a key type is kept in on the server (ssh_host_<x>_key.pub). */
export function keyFile(keyType: string): string {
  if (keyType.startsWith("ecdsa-")) return "ecdsa";
  return keyType.replace(/^ssh-/, "");
}

/** KIN-232: the server's agent is older than the Control Plane and can update itself (ai-runner run --self-update). */
export function canUpdateAgent(r: Runner): boolean {
  return r.status === "approved" && r.agentStatus === "outdated" && !r.agentUpdatePending &&
    (r.capabilities?.commands ?? []).includes("agent.update");
}

/** KIN-232: the one-command upgrade for an agent that cannot update itself from the panel. */
export const UPGRADE_COMMAND =
  "curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sudo sh -s -- runner --upgrade";
