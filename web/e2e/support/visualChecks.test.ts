// @vitest-environment node
import { matrix } from "./matrix";

// KIN-561: the suite's own test body, run against a page that only records: a screen whose picture is not compared in a
// variant still gets every page check there.

const run = vi.hoisted(() => ({ bodies: new Map<string, (fixtures: object, info: object) => Promise<void>>(), checked: [] as string[] }));

vi.mock("@playwright/test", () => {
  const assertions = (what: string) => new Proxy({}, { get: (_, matcher) => () => void run.checked.push(matcher === "toHaveScreenshot" ? "picture" : what) });
  return { expect: Object.assign((_: unknown, what = "") => assertions(what), { soft: (_: unknown, what = "") => assertions(what) }) };
});
vi.mock("./page", () => ({
  test: Object.assign((title: string, body: (fixtures: object, info: object) => Promise<void>) => run.bodies.set(title, body), {
    describe: (_: string, group: () => void) => group(),
    use: () => {},
    skip: (skipped: boolean) => {
      if (skipped) throw new Error("the test was skipped");
    },
  }),
  ids: () => ({}),
  miniAppFragment: () => "",
  prepare: async () => {},
  settle: async () => {},
}));
vi.mock("./axe", () => ({ axeViolations: async () => [], unknownViolations: () => [] }));
vi.mock("./touch", () => ({ smallTouchTargets: async () => [] }));
vi.mock("./layoutShift", () => ({ recordLayoutShift: async () => {}, layoutShift: async () => ({ total: 0, worst: [] }) }));

/** What the suite asserts for one screen in one variant, by the assertion's message. */
async function checksOf(screen: string, variantName: string): Promise<string[]> {
  await import("../visual.e2e");
  run.checked.length = 0;
  const page = { goto: async () => {}, evaluate: async () => 0 };
  const info = { project: { name: variantName, metadata: matrix.find((m) => m.name === variantName) } };
  await run.bodies.get(`${screen} looks right and passes the page checks`)!({ page, errors: [] }, info);
  return [...run.checked];
}

describe("a screen outside the core set", () => {
  const checks = [
    "layout shift while loading: ",
    "horizontal scroll (px)",
    "axe WCAG 2.2 AA violations",
    "touch targets under 44×44 px",
    "texts cut or squeezed",
    "blank tail under the page's last content in its pane (px)",
    "console errors",
  ];

  it("runs its page checks, without a picture, where the picture is not compared", async () => {
    const done = await checksOf("not-found", "mobile-light-en");
    expect(done).toEqual(expect.arrayContaining(checks));
    expect(done).not.toContain("picture");
  });

  it("is compared as well on the phone in dark Russian", async () => {
    expect(await checksOf("not-found", "mobile-dark-ru")).toEqual(expect.arrayContaining([...checks, "picture"]));
  });
});
