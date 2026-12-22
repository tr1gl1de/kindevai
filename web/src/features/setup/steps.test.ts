import { describe, expect, it } from "vitest";
import type { CLIStatus, GitHubApp, Runner, RunnerCheck } from "../../api/types";
import { complete, deriveSteps, doneCount, nextOpen, setupMachine, stepFromQuery, type SetupFacts } from "./steps";

const at = "2026-12-01T10:00:00Z";
const installation = { account: "acme", suspended: false, missing: [], runners: true };
const app = (over: Partial<GitHubApp> = {}): GitHubApp => ({
  appId: 42, privateKey: { set: true, updatedAt: null }, webhookSecret: { set: true, updatedAt: null }, updatedAt: at,
  check: { status: "ok", requestedAt: null, checkedAt: at }, lastDeliveryAt: null, installations: [installation], ...over,
});
const cli = (login: "signed_in" | "signed_out" | "unknown"): CLIStatus => ({ name: "claude", installed: true, login }) as CLIStatus;
const runner = (over: Partial<Runner> = {}): Runner => ({
  id: "m1", status: "approved", availability: "online", fingerprint: "SHA256:x", publicKey: "k", hostname: "box", os: "linux", arch: "amd64", version: "1",
  enrolledAt: at, approvedAt: at, disabledAt: null, revokedAt: null, lastSeenAt: at, projects: [{ id: "p1", name: "Shop" }], lastHeartbeatAt: at,
  capabilities: null, clis: [cli("signed_in")], ...over,
});
const check = (over: Partial<RunnerCheck> = {}): RunnerCheck =>
  ({ runnerId: "m1", mode: "skip", state: "unknown", supported: true, code: "", expectedIpv4: "", expectedIpv6: "", routes: [], checkedAt: null, ...over }) as RunnerCheck;
const repository = { projectId: "p1", fullName: "acme/shop", integrationBranch: "dev", ready: true };
const none: SetupFacts = { github: null, guide: { repository: null, hasPullRequest: false }, runners: [], checks: [] };
const all: SetupFacts = { github: app(), guide: { repository, hasPullRequest: false }, runners: [runner()], checks: [check()] };
const done = (f: SetupFacts) => deriveSteps(f).filter((s) => s.done).map((s) => s.id);

describe("the steps of the first run, from the real state (KIN-282)", () => {
  it("has six steps; a new panel has its Owner and nothing else", () => {
    expect(deriveSteps(none).map((s) => s.id)).toEqual(["owner", "github", "project", "machine", "cli", "task"]);
    expect(done(none)).toEqual(["owner"]);
    expect(done(all)).toEqual(["owner", "github", "project", "machine", "cli"]);
    expect(doneCount(deriveSteps(all))).toBe(5);
  });

  it.each<[string, GitHubApp | null, boolean]>([
    ["not connected", null, false],
    ["connected but installed nowhere", app({ installations: [] }), false],
    ["suspended by the account", app({ installations: [{ ...installation, suspended: true }] }), false],
    ["a permission waits for approval", app({ installations: [{ ...installation, missing: ["checks"] }] }), false],
    ["the last test failed", app({ check: { status: "failed", code: "unauthorized", requestedAt: null, checkedAt: at } }), false],
    ["tested again while it works", app({ check: { status: "pending", requestedAt: at, checkedAt: null } }), true],
    ["just connected, not read yet", app({ installations: null, check: { status: "pending", requestedAt: at, checkedAt: null } }), false],
    ["installed", app(), true],
  ])("GitHub: %s", (_name, github, want) => {
    expect(done({ ...all, github }).includes("github")).toBe(want);
  });

  it("counts the repository only once GitHub confirmed it and its branch", () => {
    expect(done({ ...all, guide: { repository: { ...repository, ready: false }, hasPullRequest: false } })).not.toContain("project");
  });

  it.each<[name: string, runner: Partial<Runner>, check: Partial<RunnerCheck>, want: boolean]>([
    ["waits for approval", { status: "pending", availability: "unreachable" }, {}, false],
    ["is offline", { availability: "unreachable" }, {}, false],
    ["has not turned the IPv4 check on (KIN-571)", {}, { mode: "undecided" }, true],
    ["leaves from another address", {}, { mode: "check", state: "failed" }, false],
    ["has not measured its address yet", {}, { mode: "check", state: "unknown" }, false],
    ["leaves from the confirmed address", {}, { mode: "check", state: "passed" }, true],
    ["skips the check", {}, { mode: "skip" }, true],
    ["works for another project only", { projects: [{ id: "p2", name: "Docs" }] }, {}, false],
  ])("a machine that %s", (_name, r, c, want) => {
    expect(done({ ...all, runners: [runner(r)], checks: [check(c)] }).includes("machine")).toBe(want);
  });

  it("wants one signed-in CLI; an unclear answer is not called done", () => {
    expect(done({ ...all, runners: [runner({ clis: [cli("signed_out")] })] })).not.toContain("cli");
    expect(done({ ...all, runners: [runner({ clis: [cli("unknown")] })] })).not.toContain("cli");
    expect(done({ ...all, runners: [runner({ clis: undefined })] })).not.toContain("cli");
    expect(done({ ...all, runners: [runner({ clis: [cli("signed_out"), cli("signed_in")] })] })).toContain("cli");
  });

  it("works with the machine that is closest to the work, never a revoked one", () => {
    const ready = runner({ id: "m2", clis: [] });
    const runners = [runner({ id: "m0", status: "revoked" }), runner({ status: "pending", availability: "unreachable" }), ready];
    expect(setupMachine(runners, [check({ runnerId: "m2" })], "p1")?.runner.id).toBe("m2");
    expect(setupMachine([runners[0]!], [], "p1")).toBeUndefined();
  });

  it("is finished by the first pull request, whatever happens to the rest later", () => {
    const steps = deriveSteps({ ...none, guide: { repository: null, hasPullRequest: true } });
    expect(complete(steps)).toBe(true);
    expect(complete(deriveSteps(all))).toBe(false);
  });

  it("finds the next open step, wrapping around", () => {
    const steps = deriveSteps({ ...all, github: null });
    expect(nextOpen(steps)).toBe("github");
    expect(nextOpen(steps, "github")).toBe("task");
    expect(nextOpen(steps, "task")).toBe("github");
    expect(nextOpen(deriveSteps({ ...all, guide: { repository, hasPullRequest: true } }))).toBeUndefined();
  });

  it("opens the step an address names, old names included", () => {
    expect(["machine", "repository", "runner", "owner", "telegram", null].map(stepFromQuery)).toEqual(["machine", "project", "machine", undefined, undefined, undefined]);
  });
});
