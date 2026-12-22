import { knownIssues, unknownViolations, type KnownIssue, type Violation } from "./axe";
import { CP_DISK, DEMO_NOW, findIds, pinLiveValues } from "./demo";
import { matrix } from "./matrix";
import { isClosingError } from "./closing";

// KIN-155: the visual suite's own helpers (run by `make test`, not by Playwright).

describe("pinLiveValues", () => {
  const wall = Date.parse("2026-12-07T02:02:00Z");

  it("pins timestamps written live by the running demo, so heartbeats read as of the seed", () => {
    const json = JSON.stringify({ seen: "2026-12-07T02:01:58.311398009Z", enrolled: "2026-10-28T02:28:00Z", other: "x" });
    expect(JSON.parse(pinLiveValues(json, wall))).toEqual({ seen: DEMO_NOW, enrolled: "2026-10-28T02:28:00Z", other: "x" });
  });

  it("keeps the seed's own future timestamps", () => {
    const json = JSON.stringify({ expires: "2026-12-08T09:00:00Z" });
    expect(pinLiveValues(json, wall)).toBe(json);
  });

  it("moves a live record's future times (CLI limit resets) along with the record, so they stay as far ahead", () => {
    const received = wall - 15_000; // the demo refreshed its limits 15 s before the request
    const json = JSON.stringify({
      snapshots: [
        {
          receivedAt: new Date(received).toISOString(),
          windows: [
            { kind: "five_hour", resetsAt: new Date(received + 134 * 60_000).toISOString() },
            { kind: "seven_day", resetsAt: new Date(received + 77 * 3_600_000).toISOString() },
          ],
        },
      ],
    });
    const now = Date.parse(DEMO_NOW);
    expect(JSON.parse(pinLiveValues(json, wall))).toEqual({
      snapshots: [
        {
          receivedAt: DEMO_NOW,
          windows: [
            { kind: "five_hour", resetsAt: new Date(now + 134 * 60_000).toISOString() },
            { kind: "seven_day", resetsAt: new Date(now + 77 * 3_600_000).toISOString() },
          ],
        },
      ],
    });
  });

  it("winds running durations back to the demo's now, to the minute", () => {
    const sinceNow = wall - Date.parse(DEMO_NOW);
    const five = 5 * 3_600_000;
    const json = JSON.stringify({
      tasks: [
        { time: { running: true, calendarMs: five + sinceNow + 1_234, agentStatus: "running", agentMs: 60_000 + sinceNow } },
        { time: { running: false, calendarMs: 1_234, agentStatus: "complete", agentMs: 1_234 } },
      ],
    });
    expect(JSON.parse(pinLiveValues(json, wall))).toEqual({
      tasks: [
        { time: { running: true, calendarMs: five, agentStatus: "running", agentMs: 60_000 } },
        { time: { running: false, calendarMs: 1_234, agentStatus: "complete", agentMs: 1_234 } },
      ],
    });
  });
});

// KIN-563: the demo's running attempts started before its pinned "now", so weeks later they sit at the day's cap.
describe("pinLiveValues on a running period at its cap", () => {
  const wall = Date.parse(DEMO_NOW) + 22 * 86_400_000;
  const day = 86_400_000;

  it("shows the same time for the task, its step and its attempt", () => {
    const json = JSON.stringify({
      time: { agentStatus: "running", agentMs: 300_000 + day, running: true, calendarMs: 22 * day },
      step: { agentTime: { status: "running", ms: day } },
      attempt: { workStatus: "running", workMs: day },
      done: { agentTime: { status: "complete", ms: day } },
    });
    const out = JSON.parse(pinLiveValues(json, wall));
    expect(out.step.agentTime.ms).toBe(14 * 60_000);
    expect(out.attempt.workMs).toBe(14 * 60_000);
    expect(out.time.agentMs).toBe(300_000 + 14 * 60_000);
    expect(out.done.agentTime.ms).toBe(day);
  });
});

