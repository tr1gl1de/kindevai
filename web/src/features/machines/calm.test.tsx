// KIN-682 (epic KIN-671, docs/design/calm-ui.md): a machine shows its state and what to do; the rest waits to be asked for.
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { screen, within } from "@testing-library/react";
import { http } from "msw";
import { parse, type Rule } from "postcss";
import { afterEach, describe, expect, it } from "vitest";
import type { Runner } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { renderApp } from "../../test/render";
import { stubContainerWidth } from "../../test/viewport";

const at = "2026-12-12T10:00:00Z";
const runner: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64",
  version: "v1.5.0", agentVersion: "v1.5.0", agentStatus: "outdated", controlPlaneVersion: "v1.6.0", enrolledAt: at, approvedAt: at,
  disabledAt: null, revokedAt: null, lastSeenAt: at, projects: [{ id: "p1", name: "Alpha" }], availability: "online", lastHeartbeatAt: at,
  maxParallelSteps: null, effectiveMaxParallelSteps: 4, clis: [],
  usage: [{ cli: "claude", source: "run", status: "rejected", stale: false, ageSeconds: 5, account: "", heldUntil: null,
    windows: [{ kind: "five_hour", usedPercent: 100, state: "full", resetsAt: null }] } as never],
  capabilities: { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], terminal: true, reportedAt: at, maxParallelSteps: 4 },
};

function serve(r: Runner = runner) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([])),
    http.get("/api/runners", () => json([r])),
    http.get("/api/runners/enrollment-tokens", () => json([])),
    http.get("/api/runners/:id", () => json(r)),
    http.get("/api/network/runner-checks", () => json([])),
    http.get("/api/provisioning/jobs", () => json({ jobs: [] })),
    http.get("/api/runners/:id/metrics", () => json({ sampledAt: at, receivedAt: at, stale: false, history: [], hardware: null, metrics: {
      intervalSec: 10, ageSeconds: 10, cpu: { usagePercent: 37, cores: 16 },
      memory: { totalBytes: 100, availableBytes: 60, swapTotalBytes: 0, swapUsedBytes: 0 }, filesystems: [{ mount: "/", totalBytes: 100, availableBytes: 50 }],
    } })),
    http.get("/api/runners/:id/governor-decisions", () => json({ decisions: [] })),
    http.get("/api/runners/:id/budget", () => json({ source: "default", runners: 0, allocated: { cpuMillis: 0, memoryBytes: 0 }, capacity: { cpuMillis: 0, memoryBytes: 0 }, available: { cpuMillis: 0, memoryBytes: 0 } })),
    http.get("/api/storage/machines/:id", () => json({ id: "r1", days: 7, volumes: [], history: {}, consumers: null })),
  );
}

const row = async () => (await within(screen.getByRole("main")).findByRole("link", { name: "build-01" })).closest("tr")!;
const region = (name: string) => screen.findByRole("region", { name });

describe("KIN-682 criterion 1: rows without boxes, readings in one group, technical facts folded", () => {
  it("groups CPU, memory and disk in one Load column and leaves the program's version to the machine's page", async () => {
    serve();
    await renderApp("/machines");
    await screen.findByRole("heading", { level: 1, name: "Machines" });
    const r = await row();
    const cpu = await within(r).findByRole("progressbar", { name: "CPU" });
    const group = cpu.closest(".machine-load-cell") as HTMLElement;
    expect(group).not.toBeNull();
    expect(within(group).getByRole("progressbar", { name: "Memory" })).toBeInTheDocument();
    expect(within(group).getByRole("progressbar", { name: "Disk" })).toBeInTheDocument();
    const headers = within(screen.getByRole("table", { name: "Machines" })).getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers.some((h) => h?.startsWith("Load"))).toBe(true);
    expect(headers.some((h) => h?.startsWith("Program"))).toBe(false);
    expect(within(r).queryByText("v1.5.0")).not.toBeInTheDocument();
  });

  it("folds the capabilities and the flags behind the parallel limit", async () => {
    serve();
    await renderApp("/machines/r1?tab=access");
    const caps = await screen.findByRole("region", { name: "Capabilities" });
    expect(within(caps).getByText("Strict egress").closest("details")).not.toHaveAttribute("open");
  });

  it("keeps the flag and the rule of the parallel limit behind a disclosure", async () => {
    serve();
    await renderApp("/machines/r1?tab=limits");
    const section = await screen.findByRole("region", { name: "Parallel steps" });
    expect(within(section).getByText("--max-parallel-steps 4").closest("details")).not.toHaveAttribute("open");
    expect(await region("Parallel steps")).toHaveClass("flat");
    expect(await region("Limits of AI programs")).toHaveClass("flat");
    expect(await region("Resource policy")).toHaveClass("flat");
  });

  it("sets the machine's parts as sections, not cards", async () => {
    serve();
    await renderApp("/machines/r1?tab=access");
    expect(await region("Turn off or revoke")).toHaveClass("flat");
    expect(await region("Terminal sessions")).toHaveClass("flat");
  });
});

