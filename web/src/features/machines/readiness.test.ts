import { describe, expect, it } from "vitest";
import type { CLIStatus, Runner, RunnerCheck } from "../../api/types";
import { missing, stepsOf } from "./readiness";

const cli = (name: string, x: Partial<CLIStatus>): CLIStatus => ({ name, installed: true, version: "1.0.0", login: "signed_in", reportedAt: null, signIn: null, ...x });
const machine = (x: Partial<Runner> = {}) =>
  ({ id: "r1", status: "approved", availability: "online", projects: [{ id: "p1", name: "Alpha" }], clis: [cli("claude", {})], ...x }) as Runner;
const check = (x: Partial<RunnerCheck> = {}) => ({ runnerId: "r1", mode: "check", supported: true, state: "passed", ...x }) as RunnerCheck;
const states = (r: Runner, c?: RunnerCheck) => Object.fromEntries(stepsOf(r, c).map((s) => [s.step, s.state]));

describe("what a machine still needs before it gets work", () => {
  it("is nothing when it is approved, online and has one CLI that is signed in", () => {
    expect(missing(machine(), check())).toEqual([]);
    expect(missing(machine({ clis: [cli("claude", { installed: false }), cli("codex", {})] }), check({ mode: "skip" }))).toEqual([]);
  });

  it("is everything for a machine that just enrolled, the approval first", () => {
    const r = machine({ status: "pending", availability: "never_connected", projects: [], clis: [cli("claude", { installed: null, login: "unknown" })] });
    // The server sends no check for a pending machine: it has no IPv4 step, not an unknown one.
    expect(states(r)).toEqual({ approve: "todo", online: "todo", cli: "unknown" });
  });

  // The check is optional (KIN-513, KIN-571): the server sends the runner "skip" while the Owner has not turned it on.
  it.each(["undecided", "skip"] as const)("has no IPv4 step while the check is %s", (mode) => {
    const c = check({ mode, state: "unknown" });
    expect(missing(machine(), c)).toEqual([]);
    expect(Object.keys(states(machine(), c))).toEqual(["approve", "online", "cli"]);
  });

  it("is the IPv4 while the check that is on does not pass", () => {
    expect(missing(machine(), check({ state: "failed" }))).toEqual(["ipv4"]);
    // Not reported yet: neither ready nor missing. The machine's page says it waits for the address.
    expect(states(machine(), check({ state: "unknown" })).ipv4).toBe("unknown");
    expect(missing(machine(), check({ state: "unknown" }))).toEqual([]);
    expect(missing(machine(), check({ mode: "legacy", state: "failed" }))).toEqual([]); // works without the check
  });

  it("is the IPv4 when the agent is too old for the check that was chosen, but not once it is skipped", () => {
    expect(missing(machine(), check({ supported: false, state: "unknown" }))).toEqual(["ipv4"]);
    expect(missing(machine(), check({ mode: "skip", supported: false, state: "unknown" }))).toEqual([]);
  });

  it("is a CLI only when the machine said that none of them can work", () => {
    const signedOut = cli("claude", { login: "signed_out" });
    expect(missing(machine({ clis: [signedOut, cli("codex", { installed: false })] }), check())).toEqual(["cli"]);
    expect(missing(machine({ clis: [signedOut, cli("codex", { login: "unknown" })] }), check())).toEqual([]);
    expect(missing(machine({ clis: [] }), check())).toEqual([]);
    expect(missing(machine({ clis: undefined }), check())).toEqual([]);
  });

  it("is a project when the last one was taken away, and the switch when it is disabled", () => {
    expect(missing(machine({ projects: [] }), check())).toEqual(["projects"]);
    expect(missing(machine({ status: "disabled", availability: "unreachable" }), check())).toEqual(["enable", "online"]);
  });

  it("says nothing about the IPv4 without the server's answer, nor about a revoked machine", () => {
    expect(states(machine()).ipv4).toBe("unknown");
    expect(stepsOf(machine({ status: "revoked" }), check())).toEqual([]);
  });
});
