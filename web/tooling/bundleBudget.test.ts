// KIN-161: `make build` fails when the JavaScript a first visit needs grows past the budget.
import { describe, expect, it } from "vitest";
import { bundleBudget, initialJs, preloadOnlyNew, type ChunkLike } from "./bundleBudget";

const chunk = (fileName: string, size: number, o: Partial<ChunkLike> = {}): ChunkLike => ({
  type: "chunk",
  fileName,
  code: "x".repeat(size),
  isEntry: false,
  imports: [],
  facadeModuleId: null,
  ...o,
});

const bundle = (...cs: ChunkLike[]) => Object.fromEntries(cs.map((c) => [c.fileName, c]));

describe("initialJs", () => {
  it("counts the entry, its static imports and the start-up chunks, each once; lazy pages are left out", () => {
    const b = bundle(
      chunk("index.js", 100, { isEntry: true, imports: ["react.js", "shared.js"] }),
      chunk("react.js", 50),
      chunk("shared.js", 10, { imports: ["react.js"] }),
      chunk("Overview.js", 20, { facadeModuleId: "/src/features/dashboard/OverviewPage.tsx", imports: ["shared.js", "card.js"] }),
      chunk("card.js", 5),
      chunk("en.js", 30, { facadeModuleId: "/src/i18n/locales/en.ts" }),
      chunk("Audit.js", 999, { facadeModuleId: "/src/features/audit/AuditPage.tsx" }),
    );
    const r = initialJs(b, ["src/features/dashboard/OverviewPage.tsx", "src/i18n/locales/en.ts"]);
    expect(r.bytes).toBe(100 + 50 + 10 + 20 + 5 + 30);
    expect(r.files.sort()).toEqual(["Overview.js", "card.js", "en.js", "index.js", "react.js", "shared.js"]);
  });

  it("counts multibyte text by its encoded size", () => {
    const r = initialJs(bundle(chunk("index.js", 0, { isEntry: true, code: "Загрузка" })), []);
    expect(r.bytes).toBe(16);
  });

  it("refuses a start-up module that is not its own chunk, so a renamed page cannot slip out of the check", () => {
    expect(() => initialJs(bundle(chunk("index.js", 1, { isEntry: true })), ["src/Missing.tsx"])).toThrow(/src\/Missing\.tsx/);
  });
});

describe("bundleBudget plugin", () => {
  const run = (limit: number) => {
    const plugin = bundleBudget({ limit, startup: [] });
    const errors: string[] = [];
    const ctx = { error: (m: string) => { errors.push(m); throw new Error(m); } };
    const b = bundle(chunk("index.js", 300, { isEntry: true }));
    try {
      (plugin.writeBundle as (this: typeof ctx, o: object, b: object) => void).call(ctx, {}, b);
    } catch {
      /* the plugin reports through this.error */
    }
    return errors;
  };

  it("passes a bundle within the budget", () => {
    expect(run(300)).toEqual([]);
  });

  it("fails the build over the budget, naming the sizes", () => {
    const [msg] = run(299);
    expect(msg).toMatch(/300 B/);
    expect(msg).toMatch(/299 B/);
  });
});

describe("preloadOnlyNew (KIN-284)", () => {
  it("leaves out what the entry loads by itself, and keeps the rest, the start-up pages included", () => {
    const { plugin, resolveDependencies } = preloadOnlyNew();
    const b = bundle(chunk("index.js", 1, { isEntry: true, imports: ["react.js"] }), chunk("react.js", 1), chunk("Table.js", 1), chunk("Overview.js", 1));
    const hook = plugin.generateBundle as { handler: (o: object, b: object) => void };
    hook.handler({}, b);
    const js = { hostId: "index.js", hostType: "js" } as const;
    expect(resolveDependencies("Tasks.js", ["react.js", "Table.js", "Overview.js", "assets/Tasks.css"], js)).toEqual(["Table.js", "Overview.js", "assets/Tasks.css"]);
    // The page itself: without its links the browser finds React only after it has read the entry.
    expect(resolveDependencies("index.js", ["react.js"], { hostId: "index.html", hostType: "html" })).toEqual(["react.js"]);
  });
});
