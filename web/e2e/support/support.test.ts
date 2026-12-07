import { unknownViolations, type Violation } from "./axe";
import { DEMO_NOW, findIds, pinLiveTimestamps } from "./demo";
import { matrix } from "./matrix";

// KIN-155: the visual suite's own helpers (run by `make test`, not by Playwright).

describe("pinLiveTimestamps", () => {
  const wall = Date.parse("2026-12-07T02:02:00Z");

  it("pins timestamps written live by the running demo, so heartbeats read as of the seed", () => {
    const json = JSON.stringify({ seen: "2026-12-07T02:01:58.311398009Z", enrolled: "2026-10-28T02:28:00Z", other: "x" });
    expect(JSON.parse(pinLiveTimestamps(json, wall))).toEqual({ seen: DEMO_NOW, enrolled: "2026-10-28T02:28:00Z", other: "x" });
  });

  it("keeps the seed's own future timestamps", () => {
    const json = JSON.stringify({ expires: "2026-12-08T09:00:00Z" });
    expect(pinLiveTimestamps(json, wall)).toBe(json);
  });
});

describe("findIds", () => {
  it("names the seed record that is missing", () => {
    expect(() => findIds({ projects: [], tasks: { tasks: [] }, runners: [] })).toThrow(/Acme Payments/);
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

  it("hides a known issue only where it is known", () => {
    expect(unknownViolations([contrast], "overview", miniApp)).toEqual([]);
    expect(unknownViolations([contrast], "overview", desktop)).toEqual([contrast]);
  });

  it("keeps the other nodes of a violation with a known node", () => {
    const v: Violation = { id: "scrollable-region-focusable", impact: "serious", help: "", targets: [".table-wrap", ".log"] };
    expect(unknownViolations([v], "task-chat", desktop)).toEqual([{ ...v, targets: [".log"] }]);
    expect(unknownViolations([v], "tasks", desktop)).toEqual([v]);
  });
});
