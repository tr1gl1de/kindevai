// @vitest-environment node
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { dateFormat, numberFormat } from "./intl";

describe("shared formatters (KIN-284)", () => {
  it("makes one formatter per language and options", () => {
    expect(numberFormat("en", { maximumFractionDigits: 1 })).toBe(numberFormat("en", { maximumFractionDigits: 1 }));
    expect(numberFormat("en", { maximumFractionDigits: 1 }).format(1.25)).toBe("1.3");
    expect(numberFormat("ru", { maximumFractionDigits: 2 }).format(1.25)).toBe("1,25");
    expect(numberFormat("en").format(1234)).toBe("1,234");
    const utc = { dateStyle: "short", timeZone: "UTC" } as const;
    expect(dateFormat("en", utc)).toBe(dateFormat("en", { ...utc }));
    expect(dateFormat("en", utc).format(new Date("2026-12-01T09:00:00Z"))).toBe("12/1/26");
    expect(dateFormat("ru", utc).format(new Date("2026-12-01T09:00:00Z"))).toBe("01.12.2026");
  });

  it("is the only place that makes them", () => {
    const src = fileURLToPath(new URL("../", import.meta.url));
    const files = readdirSync(src, { recursive: true, encoding: "utf8" }).filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) && f !== join("ui", "intl.ts"));
    expect(files.filter((f) => /new Intl\.(Number|DateTime)Format/.test(readFileSync(join(src, f), "utf8")))).toEqual([]);
  });
});
