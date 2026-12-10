import type { GHRunner } from "../../api/types";

/** A test runner (idle, registered, with usage); tests override what they need. */
export const ghRunner = (over: Partial<GHRunner> = {}): GHRunner => ({
  id: "g1",
  nodeId: "n1",
  name: "kdv-build01-g1",
  repositoryId: 1,
  repository: "acme/payments",
  repositoryGone: false,
  labels: ["self-hosted", "linux"],
  image: "ghcr.io/actions/actions-runner:2.321.0",
  dockerMode: "dind",
  resources: { cpuMillis: 2000, memoryBytes: 4e9, swapBytes: 0, cpuWeight: 100 },
  priority: 50,
  drainTimeoutSec: 3600,
  desired: "enabled",
  manualOff: false,
  registration: "registered",
  githubRunnerId: 7,
  actual: "idle",
  reportedAt: "2026-12-01T08:59:00Z",
  usage: { cpuPercent: 3.5, memoryBytes: 512e6 },
  operation: null,
  createdAt: "2026-11-20T10:00:00Z",
  updatedAt: "2026-12-01T08:59:00Z",
  ...over,
});
