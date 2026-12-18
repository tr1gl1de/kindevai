import { describe, expect, it } from "vitest";
import type { NodeBudget } from "../../api/types";
import { deployIssues, initialDeploy, parseCores, parseGiB, parseLabels, planFit, toDeployRequest } from "./deploy";

const budget = (over: Partial<NodeBudget> = {}): NodeBudget => ({
  source: "budget",
  capacity: { cpuMillis: 8000, memoryBytes: 16e9 },
  allocated: { cpuMillis: 4000, memoryBytes: 8e9 },
  available: { cpuMillis: 4000, memoryBytes: 8e9 },
  runners: 2,
  ...over,
});

describe("deploy form", () => {
  it("reads fractional CPU in either decimal separator and memory in GiB", () => {
    expect(parseCores("1.5")).toBe(1500);
    expect(parseCores("0,25")).toBe(250);
    expect(parseCores("0")).toBeNull();
    expect(parseCores("abc")).toBeNull();
    expect(parseCores("2000")).toBeNull(); // over 1024 CPUs
    expect(parseGiB("4")).toBe(4 * 2 ** 30);
    expect(parseGiB("0,25")).toBeNull(); // below the 512 MiB minimum
    expect(parseGiB("0.5")).toBe(512 * 2 ** 20);
    expect(parseGiB("2000000")).toBeNull(); // over 1 PiB, the server's maximum
  });

  it("splits labels on commas and spaces and refuses bad, duplicate or too many labels", () => {
    expect(parseLabels("self-hosted, linux  gpu")).toEqual({ labels: ["self-hosted", "linux", "gpu"] });
    expect(parseLabels("")).toEqual({ labels: [], error: "empty" });
    expect(parseLabels("ok bad!label")).toEqual({ labels: ["ok", "bad!label"], error: "invalid" });
    expect(parseLabels("a A")).toEqual({ labels: ["a", "A"], error: "duplicate" });
    expect(parseLabels(Array.from({ length: 11 }, (_, i) => `l${i}`).join(","))).toMatchObject({ error: "tooMany" });
  });

  it("needs only server, repository, count, CPU and memory on the main path (KIN-220 AC: 5 fields)", () => {
    const f = initialDeploy();
    expect(deployIssues(f)).toEqual({ server: "required", repository: "required" });
    const ready = { ...f, nodeId: "n1", repositoryId: 7 };
    expect(deployIssues(ready)).toEqual({});
    expect(toDeployRequest(ready)).toEqual({
      nodeIds: ["n1"], count: 1, repositoryId: 7, labels: ["self-hosted", "kindevai"], dockerMode: "dind", trustedHostSocket: false,
      cpuMillis: 2000, memoryBytes: 4 * 2 ** 30, swapBytes: 0, priority: 50, drainTimeoutSec: 3600,
      confirmOversubscription: false, confirmCriticalApps: false,
    });
    expect(deployIssues({ ...ready, count: "17" })).toEqual({ count: "range" });
    expect(deployIssues({ ...ready, cpu: "x", memory: "0.1" })).toEqual({ cpu: "invalid", memory: "invalid" });
  });

  it("asks for the trusted opt-in with host-socket and sends it", () => {
    const f = { ...initialDeploy(), nodeId: "n1", repositoryId: 7, dockerMode: "host-socket" as const };
    expect(deployIssues(f)).toEqual({ trusted: "required" });
    expect(toDeployRequest({ ...f, trusted: true }).trustedHostSocket).toBe(true);
  });

  it("plans what is left of the server's CI capacity and flags oversubscription", () => {
    expect(planFit(budget(), 2, 1500, 3e9)).toEqual({
      cpuMillis: 3000, memoryBytes: 6e9, cpuLeft: 1000, memoryLeft: 2e9, over: false, limited: true,
    });
    expect(planFit(budget(), 3, 1500, 3e9).over).toBe(true);
    expect(planFit(budget({ capacity: { cpuMillis: 0, memoryBytes: 0 } }), 16, 4000, 8e9)).toMatchObject({ over: false, limited: false });
  });
});
