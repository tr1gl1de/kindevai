import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import type { AgentQueues, QueueItem } from "./types";

// KIN-243: the agent queues' wire model is pinned by a Go golden file
// (internal/workflow/adapters/httpapi/testdata/agent_queues.golden.json). The sample is typed with `satisfies`, so the
// typecheck fails when a field is missing, extra or of the wrong type, and the test fails when the Go output differs.
// Change queues.go, the golden (go test -update), types.ts and this file together.
const golden = JSON.parse(
  readFileSync(
    join(
      dirname(fileURLToPath(import.meta.url)),
      "../../../internal/workflow/adapters/httpapi/testdata/agent_queues.golden.json",
    ),
    "utf8",
  ),
) as unknown;

const at = "2026-12-11T09:00:00Z";
const started = "2026-12-11T08:58:00Z";

const running = {
  id: "s1",
  kind: "step",
  taskId: "t1",
  taskTitle: "Login page",
  projectId: "p1",
  canStop: false,
  canWork: false,
  stepKey: "api",
  stepTitle: "API",
  phase: "implement",
  agent: "codex",
  status: "running",
  position: 0,
  runnerId: "r1",
  eligibleRunners: [],
  since: started,
  startedAt: started,
  elapsedMs: 120000,
  eta: { estimate: true, startInMs: 0, finishInMs: 180000, medianMs: 300000, samples: 12 },
} satisfies QueueItem;

const waiting = {
  id: "t2/web",
  kind: "task",
  taskId: "t2",
  taskTitle: "Docs",
  projectId: "p1",
  canStop: false,
  canWork: false,
  issue: { provider: "local", key: "WEB-7" },
  priority: "high",
  stepKey: "web",
  stepTitle: "UI",
  phase: "implement",
  agent: "codex",
  status: "waiting",
  position: 1,
  eligibleRunners: ["r1"],
  waitReason: "runners_busy",
  waitDetail: "every runner is at its limit",
  since: at,
  elapsedMs: 0,
  eta: { estimate: true, startInMs: 300000, finishInMs: 600000, medianMs: 300000, samples: 12 },
} satisfies QueueItem;

const held = {
  id: "t3",
  kind: "held",
  taskId: "t3",
  taskTitle: "Billing",
  projectId: "p1",
  canStop: false,
  canWork: false,
  status: "waiting",
  position: 0,
  eligibleRunners: [],
  waitReason: "approval",
  since: at,
  elapsedMs: 0,
  eta: null,
} satisfies QueueItem;

const sample = {
  generatedAt: at,
  paused: false,
  runners: [
    {
      id: "r1",
      name: "build-box",
      availability: "online",
      maxParallel: 1,
      busy: 1,
      running: [running],
      queued: [waiting],
    },
  ],
  agents: [{ agent: "codex", running: [running], queued: [waiting] }],
  running: [running],
  queue: [waiting, held],
  truncated: false,
} satisfies AgentQueues;

describe("agent queues API contract", () => {
  it("matches the Go golden file", () => {
    expect(golden).toEqual(sample);
  });
});
