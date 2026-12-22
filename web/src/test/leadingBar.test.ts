import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

/**
 * KIN-486: a coloured bar at the leading edge means "selected" (KIN-567) and nothing else. A status is told by its tint,
 * icon and words; a quote or a group by a neutral hairline.
 */
const root = join(__dirname, "..");
const sheets = (dir: string): string[] =>
  readdirSync(dir, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? sheets(join(dir, e.name)) : e.name.endsWith(".css") ? [join(dir, e.name)] : []));

const bar = /border-(?:left|inline-start)(?:-width|-color)?\s*:\s*([^;}]+)/g;
const neutral = /^(?:0|none|1px solid var\(--border(?:-strong)?\)|2px solid var\(--border\))$/;

describe("the bar at the leading edge", () => {
  it("is not drawn for a status, a quote or a group", () => {
    const found = sheets(root).flatMap((file) =>
      [...readFileSync(file, "utf8").matchAll(bar)]
        .filter((m) => !neutral.test(m[1]!.trim()))
        .map((m) => `${file.slice(root.length + 1)}: ${m[0]}`),
    );
    expect(found).toEqual([]);
  });
});
