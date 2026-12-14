// @vitest-environment node
// KIN-268: one value import of a catalogue from a page put all of it into that page's chunk (Audit: 57.7 kB gzip).
// Only src/i18n loads catalogues (and the development gallery and concept, which do not ship); everything else reads them through t. Tests may import them.
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { expect, it } from "vitest";

const src = fileURLToPath(new URL("..", import.meta.url));

it("no page or component imports a language catalogue", () => {
  const files = readdirSync(src, { recursive: true, encoding: "utf8" }).filter(
    (f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) && !/^(i18n|test|gallery|concept)\//.test(f),
  );
  expect(files.length).toBeGreaterThan(100);
  const importing = files.filter((f) =>
    /(?:from|import)\s*\(?\s*["'][^"']*i18n\/(?:locales|resources)/.test(readFileSync(`${src}/${f}`, "utf8").replace(/^import type .*$/gm, "")),
  );
  expect(importing).toEqual([]);
});
