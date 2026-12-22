// KIN-598: the first visit's small modules travel in a few chunks; every listed module must still exist.
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { chunkFileNames, FIRST_LOAD_GROUPS, groupTest } from "./firstLoadChunks";

const src = join(__dirname, "../src");
const all = readdirSync(src, { recursive: true, encoding: "utf8" }).map((f) => f.replaceAll("\\", "/"));

describe("first-load chunk groups", () => {
  it("lists only modules that exist, so a renamed file does not silently leave its group", () => {
    const gone = FIRST_LOAD_GROUPS.flatMap((g) => g.modules).filter((m) => !existsSync(join(src, m)));
    expect(gone).toEqual([]);
  });

  it("puts a module in one group only", () => {
    const listed = FIRST_LOAD_GROUPS.flatMap((g) => g.modules);
    expect(listed).toHaveLength(new Set(listed).size);
  });

  it("matches the listed modules and nothing else", () => {
    for (const { modules } of FIRST_LOAD_GROUPS) {
      const test = groupTest(modules);
      expect(all.filter((f) => test.test(`/repo/web/src/${f}`)).sort()).toEqual([...modules].sort());
    }
  });

  it("leaves the pages and the catalogues out: the budget and the split find them by their own chunk", () => {
    const listed = FIRST_LOAD_GROUPS.flatMap((g) => g.modules);
    expect(listed.filter((m) => /Page\.tsx$|i18n\/locales\/|\.css$/.test(m))).toEqual([]);
  });

  it("is what the build configuration uses", () => {
    expect(readFileSync(join(__dirname, "../vite.config.ts"), "utf8")).toContain("FIRST_LOAD_GROUPS");
  });
});

describe("chunkFileNames", () => {
  it("keeps the name of a lazy page or dialog and gives a shared chunk its hash only", () => {
    // Every lazy page's list of chunks to preload names its files, and that list is part of the first load.
    expect(chunkFileNames({ isDynamicEntry: true })).toBe("assets/[name]-[hash].js");
    expect(chunkFileNames({ isDynamicEntry: false })).toBe("assets/[hash].js");
  });
});