describe("pinLiveValues on storage", () => {
  it("replaces the Control Plane's host disk, not the runners' seeded ones", () => {
    const vol = { role: "data", totalBytes: 7, availableBytes: 3, freeBytes: 3, usedPercent: 57, level: "ok", stale: false };
    const json = JSON.stringify({
      machines: [
        { kind: "control_plane", volumes: [vol] },
        { kind: "runner", volumes: [vol] },
      ],
    });
    const out = JSON.parse(pinLiveValues(json, Date.parse("2026-12-07T00:00:00Z")));
    expect(out.machines[0].volumes[0]).toEqual({ ...vol, ...CP_DISK });
    expect(out.machines[1].volumes[0]).toEqual(vol);
  });

  // KIN-189: the storage chart plots the Control Plane's history too; its points came from the suite's own disk.
  it("replaces the Control Plane's host disk in its history samples, not the runners'", () => {
    const sample = { at: DEMO_NOW, totalBytes: 7, usedBytes: 4 };
    const json = JSON.stringify({ kind: "control_plane", history: { data: [sample] } });
    const runner = JSON.stringify({ kind: "runner", history: { workspaces: [sample] } });
    const wall = Date.parse("2026-12-07T00:00:00Z");
    expect(JSON.parse(pinLiveValues(json, wall)).history.data).toEqual([
      { ...sample, totalBytes: CP_DISK.totalBytes, usedBytes: CP_DISK.totalBytes - CP_DISK.availableBytes },
    ]);
    expect(JSON.parse(pinLiveValues(runner, wall)).history.workspaces).toEqual([sample]);
  });

  // KIN-307: history points are hourly, so a run that passes a full hour (or midnight: a third day makes a forecast)
  // showed a chart on the screens after it.
  it("reads the same whatever points the running demo adds to a disk's history", () => {
    const sample = (at: string) => ({ at, totalBytes: 10, usedBytes: 4 });
    const none = (windowDays: number) => ({ state: "insufficient_data", windowDays, growthBytesPerDay: 0, daysTo85: null, daysTo90: null });
    const detail = (kind: string, state: string, hours: string[]) =>
      JSON.stringify({
        kind,
        volumes: [{ role: "data", forecast7d: none(7), forecast30d: { ...none(30), state } }],
        history: { data: hours.map(sample) },
      });
    for (const kind of ["runner", "control_plane"]) {
      const before = pinLiveValues(detail(kind, "insufficient_data", ["2026-12-13T23:00:00Z"]), Date.parse("2026-12-13T23:59:00Z"));
      const after = pinLiveValues(
        detail(kind, "not_needed", [DEMO_NOW, "2026-12-13T23:00:00Z", "2026-12-14T00:00:00Z"]), Date.parse("2026-12-14T00:01:00Z"));
      expect(JSON.parse(after)).toEqual(JSON.parse(before));
      expect(JSON.parse(after).history.data.map((s: { at: string }) => s.at)).toEqual([DEMO_NOW]);
    }
  });
});

describe("findIds", () => {
  it("names the seed record that is missing", () => {
    expect(() => findIds({ projects: [], tasks: { tasks: [] }, runners: [], approvals: [] })).toThrow(/Acme Payments/);
  });
});

describe("matrix", () => {
  it("covers light and dark at desktop, tablet, mobile and the Mini App, and RU at desktop and mobile", () => {
    const names = matrix.map((m) => m.name).sort();
    for (const theme of ["light", "dark"]) {
      for (const n of ["desktop", "tablet", "mobile", "miniapp"]) expect(names).toContain(`${n}-${theme}-en`);
      for (const n of ["desktop", "mobile"]) expect(names).toContain(`${n}-${theme}-ru`);
    }
    expect(new Set(names).size).toBe(names.length);
    expect(matrix.find((m) => m.miniApp)?.viewport).toEqual({ width: 390, height: 720 });
  });
});

describe("unknownViolations", () => {
  const desktop = matrix.find((m) => m.name === "desktop-light-en")!;
  const miniApp = matrix.find((m) => m.name === "miniapp-dark-en")!;
  const contrast: Violation = { id: "color-contrast", impact: "serious", help: "", targets: [".demo-badge"] };
  const issues: KnownIssue[] = [
    { rule: "color-contrast", miniApp: true, issue: "KIN-0", why: "example" },
    { rule: "scrollable-region-focusable", screens: ["task-chat"], target: /\.table-wrap/, issue: "KIN-0", why: "example" },
  ];

  // KIN-164 fixed every known violation; a new entry needs a follow-up issue that owns it.
  it("has no known issues left", () => {
    expect(knownIssues).toEqual([]);
  });

  it("hides a known issue only where it is known", () => {
    expect(unknownViolations([contrast], "overview", miniApp, issues)).toEqual([]);
    expect(unknownViolations([contrast], "overview", desktop, issues)).toEqual([contrast]);
  });

  it("keeps the other nodes of a violation with a known node", () => {
    const v: Violation = { id: "scrollable-region-focusable", impact: "serious", help: "", targets: [".table-wrap", ".log"] };
    expect(unknownViolations([v], "task-chat", desktop, issues)).toEqual([{ ...v, targets: [".log"] }]);
    expect(unknownViolations([v], "tasks", desktop, issues)).toEqual([v]);
  });
});

describe("isClosingError", () => {
  it("knows what a route handler gets when its test ends while it still reads a body (KIN-412)", () => {
    expect(isClosingError(new Error("apiResponse.json: Response has been disposed"))).toBe(true);
    expect(isClosingError(new Error("apiResponse.text: Response has been disposed"))).toBe(true);
    expect(isClosingError(new Error("route.fetch: Target page, context or browser has been closed"))).toBe(true);
    expect(isClosingError(new Error("apiRequestContext.get: Test ended."))).toBe(true);
  });

  it("leaves every other error alone", () => {
    expect(isClosingError(new Error("Unexpected token < in JSON at position 0"))).toBe(false);
    expect(isClosingError(new Error("route.fulfill: Route is already handled!"))).toBe(false);
    expect(isClosingError(new TypeError("Cannot read properties of undefined"))).toBe(false);
    expect(isClosingError(undefined)).toBe(false);
  });
});