describe("KIN-682 review: nothing that says a machine is in trouble goes away", () => {
  let stub: ReturnType<typeof stubContainerWidth> | undefined;
  afterEach(() => stub?.restore());

  it.each([600, 719])("keeps the load on a %i px table", async (width) => {
    stub = stubContainerWidth(width);
    serve();
    await renderApp("/machines");
    await screen.findByRole("heading", { level: 1, name: "Machines" });
    expect(await within(await row()).findByRole("progressbar", { name: "CPU" })).toBeInTheDocument();
  });

  it("shows the machine's flag where it holds the limit below the slider", async () => {
    serve({ ...runner, maxParallelSteps: 6, effectiveMaxParallelSteps: 2, capabilities: { ...runner.capabilities!, maxParallelSteps: 2 } });
    await renderApp("/machines/r1?tab=limits");
    const section = await screen.findByRole("region", { name: "Parallel steps" });
    expect(within(section).getByText("--max-parallel-steps 2").closest("details")).toBeNull();
    expect(within(section).getAllByText("--max-parallel-steps 2")).toHaveLength(1);
  });

  it("folds the further readings of the usage card", async () => {
    serve();
    await renderApp("/machines/r1?tab=work");
    const usage = await screen.findByRole("region", { name: "Actual usage" });
    const readings = (await within(usage).findByText("More readings")).closest("details")!;
    expect(readings).not.toHaveAttribute("open");
    expect(within(readings).getByText("Agent sessions")).toBeInTheDocument();
  });
});

describe("KIN-682 criterion 2: one badge per machine, a warning only where something is to do", () => {
  it("shows one badge in the row even when the program is old and a limit is used up", async () => {
    serve();
    await renderApp("/machines");
    await screen.findByRole("heading", { level: 1, name: "Machines" });
    const r = await row();
    await within(r).findByRole("progressbar", { name: "CPU" });
    expect(r.querySelectorAll(".badge")).toHaveLength(1);
    expect(within(r).getByText("100%")).toBeInTheDocument();
    // Never colour alone: the level is a word on screen, not only for a screen reader.
    expect(within(r).getByText("Limit reached")).not.toHaveClass("visually-hidden");
    expect(within(r).getByRole("link", { name: "The Kindevai program needs an update" })).toHaveAttribute("href", "/machines/r1");
  });

  it("says the resource policy with one badge", async () => {
    serve();
    server.use(http.get("/api/runners/:id/resource-policy", () => json({ default: true, budget: { cpuMillis: 0, memoryBytes: 0 }, updatedAt: null, policy: {
      enabled: true, checkIntervalSec: 15, cooldownSec: 300, autoSuspend: true, autoResume: true, disk: { minFreeBytes: 0 },
      suspend: { cpuAbovePercent: 90, memoryAvailableBelowPercent: 0, minAvailableMemoryBytes: 0, psiMemorySomeAvg60: 0, psiIoFullAvg60: 0, sustainedSec: 60 },
      critical: { memoryAvailableBelowPercent: 0, minAvailableMemoryBytes: 0, forceStop: false },
      recovery: { cpuBelowPercent: 60, memoryAvailableAbovePercent: 0, sustainedSec: 120, startupIntervalSec: 60 },
    } })));
    await renderApp("/machines/r1?tab=limits");
    const policy = await screen.findByRole("region", { name: "Resource policy" });
    await within(policy).findByText("Default policy");
    expect(policy.querySelectorAll(".badge")).toHaveLength(1);
  });
});

describe("KIN-682 criterion 3: the terminal keeps its card, its warning and its step-up", () => {
  it("still offers the terminal from its own card with the warning", async () => {
    serve();
    await renderApp("/machines/r1?tab=access");
    const card = await screen.findByRole("region", { name: "Machine terminal" });
    expect(card).toHaveClass("card");
    expect(card).not.toHaveClass("flat");
    expect(card.querySelector(".terminal-warning")).not.toBeNull();
    expect(within(card).getByRole("button", { name: "Open terminal" })).toBeInTheDocument();
  });
});

const features = join(dirname(fileURLToPath(import.meta.url)), "..");
/** What the sheet declares for exactly this selector. */
function decls(file: string, selector: string) {
  const out: Record<string, string> = {};
  parse(readFileSync(join(features, file), "utf8")).walkRules((r: Rule) => {
    if (r.selectors.includes(selector)) r.walkDecls((d) => void (out[d.prop] = d.value));
  });
  return out;
}

describe("KIN-682 criterion 4: the sheets draw no frame inside a section and no line between rows", () => {
  it.each([
    ["machines/machines.css", ".machine-now li + li"],
    ["runners/runners.css", ".usage-clis .usage-cli"],
    ["runners/cliSetup.css", ".cli-setup-list > li"],
    ["ghRunners/ghRunners.css", ".gh-op"],
    ["ghRunners/ghRunners.css", ".gh-event"],
    ["ghRunners/ghRunners.css", ".gh-log"],
    ["ghRunners/ghRunners.css", ".gh-progress"],
    ["ghRunners/ghRunners.css", ".gh-progress-item"],
    ["ghRunners/ghRunners.css", ".gh-window"],
    ["ghRunners/ghRunners.css", ".gh-snippet pre"],
    ["ghRunners/ghRunners.css", ".gh-advanced"],
  ])("%s %s", (file, selector) => {
    expect(Object.keys(decls(file, selector)).filter((p) => /^border(-top|-bottom|-color|-width|-style)?$/.test(p))).toEqual([]);
  });

  it("lays the provisioning log in a well", () => {
    expect(decls("servers/servers.css", ".server-log").background).toBe("var(--well)");
  });
});
